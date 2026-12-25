# Managed edition rehearsal for #14 and #17

## Scope

This exercises the management plane with two OS instances on one Mac. Host A
runs natively. Host B runs in the OrbStack Linux VM. Both use the test host
in [main.go](../../tests/managed/main.go) with Store, MountAPI, the production
OIDC handler and Studio assets. They share ephemeral PostgreSQL 16 and a
maintenance catalog. Dex runs locally as the real protocol provider with
synthetic identities. Neither host runs the entire server or a worker fleet.

Use one trusted front door in deployment. Here both application origins are
HTTPS localhost on different ports. The fixed callback goes to B. Host cookies
span ports, so run only on a trusted workstation. Discovery runs on startup.
Changing discovery endpoints requires restart. Drain all pre-0.8.0 binaries
first. Follow [deployment precautions](packs-0.8.0.md) including migration 014.
The rehearsal does not validate a public reverse proxy, enterprise directory,
physical fault isolation, or shared ERP storage.

## Reproduce

Use a local OrbStack Unix socket, cached Go modules, Python 3, Node, Chrome,
OpenSSL and htpasswd with bcrypt. Preload postgres:16-alpine and the pinned
Dex image. Allow temporary disk space for both Go targets and a browser profile.
From the checkout root run

```sh
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off
unset GONOPROXY GOPRIVATE
export TESSORA_TEST_CHROME="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
docker pull dexidp/dex@sha256:f579d00721b0d842328c43a562f50343c54b0048ef2d58d6b54e750c21fc7938
docker pull postgres:16-alpine
python3 -Bu tests/managed/run.py
go vet ./...
sh tests/integration.sh -timeout 4m -v
```

The last command also needs nats-server and the SeaweedFS image. Keep the
generated data disposable. The runner scopes TLS exceptions to two ephemeral
public key pins in an isolated Chrome process. Do not reuse credentials, trust
stores or persistent database volumes. The bootstrap role applies migrations.
Application traffic uses a non-superuser without BYPASSRLS. The separate
TestUpgrade exercises migration grants.

1. A publishes one inspection workflow. Each host startup executes that same
   release and checks completion. B starts at 1.0.0.
2. Authenticate on A via Dex and consume the callback on B. Reject callback
   replay and require the Secure, HttpOnly, Strict host cookie. A designer
   cannot manage packs. Changing the member role invalidates the old session.
   Reauthenticate. Reject bad CSRF and a wrong namespace path. The latter
   exercises route scoping only.
3. Check one release, stage maintenance 1.1.0 and restart B. Require stale A
   readiness 503 and status 409 without a revision parameter. A real stage
   request with the current revision and correct manifest must also fail on A.
4. Stage 1.0.0 on B and restart A. Require the inverse fence. Check the active
   reader before disabling the member, then require 401, an empty token
   input and focus on Sign in. Inspect exactly five events in revision order
   (adopt, stage, activate, stage, activate), one release and four completions.

On each stale OS a separate probe uses the same build and configuration to
require Store.Start and Store.Tick to return ErrConflict. No browser endpoint
exposes these probes. All four runs finish synchronously. For a deferred
timer handoff see TestPinnedReaderHandoff in the integration suite. That test
runs in a single process.

## VoiceOver on macOS

Run `python3 -B tests/managed/voice.py`. Open its printed loopback URL in
Safari and use VoiceOver with no credentials. The endpoint serves the same
Studio assets and synthetic API results. Restart the fixture to reset.
Use Tab or Option-Tab according to Safari settings. Stop the server with
Control-C and restore the initial VoiceOver state when finished.

| Action | Required observation |
|---|---|
| Activate the skip link | Focus on the named workflow canvas |
| Connect, then Domain packs | Dialog name and restart notice spoken |
| Check maintenance 1.1.0 | One release, zero unsupported, zero damaged spoken |
| Schedule | Selected version and restart instruction spoken |
| Escape | Focus and speech return to Domain packs |
| Reopen and cancel | Synthetic 403 without a draft clears the session and returns focus to Sign in |

Record OS, browser, speech and focus separately. For a second pass with real
local OIDC and Chrome, use `python3 -Bu tests/managed/run.py --voice`.
Confirm each prompt only after hearing the expected phrase. Keyboard automation,
a visible focus ring and a running VoiceOver process cannot establish speech.
Never collect raw identity responses or record the authentication screen.
