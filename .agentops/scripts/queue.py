"""Orca v0.2. One host, one locked ledger, up to one job per role."""
import argparse
import fcntl
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
C = json.loads((ROOT / 'policies/queue.json').read_text())
HOME = Path.home() / 'Library/Application Support/TessoraAgentOpsV2'
REPO, OWNER, LEDGER = C['repo'], C['owner'], C['ledger']
PREFIX = '/tessora-v2 '
SHA = r'[0-9a-f]{40}'
DISPATCH = re.compile(PREFIX + r'dispatch (implement|review) ([1-9]\d*) (0|[1-9]\d*) (' +
                      SHA + r') (P[0-3]) (-|[1-9]\d*(?:,[1-9]\d*){0,7})')
DONE = re.compile(PREFIX + r'done (\d+) (ready|changes|verified|blocked) (\d+) (' + SHA + ')')
ROLES = ('implement', 'review')


def require(ok, message):
    if not ok:
        raise ValueError(message)


def api(path, pages=False, post=None):
    args = ['gh', 'api', '--hostname', 'github.com', 'repos/' + REPO + '/' + path]
    if pages:
        args.extend(['--paginate', '--slurp'])
    if post:
        args.extend(['--method', 'POST', '-f', 'body=' + post])
    r = subprocess.run(args, capture_output=True, text=True, timeout=15)
    require(r.returncode == 0, 'GitHub request failed. Check connectivity, permissions and ledger.')
    value = json.loads(r.stdout)
    return [c for page in value for c in page] if pages else value


def ledger():
    issue = api(f'issues/{LEDGER}')
    require(issue['state'] == 'open' and 'pull_request' not in issue, 'Ledger closed or invalid')
    return api(f'issues/{LEDGER}/comments?per_page=100', pages=True)


def parse(comments):
    jobs, pending, reports = {}, set(), {}
    running = False
    for c in sorted(comments, key=lambda v: v['id']):
        if c['user']['login'] != OWNER or c['updated_at'] != c['created_at']:
            continue
        body, key = c['body'].strip(), c['id']
        if body in ('AgentOps v0.2 ENABLED', PREFIX + 'resume'):
            running = True
        elif body == PREFIX + 'pause':
            running = False
        elif (m := DISPATCH.fullmatch(body)):
            role, issue, pr, sha, priority, deps = m.groups()
            jobs[key] = dict(id=key, role=role, issue=int(issue), pr=int(pr), sha=sha,
                             priority=priority, deps=[] if deps == '-' else list(map(int, deps.split(','))))
        elif (m := re.fullmatch(PREFIX + r'ack (\d+)', body)):
            if int(m[1]) in jobs:
                pending.add(int(m[1]))
        elif (m := DONE.fullmatch(body)):
            ref = int(m[1])
            if ref in pending and ref not in reports:
                reports[ref] = (m[2], int(m[3]), m[4])
    return running, jobs, pending, reports


def eligible(comments, role, active):
    running, jobs, ack, done = parse(comments)
    if not running or role in active:
        return []
    busy = list(active.values()) + [jobs[i] for i in ack if i not in done]
    if any(j['role'] == role for j in busy):
        return []
    selected, counts, seen, prior, used = [], {}, set(), {}, set()
    for i, j in jobs.items():
        n, pr, sha = j['issue'], j['pr'], j['sha']
        sig = (j['role'], n, pr, sha)
        if sig in seen or n in used:
            continue
        seen.add(sig)
        if i in ack and j['role'] == 'implement':
            counts[n] = counts.get(n, 0) + 1
        if i in done:
            prior[n] = done[i]
            continue
        used.add(n)
        if i in ack or role != j['role'] or n in j['deps']:
            continue
        if any(b['issue'] == n or (pr and b['pr'] == pr) for b in busy):
            continue
        if n == C['stabilization']:
            if pr != C['pr'] or j['deps'] or (role == 'review' and sha == C['reviewed']):
                continue
        elif n <= LEDGER:
            continue
        if n in prior:
            if prior[n] != ('ready' if role == 'review' else 'changes', pr, sha):
                continue
        elif n == C['stabilization']:
            if role != 'implement' or sha != C['reviewed']:
                continue
        elif pr != 0 or role != 'implement':
            continue
        if role == 'implement' and counts.get(n, 0) >= C['max_fixes']:
            continue
        selected.append(j)
    return sorted(selected, key=lambda j: (j['priority'], j['id']))


def target(n, pr):
    p = api(f'pulls/{pr}')
    require(p['state'] == 'open' and p['draft'] and not p['merged'] and
            p['user']['login'] == OWNER, 'Untrusted or non-draft PR')
    for side in ('base', 'head'):
        require(p[side]['repo']['full_name'] == REPO, 'Cross-repository PR')
    if n == C['stabilization']:
        require(pr == C['pr'] and p['head']['ref'] == C['head'] and
                p['base']['ref'] == C['base'] and p['base']['sha'] == C['base_sha'],
                'Unexpected stabilization target')
    else:
        require(n > LEDGER and p['head']['ref'] == f'agentops/issue-{n}' and
                p['base']['ref'] == 'main', 'Unexpected feature target')
    return p['head']['sha'], p['base']['sha']


def source(j):
    n = j['issue']
    issue = api(f'issues/{n}')
    require(issue['state'] == 'open' and 'pull_request' not in issue, 'Source closed or invalid')
    if n != C['stabilization']:
        body = (issue.get('body') or '').splitlines()
        require(n > LEDGER and issue['user']['login'] == OWNER and 'AgentOps: ready' in body,
                'Source is not opted in')
        deps = [s for s in body if s.startswith('Depends-On:')]
        expected = ['Depends-On: ' + ','.join('#' + str(x) for x in j['deps'])] if j['deps'] else []
        ps = [s for s in body if s.startswith('Priority:')]
        require(deps == expected and (ps or ['Priority: P2']) == ['Priority: ' + j['priority']],
                'Priority or dependencies changed')
    for dep in j['deps']:
        d = api(f'issues/{dep}')
        require(d['state'] == 'closed' and d.get('state_reason') == 'completed' and
                'pull_request' not in d, 'Dependency not completed')
    if j['pr']:
        head, base = target(n, j['pr'])
    else:
        head = base = api('commits/main')['sha']
        require(not api(f'pulls?state=all&head=tessora-dev:agentops/issue-{n}'), 'Existing PR')
    require(head == j['sha'], 'Stale dispatch SHA')
    return base


def save(active):
    with tempfile.NamedTemporaryFile('w', dir=HOME, delete=False) as f:
        json.dump(active, f)
        f.flush()
        os.fsync(f.fileno())
    os.replace(f.name, HOME / 'active.json')


def publish(line):
    c = api(f'issues/{LEDGER}/comments', post=PREFIX + line)
    require(c['user']['login'] == OWNER and c['body'].strip() == PREFIX + line, 'Check ledger manually')
    print(c['html_url'])


def complete(job, result, pr, sha, comment):
    role, n = job['role'], job['issue']
    allowed = ('ready', 'blocked') if role == 'implement' else ('verified', 'changes', 'blocked')
    require(result in allowed and re.fullmatch(SHA, sha), 'Unexpected result or SHA')
    if result == 'blocked':
        require(pr == job['pr'] and sha == job['sha'], 'Use the original ticket for blocked')
    else:
        require(pr > 0 and (not job['pr'] or job['pr'] == pr), 'Wrong PR')
        head, base = target(n, pr)
        require(head == sha and base == job['base'], 'Candidate or base changed')
        if role == 'review':
            require(head == job['sha'], 'Different review head')
        else:
            require(head != job['sha'] and api(f"compare/{job['sha']}...{sha}?per_page=1")['status'] == 'ahead',
                    'Candidate must advance the dispatched commit')
    report = api(f'issues/comments/{comment}')
    header = f"AgentOps v2 {job['id']} {result} {sha}"
    require(report['user']['login'] == OWNER and report['issue_url'] ==
            f'https://api.github.com/repos/{REPO}/issues/{pr or n}' and
            report['created_at'] == report['updated_at'] and
            report['body'].startswith(header + '\n') and report['body'][len(header):].strip(),
            'Missing matching report and evidence')
    publish(f"done {job['id']} {result} {pr} {sha}")


def main():
    p = argparse.ArgumentParser()
    subs = p.add_subparsers(dest='op', required=True)
    for op in ('inspect', 'status', 'pause', 'resume'):
        subs.add_parser(op)
    for op in ('check', 'claim'):
        subs.add_parser(op).add_argument('role', choices=ROLES)
    f = subs.add_parser('finish')
    f.add_argument('id', type=int)
    f.add_argument('result')
    f.add_argument('pr', type=int)
    f.add_argument('sha')
    f.add_argument('report_id', type=int)
    a = p.parse_args()
    os.umask(0o077)
    HOME.mkdir(parents=True, exist_ok=True)
    with (HOME / 'queue.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        file = HOME / 'active.json'
        active = json.loads(file.read_text()) if file.exists() else {}
        paused = HOME / 'PAUSED'
        if a.op == 'pause':
            paused.touch()
            return 0
        if a.op == 'resume':
            paused.unlink(missing_ok=True)
            return 0
        if a.op == 'status':
            print(json.dumps(dict(active=active, paused=paused.exists())))
            return 0
        if paused.exists() and a.op in ('claim', 'check'):
            return 1
        comments = ledger()
        running, jobs, ack, done = parse(comments)
        if a.op == 'inspect':
            print(json.dumps(dict(running=running, paused=paused.exists(), active=active,
                                  candidates={r:eligible(comments, r, active) for r in ROLES})))
            return 0
        if a.op == 'finish':
            job = next((j for j in active.values() if j['id'] == a.id), None)
            require(job and a.id in ack and a.id not in done, 'Reconcile active ticket against ledger')
            complete(job, a.result, a.pr, a.sha, a.report_id)
            del active[job['role']]
            save(active)
            return 0
        for job in eligible(comments, a.role, active)[:3]:
            try:
                job['base'] = source(job)
            except ValueError as e:
                print(job['id'], str(e), file=sys.stderr)
                continue
            if a.op == 'claim':
                config = json.loads((HOME / 'workspaces.json').read_text())
                require(Path.cwd().resolve() == Path(config[a.role]).resolve(), 'Wrong workspace')
                require(subprocess.check_output(['gh','api','--hostname','github.com','user','--jq','.login'],
                                                text=True, timeout=8).strip() == OWNER, 'Wrong account')
                job['started'] = int(time.time())
                active[a.role] = job
                save(active)
                publish(f"ack {job['id']}")
            print(json.dumps(job))
            return 0
        return 1


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (OSError, ValueError, KeyError, IndexError, TypeError, subprocess.SubprocessError) as e:
        print('Stopped:', e, file=sys.stderr)
        sys.exit(2)
