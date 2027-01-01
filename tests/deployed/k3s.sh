#!/bin/sh
# One disposable single-node Kubernetes for tests/staging/deployed.py.
# Usage: sh tests/deployed/k3s.sh up | down | import IMAGE...
#
# Runs K3s from its pinned image directly on this Linux host, as root, so
# the same cluster starts on a hosted runner and in a container that cannot
# nest one. Needs Docker and python3. It takes ports 6443 and 10250 and
# leaves nothing behind after "down". Never run it beside another cluster.
set -eu
# v1.33.6-k3s1, the image that tests/staging/zones.py pins.
image=rancher/k3s@sha256:d7119ab9e0054692a86a8eda454f2d3370dafc1c3a96b3ace5c5599f0c1e9f15
dir=${TESSORA_K3S_DIR:-/tmp/tessora-k3s}
root() {
  if [ "$(id -u)" = 0 ]; then "$@"; else sudo -n "$@"; fi
}
kube() {
  "$dir/bin/kubectl" --kubeconfig "$dir/kubeconfig" "$@"
}
# A process that has exited but was not reaped is not a running cluster.
alive() {
  for pid in $(pgrep -x "$1" || true); do
    case "$(ps -o stat= -p "$pid" 2>/dev/null)" in Z* | "") ;; *) return 0 ;; esac
  done
  return 1
}
shims() {
  pgrep -f "containerd-shim.* -address /run/k3s/containerd/" || true
}
stop() {
  # First the server, with its kubelet and containerd, and only then the
  # pods: a kubelet that is still alive starts every killed pod again.
  server=$(cat "$dir/pid" 2>/dev/null || true)
  if [ -n "$server" ]; then
    root kill "$server" 2>/dev/null || true
    for _ in $(seq 1 20); do
      case "$(ps -o stat= -p "$server" 2>/dev/null)" in Z* | "") break ;; esac
      sleep 1
    done
    root pkill -9 -P "$server" 2>/dev/null || true
    root kill -9 "$server" 2>/dev/null || true
  fi
  root pkill -9 -f "^containerd .*--address /run/k3s/containerd/" 2>/dev/null || true
  # Pods outlive the server. Their shims are the ones on this socket.
  for _ in $(seq 1 10); do
    [ -n "$(shims)" ] || break
    for pid in $(shims); do
      root pkill -9 -P "$pid" 2>/dev/null || true
      root kill -9 "$pid" 2>/dev/null || true
    done
    sleep 1
  done
  for _ in 1 2 3; do
    for mount in $(awk -v d="$dir" '$2 ~ "^(/run/k3s|/run/netns/cni-|" d "/)" {print $2}' /proc/self/mounts | sort -r); do
      root umount "$mount" 2>/dev/null || root umount -l "$mount" 2>/dev/null || true
    done
  done
  for link in cni0 flannel.1 flannel-v6.1 kube-ipvs0; do
    root env PATH="$PATH:$dir/bin" ip link delete "$link" 2>/dev/null || true
  done
  if command -v iptables-save >/dev/null 2>&1; then
    root sh -c 'iptables-save | grep -v KUBE- | grep -v CNI- | grep -iv flannel | iptables-restore' 2>/dev/null || true
  fi
  root rm -rf "$dir" /run/k3s /run/flannel /var/lib/cni /etc/rancher/node
}
case "${1:?up, down or import}" in
  up)
    if [ -e "$dir" ] || alive k3s || alive k3s-server || alive kubelet; then
      echo "a cluster is already running on this host, or $dir exists" >&2
      exit 1
    fi
    mkdir -p "$dir/shim"
    cid=$(docker create "$image")
    docker cp "$cid:/bin" "$dir/" >/dev/null
    docker rm "$cid" >/dev/null
    # The kubelet lowers each container's OOM score, which needs
    # CAP_SYS_RESOURCE (bit 24). A sandbox without it cannot start any pod.
    # There, drop that one setting from the runtime bundle. The control
    # plane and the tests do not depend on it.
    caps=$(root awk '/^CapEff/ {print $2}' /proc/self/status)
    if [ $(( (0x$caps >> 24) & 1 )) = 0 ]; then
      cat > "$dir/shim/runc" <<SHIM
#!/usr/bin/env python3
import json, os, sys
a = sys.argv[1:]
if "create" in a or "run" in a:
    b = next((a[i + 1] for i, x in enumerate(a[:-1]) if x in ("--bundle", "-b")), os.getcwd())
    p = os.path.join(b, "config.json")
    c = json.load(open(p))
    if c.get("process", {}).pop("oomScoreAdj", None) is not None:
        json.dump(c, open(p, "w"))
os.execv("$dir/bin/runc", ["runc"] + a)
SHIM
      chmod +x "$dir/shim/runc"
      echo "no CAP_SYS_RESOURCE: containers keep the host's OOM score"
    fi
    # Behind an outbound proxy, the API server must still reach the kubelet
    # and the pods directly. K3s exempts the cluster's own ranges itself.
    direct=$(hostname -I 2>/dev/null | tr -s ' ' ',')127.0.0.1,localhost
    # A hosted runner of a private repository has two CPUs. The node offers
    # its pods no more than that on any host, so that a composition that
    # does not fit there stays Pending here too. The kubelet counts the
    # online CPUs, whatever this process is allowed to use.
    spare=$(( $(getconf _NPROCESSORS_ONLN) - 2 ))
    reserved=
    if [ "$spare" -gt 0 ]; then reserved="--kubelet-arg=system-reserved=cpu=$spare"; fi
    root env PATH="$dir/shim:$dir/bin:$PATH" \
      NO_PROXY="$direct${NO_PROXY:+,$NO_PROXY}" no_proxy="$direct${no_proxy:+,$no_proxy}" sh -c "nohup '$dir/bin/k3s' server \
      --data-dir '$dir/data' --kubelet-arg=root-dir='$dir/kubelet' \
      --write-kubeconfig '$dir/kubeconfig' --write-kubeconfig-mode 644 \
      --disable=traefik,servicelb,metrics-server --disable-cloud-controller $reserved \
      >'$dir/k3s.log' 2>&1 & echo \$! >'$dir/pid'"
    for _ in $(seq 1 90); do
      if [ "$(kube get nodes -o 'jsonpath={.items[*].status.conditions[?(@.type=="Ready")].status}' 2>/dev/null)" = True ] &&
        kube -n kube-system rollout status deployment/coredns deployment/local-path-provisioner --timeout=5s >/dev/null 2>&1; then
        kube get nodes
        # What the kubelet counted decides, not the sum above.
        cpu=$(kube get nodes -o 'jsonpath={.items[0].status.allocatable.cpu}')
        case "$cpu" in *m) milli=${cpu%m} ;; *) milli=$(( cpu * 1000 )) ;; esac
        if [ "$milli" -gt 2000 ]; then
          echo "the node offers its pods $cpu CPUs, more than the two of a hosted runner" >&2
          stop
          exit 1
        fi
        echo "the node offers its pods $cpu CPUs"
        exit 0
      fi
      sleep 2
    done
    echo "the cluster did not become ready" >&2
    tail -n 40 "$dir/k3s.log" >&2 || true
    kube -n kube-system get pods >&2 || true
    stop
    exit 1 ;;
  down)
    stop ;;
  import)
    shift
    docker save "$@" | root "$dir/bin/ctr" --address /run/k3s/containerd/containerd.sock -n k8s.io images import - >/dev/null ;;
  *)
    echo "unknown command $1" >&2
    exit 2 ;;
esac
