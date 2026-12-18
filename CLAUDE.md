# ShellyAdmin — notes for Claude

Only what the code does not tell you: commands, hidden couplings, the deploy path and the traps, each
with its reason. Measurements, history and long forms live in `docs/` (pointers below). When you learn
a new trap, add one line here and the evidence to the matching `docs/` file — not a section here.

The repo is public (`buliwyf42/shellyadmin`) and its docs are English.

## Stack in one breath

Go single binary (`cmd/shellyctl`, wiring in `internal/services/app.go`), Svelte + TypeScript SPA in
`web/` embedded via `//go:embed` (`make frontend` copies `web/dist` → `cmd/shellyctl/dist`), SQLite via
`modernc.org/sqlite` (no CGO). Only Shelly Gen2+ (JSON-RPC on `/rpc`); Gen1 is not supported.

Toolchain versions: never write them as prose — the `Toolchain sync` job in `.github/workflows/test.yml`
and `docker/Dockerfile` are the source, prose went stale twice. The `go.mod` directive is the floor;
the same job fails if it ever outranks the CI toolchain.

## Commands

```bash
# Backend
go vet ./... && golangci-lint run ./... && go test ./...
go run ./cmd/modelschema          # after any field change in AppSettings / ComplianceRules; CI checks drift, local build does not
# Frontend (in web/)
npm ci && npm run lint && npm run format:check && npm run test:coverage && npm run build && npm run check:bundle-size
# Docs (same script is the required `Docs lint` check)
bash .claude/skills/doku-sync-shellyadmin/lint.sh
# Dev: backend on :8080 (login admin / dev-secret), Vite on :5173 proxying /api
make dev-backend
npm --prefix web run dev
```

- `golangci-lint` must be the version pinned in `test.yml`: a binary built with an older Go panics with
  `file requires newer Go version` instead of reporting findings.
- Before any Go dependency bump, check that no module requires a newer Go than `go.mod` (v0.1.14 broke CI
  that way):
  `go list -m -f "{{if .GoVersion}}{{.GoVersion}} {{.Path}}@{{.Version}}{{end}}" all 2>/dev/null | sort -V -r | head -10`
- vitest fails to start workers if the checkout path contains a literal `+`.

## Working rules

- **Passwords never on a command line.** `SHELLYADMIN_PASS`, `SHELLY_ADMIN_PASSWORD`,
  `SHELLYADMIN_SECRET` and similar go into a variable via `op read` or come from the environment —
  reason: "don't ask again" stores the whole command, password included, in
  `.claude/settings.local.json` (14 such rules were found and removed on 2026-12-18).
- Nothing secret in the repo: no tokens, no passwords, no `op://` paths with content. LAN IPs/MACs are fine.
- Every change goes through a PR — `main` is protected and the auto-mode guard refuses a direct push.
  Commit with explicit paths (`git commit --only <files>`), parallel sessions share worktrees.
- No AI attribution in commits, PR bodies, tags or release notes (operator ruled this twice).
- Required checks on `main`: `Release-file version sync`, `Toolchain sync`, `Go tests`,
  `Go vulnerability check`, `Go lint`, `Frontend build`, `Docker image build`, `Docs lint`.
  Adding or removing one means updating this list and `docs/DEVELOPMENT.md` — CI cannot read branch
  protection, only a local `lint.sh` run catches it.
- Read this file and `docs/` before querying `gh`: most "new" red runs are documented history.

## Traps: CI, dependencies, release — details in [docs/CI-AND-DEPENDENCIES.md](docs/CI-AND-DEPENDENCIES.md)

- A green Dependabot PR that stays open is the auto-merge gate, not a failure: a grouped PR reports the
  highest member's update-type, and its `previous-version`/`new-version` belong to another member — read
  the PR body table. Triage: skill `dependabot-triage`.
- Docker digest-only bumps are reported as `semver-major`; the gate accepts them via the backtick
  formatting `fetch-metadata` puts on a digest. If that formatting changes, they stop auto-merging.
- `typescript` is excluded from its group and ignored `>=7` in `.github/dependabot.yml` until
  `typescript-eslint` accepts TS 7; drop both together.
- `Dependabot auto-merge` ending in `startup_failure` with zero jobs = GitHub's `pull_request_target`
  block; the reason is only on the run's web page. Missed runs are not replayed — `@dependabot rebase`.
- `continue-on-error` steps report `success` in the API even when they failed; read the job log.
- Pushing a commit onto a Dependabot branch ends Dependabot's rebases of it.
- `gh pr merge --delete-branch` checks out the base and pulls in your worktree; an unknown reflog entry
  is your tooling first. A "merged into main" filter is blind to the branch someone is working on now.
- A failed `publish-image` run may already have pushed and signed the image — read the step list, not
  the conclusion. A Trivy block on a base-image package CVE is fixed by `apk upgrade`, not a digest bump
  (the pin may already be the newest digest).
- `gh run list --status failure` is an archive; read the newest run per branch plus open PRs.

## Deploy — details in [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) (§Release path, §Deploying a release)

- A merge is not a deploy. Release and deploy procedure: skill `release-deploy`.
- Use the container manager's one-step update (`batch_update_containers`); `start_stack` /
  `restart_stack` return success and keep the old image.
- Verify by `ImageID` → `repoDigests` → GHCR digest, then a read-only call that exercises the new code.
  Tool return values and the container's `org.opencontainers.image.version` label are not evidence.
- `Session terminated` from an MCP client right after a recreate: check container health first.

## Code invariants that fail silently — background in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md), [docs/SECURITY.md](docs/SECURITY.md), [docs/SHELLY-API.md](docs/SHELLY-API.md)

MCP (`internal/mcp/`, ADR-0011):
- 21 tools: 13 read-only, 8 state-changing. Every state-changing tool previews without `confirm: true`.
  Nothing that mutates ShellyAdmin's own config (settings, credentials, templates, provision, logs) is
  exposed. Tool count is linted against the docs.
- One `AppService` is shared by main.go, API and MCP. Never wire `mcp.Build` (fresh service) into main.go —
  it gave MCP its own reservation maps and lifecycle until v1.4.0.
- The HTTP listener is stateless so clients survive restarts; a tool that makes server→client requests
  (sampling, elicitation, roots) would break that.
- New secret-bearing field → redactor first (`internal/mcp/redact.go`, `backup.RedactTemplateSecrets`).
- Lists built from `models.Device` need a slim projection — full payloads exceed client output caps.

Data and auth:
- New sealed column → add to `RotateSealedColumns`, or key rotation orphans it.
- `UpsertDevices` has scan-confirm semantics: the slice is the complete found set, every other row gets
  a miss. Only the scan confirm may use it; a narrow `confirm_scan` penalises the rest of the fleet.
- A field tagged `json:"-"` also vanishes from internal JSON round-trips (job results), not only the API.
- A route's PAT scope is not the effect's scope: settings that grant authority join
  `adminOnlySettingsChanged`, device/bulk actions with firmware effect join `firmwareClassAction`.
- Settings knob pattern (field, default, `Normalize()` bounds, `…FromSettings`, UI, TS type): see the
  App Settings section in `docs/ARCHITECTURE.md`.
- New device-talking call site: public `…WithOptions` + `…OnClient` seam, time via `clock.Clock`.

Shelly API:
- Method-not-found arrives as code `404` as well as `-32601`.
- Update availability is `firmware.IsNewer` (semver), never `!=` — beta devices sit ahead of stable.
- There is no `OTA.SetConfig`; auto-update is a `Schedule.*` job calling `Shelly.Update` with
  `origin: "shelly_service"`. `stage` is a slot, not a floor.
- Check every new RPC or config path against `Shelly.ListMethods` / `GetConfig` on a real device or the
  API docs — several beta-changelog-based calls never existed.
- Creating a device backup (`Sys.CreateBackup`) writes Wi-Fi/MQTT/Cloud secrets to an unauthenticated
  endpoint unless encrypted, and cannot be deleted. Never as a "read-only" probe.
- `mqtt.ssl_ca` / `ws.ssl_ca` accept only `""`, `"*"`, `"ca.pem"`, `"user_ca.pem"`.
- `firmware.IsFeatureFrozen` is a static SKU allowlist; extend only with a confirmed SKU.

## Fleet operations — details in [docs/FLEET-OPERATIONS.md](docs/FLEET-OPERATIONS.md)

- Scans and `confirm_scan`: skill `fleet-scan`. Fleet firmware rollout: skill `fleet-ota`.
- `online`, `ip`, `fw` on a device row are scan-time snapshots. Where a device is now: mDNS plus its
  unauthenticated `/shelly`.
- The production instance polls every device about every 60 s (from `192.168.211.88`). An "unpolled"
  experiment is not unpolled unless that instance is stopped.
- Cause of the random `premature end of data` OTA aborts is unknown; don't explain them from one pair of
  runs. Packet loss on the path predicted the persistent ones, RSSI did not.
- `updates.shelly.cloud` needs `curl -k`, and an unknown app answers exactly like a missing variant —
  always query a known-good app in the same run.
- Wrong credentials across the fleet trip the device-side brute-force lockout (`429`) on firmware 2.0.0+:
  fix the credential before rerunning a bulk job.
