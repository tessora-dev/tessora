#!/bin/sh
# Make a fresh Ubuntu 24.04 server, amd64 or arm64, able to run tests/ci_local.py.
# Usage, as root, from the checkout: sh tests/cloud_bootstrap.sh [USER]
#
# tests/cloud_run.py runs this on the server it rents. It installs system
# packages, makes USER (default tessora) with sudo and Docker as on a hosted
# runner, and hands the checkout to that user, so never run it on a machine you
# keep. The suites then run as USER, because Chrome refuses to start as root.
# Versions that CI pins come from .github/workflows/verify.yml. The rest is the
# current stable release, as the hosted runner has it, checked against the
# publisher's digest where one is published.
set -eu
cd "$(dirname "$0")/.."
test "$(id -u)" = 0 || { echo "run as root" >&2; exit 1; }
test -f /etc/os-release && . /etc/os-release
test "${ID:-}" = ubuntu || { echo "Ubuntu only, this is ${ID:-unknown}" >&2; exit 1; }
user=${1:-tessora}
case "$user" in root | *[!a-z0-9-]* | [!a-z]*) echo "not a user name for the suites: $user" >&2; exit 1 ;; esac
arch=$(dpkg --print-architecture)
case "$arch" in amd64) node=x64 ;; arm64) node=arm64 ;; *) echo "unsupported $arch" >&2; exit 1 ;; esac
export DEBIAN_FRONTEND=noninteractive
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT

apt-get update -q
apt-get install -y -q ca-certificates curl git openssl build-essential xz-utils sudo \
  python3 python3-pip python3-yaml python-is-python3

# Docker Engine from Docker's own repository, as on the hosted runner.
install -m 0755 -d /etc/apt/keyrings
curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
echo "deb [arch=$arch signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu $VERSION_CODENAME stable" \
  > /etc/apt/sources.list.d/docker.list
apt-get update -q
apt-get install -y -q docker-ce docker-ce-cli containerd.io docker-buildx-plugin

# Chrome, where TESSORA_TEST_CHROME of the workflow expects it.
curl -fsSL -o "$tmp/chrome.deb" "https://dl.google.com/linux/direct/google-chrome-stable_current_$arch.deb"
apt-get install -y -q "$tmp/chrome.deb"

# Go, the current stable release, checked against the digest go.dev publishes.
python3 -I - "$arch" "$tmp/go.tgz" <<'PY'
import hashlib, json, sys, urllib.request
arch, out = sys.argv[1:]
releases = json.load(urllib.request.urlopen("https://go.dev/dl/?mode=json", timeout=60))
release = next(r for r in releases if r["stable"])
item = next(f for f in release["files"] if f["os"] == "linux" and f["arch"] == arch and f["kind"] == "archive")
data = urllib.request.urlopen("https://go.dev/dl/" + item["filename"], timeout=600).read()
if hashlib.sha256(data).hexdigest() != item["sha256"]:
    sys.exit("the Go archive does not match its published digest")
open(out, "wb").write(data)
print(release["version"])
PY
rm -rf /usr/local/go
tar -C /usr/local -xzf "$tmp/go.tgz"
ln -sf /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/

# Node.js 22, which one Studio test starts. Checked against the published list.
curl -fsSL -o "$tmp/SHASUMS256.txt" https://nodejs.org/dist/latest-v22.x/SHASUMS256.txt
file=$(awk -v want="-linux-$node.tar.xz" 'index($2, want) { print $2 }' "$tmp/SHASUMS256.txt")
test -n "$file"
curl -fsSL -o "$tmp/$file" "https://nodejs.org/dist/latest-v22.x/$file"
(cd "$tmp" && grep " $file\$" SHASUMS256.txt | sha256sum -c -)
mkdir -p /usr/local/node
tar -C /usr/local/node --strip-components=1 -xJf "$tmp/$file"
ln -sf /usr/local/node/bin/node /usr/local/bin/node

# The user the suites run as. tests/deployed/k3s.sh reaches root through sudo, as on the hosted runner.
id "$user" > /dev/null 2>&1 || useradd --create-home --shell /bin/bash "$user"
usermod -aG docker "$user"
echo "$user ALL=(ALL) NOPASSWD:ALL" > "/etc/sudoers.d/90-$user"
chmod 0440 "/etc/sudoers.d/90-$user"
visudo -cf "/etc/sudoers.d/90-$user" > /dev/null
cat > /etc/profile.d/tessora-test.sh <<'SH'
# What `go install` and `pip install` put in the home directory, and leave to pip on this throwaway machine.
export PATH="$PATH:$HOME/go/bin:$HOME/.local/bin"
export PIP_BREAK_SYSTEM_PACKAGES=1
SH
chown -R "$user": .

# The setup steps of the workflow itself, so that a pin changed there is followed here.
python3 -B - <<'PY' > "$tmp/setup.sh"
import re, yaml
# The same lines that tests/ci_local.py leaves out because they are setup.
setup = re.compile(r"^(python -m pip install|go install) ")
jobs = yaml.safe_load(open(".github/workflows/verify.yml", encoding="utf-8"))["jobs"]
seen = []
for job in jobs.values():
    for step in job.get("steps", []):
        line = step.get("run", "")
        if (setup.match(line) or step.get("name", "").startswith("Prime ")) and line not in seen:
            seen.append(line)
            print(line)
PY
# In a login shell of that user, from here. The script comes on standard input: $tmp is root's alone.
here=$(pwd)
as_user() { runuser -l "$user" -c "cd '$here' && $1"; }
as_user "bash -e -o pipefail -s" < "$tmp/setup.sh"

as_user "docker info > /dev/null && sudo -n true && go version && nats-server --version && node --version && google-chrome --version"
echo "bootstrap done"
