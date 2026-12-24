# Disposable M2 migration CLI

Build from the repository root with cached dependencies.

```sh
GOPROXY=off GOTOOLCHAIN=local go test -mod=readonly ./cmd/m2-migrate
GOPROXY=off GOTOOLCHAIN=local go build -mod=readonly -o ./m2-migrate ./cmd/m2-migrate
```

Usage is positional. Every argument is mandatory.

```text
./m2-migrate install|upgrade|rehearse --disposable-loopback isolated|baseline PORT SPEC_ROOT
```

Use only a new, trusted, disposable PostgreSQL 16 fixture. Verify the local
port mapping yourself before opting in. Loopback cannot prove disposability
or exclude a tunnel. No proxies, shared clusters, real data or remote hosts.
The client uses plain TCP to 127.0.0.1 on a decimal port from 1024 to 65535
except 5432. Use password authentication and an ephemeral random password.
The binary clears its own environment before configuring pgx.

Prepare the fixture separately as in [TestProfile](../../internal/m2/store_test.go)
and the [F7 guide](../../tests/f7/README.md). The login must be installer,
the database owner, NOINHERIT without superuser, replication, BYPASSRLS,
CREATEDB or CREATEROLE. Only the restricted m2_head SET membership for
installation is allowed. Have the ten restricted service roles in place.
The CLI performs no provisioning, login management or traffic control.
Stop writers, drain clients, record a recovery point and verify the edition
and existing schema independently. For upgrades run the per-scope audit in the
[F7 guide](../../tests/f7/README.md) first. The CLI cannot enumerate tenants. SPEC_ROOT is the local read-only expanded
v0.6.1 spec directory with its pinned SHA256SUMS. Keep it immutable.

Supply one LF-terminated line of 1–1023 printable non-space ASCII password
bytes through stdin. Never use a DSN, command argument, environment variable
or terminal input directly. These Bash examples assume an interactive local
terminal with tracing disabled. Replace the port and directory. Choose one
operation per invocation.

```bash
set +x
port=55432
spec=/path/to/expanded-spec
installer_input() {
  local pw
  IFS= read -r -s -p 'Disposable installer password: ' pw </dev/tty || return 1
  printf '\n' >&2
  printf '%s\n' "$pw"
}

# Empty database only. Applies 050 through 060 and revision 001 together.
installer_input | ./m2-migrate install --disposable-loopback isolated "$port" "$spec"

# Separate, independently verified 060 fixture only. Adds 001 once.
installer_input | ./m2-migrate upgrade --disposable-loopback baseline "$port" "$spec"
```

## Offline withdrawal and restoration drill

Start with 060+001. Keep the owner session alive. After the CLI prints
“Owner connected”, have the separate fixture controller close the target
to new connections, drain every other session and ensure no prepared
transactions remain. Only then type OFFLINE and press Enter in the original
terminal. Abort before confirmation by sending EOF.

```bash
{ installer_input && IFS= read -r reply </dev/tty && printf '%s\n' "$reply"; } |
  ./m2-migrate rehearse --disposable-loopback isolated "$port" "$spec"
```

Withdraw enforces the offline checks in PostgreSQL. On success the tool
immediately calls Upgrade on the same connection. These are two separate
commits. There is no standalone downgrade or automatic retry. Input waits
for the operator, with a two-minute context per migration call.

Exit zero confirms the migration calls succeeded. Verify the revision,
installer lockdown and scoped service checks separately before resuming
traffic. On any failure, signal or lost connection keep the target fenced.
The revision may be absent or the commit outcome unknown. Inspect the
catalog and transaction outcome under controlled recovery. If stuck on
060, restore the disposable fixture from the recovery point or discard it.
Never reopen an unguarded database for service. The CLI prints a generic
failure and exits 1 on refusal or returned errors.
