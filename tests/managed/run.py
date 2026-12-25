"""Synthetic, isolated macOS + Linux host rehearsal. Run from the checkout root."""
import argparse
import base64
import contextlib
import json
import os
import platform
from pathlib import Path
import secrets
import shutil
import signal
import socket
import ssl
import subprocess as sp
import tempfile
import time
import urllib.request

HERE = Path(__file__).resolve().parent
DEX = "dexidp/dex@sha256:f579d00721b0d842328c43a562f50343c54b0048ef2d58d6b54e750c21fc7938"
PG = "postgres:16-alpine"


def run(*cmd, data=None, env=None):
    return sp.check_output(cmd, input=data, env=env, timeout=180)


def port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def cert(folder, name):
    pem, key = folder / (name+".pem"), folder / (name+".key")
    sp.run(["openssl","req","-x509","-newkey","rsa:2048","-nodes","-days","1",
            "-keyout",key,"-out",pem,"-subj","/CN=localhost",
            "-addext","subjectAltName=IP:127.0.0.1,DNS:localhost"],
           check=True, stderr=sp.DEVNULL)
    return pem


def wait(url, pem, expected=None, status=200):
    ctx=ssl.create_default_context(cafile=str(pem))
    local=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPSHandler(context=ctx))
    for _ in range(60):
        try:
            with local.open(url,timeout=1) as resp:
                if resp.status==status and (expected is None or resp.read().decode()==expected):
                    return
        except urllib.error.HTTPError as exc:
            if exc.code==status:
                return
        except (OSError,urllib.error.URLError):
            pass
        time.sleep(.2)
    raise RuntimeError("host unavailable: "+url)


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(5)
        except sp.TimeoutExpired:
            proc.kill()
            proc.wait()


def drill(tmp,stack,voice):
    if platform.system()!="Darwin" or os.environ.get("DOCKER_HOST"):
        raise RuntimeError("requires local Mac with OrbStack")
    endpoint=run("docker","context","inspect","--format","{{.Endpoints.docker.Host}}").decode().strip()
    if not endpoint.startswith("unix:///"):
        raise RuntimeError("expected local Docker socket")
    if run("docker","info","--format","{{.OperatingSystem}}").strip()!=b"OrbStack":
        raise RuntimeError("expected local OrbStack")
    if shutil.disk_usage(tmp).free < 2*1024**3:
        raise RuntimeError("insufficient free disk space")
    root=tmp/"app"
    root.mkdir()
    idp=tmp/"provider"
    idp.mkdir()
    client,passwd,admin,runtime=[secrets.token_hex(24) for _ in range(4)]
    env=dict(os.environ, GOPROXY="off",GOWORK="off",GOTOOLCHAIN="local",GOENV="off",CGO_ENABLED="0")
    for k in ["GOPRIVATE","GONOPROXY","GOFLAGS"]:
        env.pop(k,None)
    for target in ["darwin","linux"]:
        run("go","build","-trimpath","-o",root/target,"./tests/managed",env=dict(env,GOOS=target))
    a,b,i=port(),port(),port()
    if len({a,b,i})!=3:
        raise RuntimeError("port collision")
    mac,vm="https://localhost:"+str(a),"https://localhost:"+str(b)
    issuer="https://127.0.0.1:"+str(i)
    tls=cert(root,"studio")
    ca=cert(idp,"issuer")
    (root/"issuer.pem").write_bytes(ca.read_bytes())
    hashed=run("htpasswd","-niB","-C","11","test",data=(passwd+"\n").encode()).decode().strip().split(":",1)[1]
    config={"issuer":issuer,"storage":{"type":"memory"},
            "web":{"https":"0.0.0.0:5556","tlsCert":"/data/issuer.pem","tlsKey":"/data/issuer.key"},
            "oauth2":{"skipApprovalScreen":True},
            "staticClients":[{"id":"studio","secret":client,"name":"Tessora",
                              "redirectURIs":[vm+"/auth/callback"]}],
            "enablePasswordDB":True,"staticPasswords":[{"email":"manager@example.invalid",
             "hash":hashed,"username":"manager","userID":"u1"}]}
    (idp/"config.yaml").write_text(json.dumps(config))
    net="tessora-roll-"+secrets.token_hex(6)
    run("docker","network","create",net)
    stack.callback(sp.run,["docker","network","rm",net],stdout=sp.DEVNULL)

    def launch(alias,*args,env=None):
        name=net+"-"+alias
        run("docker","run","-d","--name",name,"--network",net,"--network-alias",alias,
            "--pull=never",*args,env=env)
        stack.callback(sp.run,["docker","rm","-f",name],stdout=sp.DEVNULL,stderr=sp.DEVNULL)
        return name

    pg=launch("db","--tmpfs","/var/lib/postgresql/data:rw,size=192m","-p","127.0.0.1::5432","-e","POSTGRES_PASSWORD",PG,
              env=dict(os.environ,POSTGRES_PASSWORD=admin))
    host=run("docker","port",pg,"5432").decode().strip()
    if not host.startswith("127.0.0.1:"):
        raise RuntimeError("database not local")
    uid=f"{os.getuid()}:{os.getgid()}"
    dex=launch("dex","--user",uid,"--read-only","--cap-drop=ALL","-p",f"127.0.0.1:{i}:5556",
           "-v",str(idp)+":/data:ro","--entrypoint","/usr/local/bin/dex",DEX,"serve","/data/config.yaml")
    wait(issuer+"/.well-known/openid-configuration",ca)
    print("Dex TLS discovery ready",flush=True)
    for _ in range(50):
        if sp.run(["docker","exec",pg,"pg_isready","-h","127.0.0.1","-U","postgres"],stdout=sp.DEVNULL).returncode==0:
            break
        time.sleep(.25)

    def sql(text):
        return run("docker","exec","-i",pg,"psql","-XAtq","-v","ON_ERROR_STOP=1","-U","postgres",
                   data=text.encode()).decode().strip()

    for path in [Path("design/kernel.sql"),*sorted(Path("migrations").glob("*.sql"))]:
        sql(path.read_text())
    # Dex's local connector encodes user id u1 and connector id local.
    subject=base64.urlsafe_b64encode(b"\x0a\x02u1\x12\x05local").decode().rstrip("=")
    sql(f"""CREATE ROLE runner LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '{runtime}' IN ROLE tessora_runtime;
        INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit)
        VALUES('acme','lab','pilot','{issuer}','{subject}','designer','test');""")

    def settings(addr,edition):
        return dict(TESSORA_MANAGED_DRILL="ephemeral",TEST_ISSUER_ADDR="127.0.0.1:"+str(i),
                    TEST_RELEASE=release,TEST_CLIENT=client,TEST_CALLBACK=vm+"/auth/callback",TEST_EDITION="maintenance@"+edition,
                    TEST_PORT=str(a),TEST_DSN=f"postgres://runner:{runtime}@{addr}/postgres?sslmode=disable")

    def host_a(edition):
        proc=sp.Popen([root/"darwin"],cwd=root,env=settings(host,edition))
        stack.callback(stop,proc)
        wait(mac+"/ready",tls,"darwin maintenance@"+edition)
        return proc

    def host_b(alias,edition):
        opts=settings("db:5432",edition)
        name=launch(alias,"--read-only","--cap-drop=ALL","--user",uid,
                    "-p",f"127.0.0.1:{b}:8443","-v",str(root)+":/app:ro","-w","/app",
                    *[arg for k in opts for arg in ("-e",k)],
                    "--entrypoint","/app/linux",PG,env=dict(os.environ,**opts))
        try:
            wait(vm+"/ready",tls,"linux maintenance@"+edition)
        except RuntimeError:
            sp.run(["docker","logs","--tail","4",name])
            raise
        return name

    (root/"inspection.yaml").write_bytes(Path("examples/maintenance/pack/inspection.yaml").read_bytes())
    release=""
    old_a=host_a("1.0.0")
    release=sql("SELECT id FROM wf.releases WHERE tenant='acme' AND ns='lab'")
    if not release or len(release.splitlines())!=1:
        raise RuntimeError("expected one pinned release")
    old_b=host_b("before","1.0.0")
    print("darwin + linux 1.0.0 ready",flush=True)

    def pin(pem):
        pub=run("openssl","x509","-in",pem,"-pubkey","-noout")
        der=run("openssl","pkey","-pubin","-outform","DER",data=pub)
        return base64.b64encode(run("openssl","dgst","-sha256","-binary",data=der)).decode()

    ui=sp.Popen(["node",HERE/"browser.cjs",mac,vm,issuer,str(tmp/"chrome"),pin(ca)+","+pin(tls),
                 "voice" if voice else "headless"],stdin=sp.PIPE,stdout=sp.PIPE,text=True)
    stack.callback(stop,ui)

    def step(value,expected):
        print(value,file=ui.stdin,flush=True)
        for line in ui.stdout:
            if line.strip()==expected:
                print(expected,flush=True)
                return
            if voice and line.startswith("observe "):
                if sp.run(["pgrep","-x","VoiceOver"],stdout=sp.DEVNULL).returncode:
                    raise RuntimeError("VoiceOver not running")
                prompts={"dialog":"dialog title and restart notice", "preview":"zero unsupported and zero damaged",
                         "schedule":"scheduled target and restart instruction","return":"Domain packs button"}
                item=line.strip().split()[1]
                if input("VoiceOver announced "+prompts[item]+"? Type heard to confirm: ")!="heard":
                    raise RuntimeError("speech not confirmed")
                print("operator confirmed "+item,flush=True)
                print("continue",file=ui.stdin,flush=True)
            else:
                print(line.strip(),flush=True)
        logs=sp.run(["docker","logs",dex],capture_output=True)
        for word in ("bcrypt","cost","connector failed","login failed","invalid","authenticated","csrf","password","scope","mismatch","denied","not found","failed to get","cookie","pkce"):
            if word.encode() in (logs.stdout+logs.stderr).lower():
                print("Dex diagnostic:",word)
        raise RuntimeError("missing "+expected)

    step(passwd,"designer refused")
    sql("UPDATE wf.member SET role='admin' WHERE tenant='acme' AND ns='lab' AND actor='pilot'")
    step(passwd,"stage upgrade")
    run("docker","rm","-f",old_b)
    new_b=host_b("after","1.1.0")
    wait(mac+"/ready",tls,status=503)
    run(root/"darwin","probe-stale",release,env=settings(host,"1.0.0"))
    print("Mac stale readiness 503, Start and Tick conflict",flush=True)
    step("continue","stage rollback")
    stop(old_a)
    host_a("1.0.0")
    wait(vm+"/ready",tls,status=503)
    run("docker","exec",new_b,"/app/linux","probe-stale",release)
    print("Linux stale readiness 503, Start and Tick conflict",flush=True)
    step("continue","active rollback")
    sql("UPDATE wf.member SET active=false WHERE tenant='acme' AND ns='lab' AND actor='pilot'")
    step("continue","revoked")
    if ui.wait(10)!=0:
        raise RuntimeError("browser failed")
    history=sql("SELECT revision,action,actor FROM wf.pack_event ORDER BY revision").splitlines()
    if history!=["1|adopt|host-darwin","2|stage|pilot","3|activate|host-linux","4|stage|pilot","5|activate|host-darwin"]:
        raise RuntimeError("unexpected rollout history")
    if sql("SELECT count(*) FROM wf.releases")!="1":
        raise RuntimeError("rollout changed release count")
    if sql("SELECT count(*) FROM wf.runs r JOIN wf.releases l ON (l.tenant,l.ns,l.id)=(r.tenant,r.ns,r.release_id) WHERE r.state='COMPLETED'")!="4":
        raise RuntimeError("missing pinned workflow result")
    print("PASS four executions, one release",history)


if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--voice",action="store_true")
    args=parser.parse_args()
    def terminate(*_):
        raise SystemExit(143)
    signal.signal(signal.SIGTERM, terminate)
    os.umask(0o077)
    with tempfile.TemporaryDirectory() as folder,contextlib.ExitStack() as stack:
        drill(Path(folder),stack,args.voice)
