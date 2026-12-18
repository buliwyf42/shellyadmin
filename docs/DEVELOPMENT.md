# Development

## Tooling

Backend:

- Go at least the `go.mod` directive — read it there, not here (it moved
  1.24 → 1.25 in v0.1.16 because gin v1.12.0 pulls `quic-go/quic-go` for
  HTTP/3, and 1.25 → 1.26 with the dependency group in #115). CI and the
  Docker build run a newer toolchain than the floor — the version lives
  in `docker/Dockerfile` and `.github/workflows/test.yml`, kept in step
  by the `Toolchain sync` check.
- `golangci-lint` v2 (the v1 → v2 migration landed in v0.1.6; older
  binaries fail to load `.golangci.yml` because the schema changed).
  Install the version pinned in the lint step of
  `.github/workflows/test.yml` — the binary must be built with a Go ≥ the
  toolchain it analyzes, so an older one panics with `file requires newer
  Go version` instead of reporting findings.

Frontend:

- Node 20.19+, 22.13+ or 24+ — the eslint and vite floors; both exclude
  odd-numbered releases. Nothing enforces this (there is no `engines`
  field), so it is a floor by convention. CI and the image use the tag in
  `docker/Dockerfile`.

## Local Workflow

### Backend

```bash
make dev-backend
```

### Frontend

```bash
cd web
npm install
npm run dev
```

The Vite dev server listens on `5173` and proxies backend requests to `127.0.0.1:8080`:

- `/api`
- `/health`

Use the Vite URL for interactive frontend work:

```bash
http://<dev-host>:5173
```

Use the Go app directly on `8080` when testing embedded production assets.

For UI consistency checks, verify both:

- the Devices table `Last Success` column
- the per-device detail `Last Success` field

Both should follow the same locale-aware relative/absolute time policy from ADR-0007.

## Production Build

```bash
make build
```

The production-oriented path is the same one used for Docker builds:

- build the Svelte frontend
- sync it into `cmd/shellyctl/dist`
- compile the Go binary with embedded static assets

To rebuild only the frontend bundle that the Go app embeds:

```bash
make frontend
```

To sync frontend assets without reinstalling dependencies:

```bash
make frontend-sync
```

## Tests

### Backend

```bash
go test ./...
go vet ./...
golangci-lint run ./...
```

Coverage as of v0.1.18 (after the M3 testability foundation):

- `internal/core/firmware`: ~71% — JSON-RPC translation paths,
  `Schedule.*`-based auto-update, gen<2 short-circuits, RPC error
  sentinel handling. Shared httptest fixture `fakeShelly` lives in
  `internal/core/firmware/helpers_test.go` — reuse it for new firmware
  tests.
- `internal/core/scanner`: ~39% — JSON-RPC failure-handling branches
  and `LastSeen`/`AuthLockedUntil` clock contract via FakeClock. The
  CIDR / mDNS / `ScanSubnets` concurrency code is intentionally
  out-of-scope for unit tests.
- `internal/core/setters`: ~56% — payload-shape contracts, percent
  clamping, the 404/-32601 method-not-found path, and the `(bool, string)`
  / `(ok, supported, message)` returner shapes.
- `internal/core/provisioner`: ~62% — section-by-section coverage plus
  the multi-section integration smoke
  (`TestProvisionDevice_MultiSectionSmoke`) that pins
  `Shelly.SetAuth` HA1 = `SHA-256("admin:serial:pass")`.
- `internal/core/clock`: 100% — small enough to fully cover.

Services that orchestrate background jobs (`internal/services/app_jobs.go`,
`internal/services/app_backup.go`) have representative happy-path and failure
coverage. Add new tests alongside the existing files when you extend those
flows.

#### OnClient + Clock injection (testability seams)

Device-talking packages (`scanner`, `firmware`, `setters`) ship in two
layers: a public `…WithOptions` / `New(opts)` entry point that builds a
`*shellyclient.Client`, and a `…OnClient(ctx, client, …)` seam that
accepts a pre-built client. New tests should drive the OnClient seam
against a `httptest.NewServer` so they don't hit the network. Anything
time-sensitive (`LastSeen`, `AuthLockedUntil`, `CheckedAt`) takes a
`clock.Clock`; pass `clock.NewFake(anchor)` and `Advance(d)` for
deterministic assertions. See ARCHITECTURE.md "Testability seams" for
the broader pattern and `helpers_test.go` for the fixture.

### Frontend

```bash
cd web
npm test            # Vitest + jsdom — one-shot
npm run test:watch  # Vitest watch mode
```

Tests live next to the code they cover (`src/**/*.test.ts`). The harness uses
jsdom so DOM-touching helpers run without a real browser.

> Local quirk: vitest 4.x can fail to start its workers if the project
> path contains a literal `+` — the worker module URL ends up
> double-decoding `%20+%20` as a space. CI runs in a clean path and is
> unaffected. If you hit this locally, move the working tree to a path
> without `+`.

### Bundle-size budget

After `npm run build`, CI enforces a raw + gzip budget on the generated JS
and CSS. Run it locally before pushing a change that grows the bundle:

```bash
cd web
npm run build
npm run check:bundle-size
```

The budgets live in `web/scripts/check-bundle-size.mjs` and should only be
raised intentionally, with a note in the PR explaining the growth.

## Development Mode

Development should allow:

- frontend served from disk or dev server
- backend run locally

Production should use:

- embedded frontend assets in the Go binary

## Design Principles

- single-container deployment remains the primary product target
- SQLite remains the default and expected datastore
- workflows should optimize for operational safety over automation
- provisioning should stay guided-first

## Current Gaps

The architecture is documented, but some product-facing pieces are still in progress:

- export flows (devices, logs, templates, jobs)
- advanced mode gating in settings
- richer preview/dry-run flows for risky operations
- broader action discovery for device components where protocol support is reliable

## Deployment Workflow

All edits are made **locally on macOS**. Production runs the image as a
**compose stack** named `shellyadmin`, managed through a container-management
UI on the Docker host. The stack files live on the host under
`<stacks-dir>/shellyadmin/{compose.yaml,.env}`.

### Release path

1. Bump `VERSION` + `web/package.json` + lockfile, update
   `CHANGELOG.md`, commit, lightweight-tag `vX.Y.Z`, push
   `git push origin main vX.Y.Z`.
2. `publish-image.yml` builds and pushes `ghcr.io/buliwyf42/shellyadmin:vX.Y.Z`
   and `:latest` (~17–22 min) and auto-creates the GitHub Release.
3. In the container manager: pull the new image, then **recreate** the
   `shellyadmin` stack. The stack pins `:latest`, so pull + recreate is the
   full upgrade. SQLite persists across recreates because of the
   host-data-dir → `/data` bind mount.

   **`start_stack` and `restart_stack` do NOT swap the image** (verified
   2026-07-17, v0.5.7 deploy). `start_stack` is `docker compose up -d`, which
   no-ops on an already-running stack; `restart_stack` is `docker compose
   restart`, which restarts the *existing* container. Both return
   `{"success": true}` while the container keeps its old `ImageID` and its
   uptime — the return value says nothing about what happened.

   **Use the container manager's one-step update action** for a pure image
   update — via the MCP server that is `batch_update_containers` with the
   `shellyadmin` container id. It pulls, recreates and starts in one call and
   preserves ports, caps, the `/data` bind mount and the Traefik labels.
   Measured on the v1.2.0 deploy (2026-09-16): `running` + `healthy` within
   about six seconds, `RestartCount 0`.

   **Do not use `down_stack` + `start_stack` for this.** It was the recipe
   here until v1.2.0 and it went wrong on this very container on 2026-07-22 —
   the stack stayed down for minutes and did not come back reliably. Keep it
   for a compose-file change, where the container has to be recreated from new
   configuration anyway.

   Then **verify against the container, not the tool output** — the update
   call returns `{"success": true}` for a no-op just as readily, and it hands
   back a *new* container id, so read the one it names. The container's own
   `Config.Labels` are not evidence either: after the v1.2.0 recreate they
   still said `org.opencontainers.image.version: v0.6.0`. The chain that
   holds is container `Image` → the `list_images` entry with that id → its
   `repoDigests` → the digest GHCR serves for the tag. Finish with a
   read-only call that exercises the new code (for v1.2.0: `scan_status`
   returning `job_id` / `started_at`) — a green build proves the build, not
   the answer the service gives.

### Stack shape

- Image: `ghcr.io/buliwyf42/shellyadmin:latest` (pinned by tag mover,
  not by digest — operator pulls explicitly before recreate).
- Ports: `8100:8080` (SPA + HTTP API), `8101:8081` (MCP listener;
  only binds when enabled in Settings UI or env-overridden).
- Volumes: host data dir → `/data` bind mount.
- Networks: an external Docker network (`<external-network>`).
- Hardening: `read_only: true` + `tmpfs: /tmp`, `cap_drop: [ALL]`
  with `cap_add: [CHOWN, DAC_OVERRIDE, SETGID, SETUID, KILL]`,
  `no-new-privileges:true`, `pids_limit: 256`, `init: true`.
  **`KILL` is mandatory when `init: true`** — tini (PID 1, running as
  root) needs `CAP_KILL` to forward SIGTERM across the UID gap to
  `shellyctl` (running as the `shelly` user after `su-exec` in the
  entrypoint). Without it, `[FATAL tini (1)] Unexpected error when
  forwarding signal: 'Operation not permitted'` fires on every
  graceful stop, the deferred `runtime_locks.Release` never runs,
  and the next boot panic-loops on a stranded lock row until the
  staleness window (60 s on v0.3.3+, 5 min on v0.3.0–0.3.2)
  expires. Discovered the hard way on the v0.3.3 production deploy
  (2026-05-12).
- Env in `.env` (managed via the container manager's UI, never committed):
  `SHELLYADMIN_PASS_HASH` (argon2id PHC from `shellyctl hash-password`),
  `SHELLYADMIN_SECRET` (cookie secret), `COOKIE_SECURE=false`
  (trusted-LAN posture). `SHELLYADMIN_USER` is **not** set in
  the stack `.env` — it defaults to `admin` from
  [main.go](../cmd/shellyctl/main.go) (`getenv("SHELLYADMIN_USER",
  "admin")`). v0.2.0 removed the **plaintext-password** env var
  (`SHELLYADMIN_PASS`), not the username concept. The login
  handler still compares against `cfg.User` —
  override `SHELLYADMIN_USER` if `admin` is too predictable.

### Pre-deploy snapshot (rollback point)

Before recreating the stack on a release, snapshot the SQLite database:

```bash
SHELLYADMIN_DATA_DIR=<data-dir> scripts/snapshot-prod-db.sh <user@host> vX.Y.Z
```

The script runs `sqlite3 .backup` on the host, checks the copy with
`PRAGMA integrity_check`, and writes `shellyctl.db.pre-vX.Y.Z-<epoch>`. These
pile up by design as rollback points. **Do not use `cp` instead** — the
database runs in WAL mode, so copying `shellyctl.db` alone leaves out
everything since the last checkpoint (on 2026-10-06 the `-wal` file was five
hours newer than the `.db`). Snapshots taken with `cp` before 2026-10-07 may be
missing that tail.

### Historical (pre-v0.2.8)

Before 2026-05-11 production ran the image as a standalone container
via `docker run` driven by `rsync + ssh docker build` from the mac.
That recipe still works for a one-off dev rebuild, but production has
moved to the compose stack. Don't reintroduce the standalone path
as the default deploy in this doc — it would conflict on ports
`8100/8101` with the stack-managed container.

### Versioning at build time

The Dockerfile reads the `VERSION` file at the repo root as the
default version when no `--build-arg VERSION=` is passed. Local
builds show the real version in the navbar and About page. GHCR
builds receive `--build-arg VERSION=` from the git tag.
**On each release, update both `VERSION` and `web/package.json`.**

## Release Cadence Convention

VERSION + `web/package.json` + lockfile bump together on every release. Tag is lightweight (`git tag vX.Y.Z`, no `-a`); push needs `git push origin main vX.Y.Z` because `--follow-tags` only auto-pushes annotated tags. CHANGELOG header convention is `## [X.Y.Z] - YYYY-MM-DD — em-dash subtitle`; the publish-image workflow extracts the subtitle for the auto-created GitHub Release title.

### Post-release verification

A tag push is not the end of the release — `publish-image` can fail *after* it
has already pushed and signed (the v0.6.4 Trivy block did exactly that, see
[CI-AND-DEPENDENCIES.md](CI-AND-DEPENDENCIES.md)). Check the four things the workflow cannot check for you:

```bash
# 1. which steps actually ran — the run conclusion does not say which half landed
gh run view <run-id> --json jobs --jq '.jobs[0].databaseId' \
  | xargs -I{} gh api repos/buliwyf42/shellyadmin/actions/jobs/{} --jq '.steps[] | "\(.conclusion)\t\(.name)"'

# 2. release notes == the CHANGELOG section they were lifted from
diff <(gh release view vX.Y.Z --json body --jq .body | grep -v '^$') \
     <(awk '/^## \[X.Y.Z\]/{f=1;next} /^## \[/{f=0} f' CHANGELOG.md | grep -v '^$')

# 3. the moving tag actually moved
T=$(curl -s "https://ghcr.io/token?scope=repository:buliwyf42/shellyadmin:pull&service=ghcr.io" | python3 -c "import sys,json;print(json.load(sys.stdin)['token'])")
for tag in vX.Y.Z latest; do curl -sI -H "Authorization: Bearer $T" \
  -H "Accept: application/vnd.oci.image.index.v1+json" \
  "https://ghcr.io/v2/buliwyf42/shellyadmin/manifests/$tag" | grep -i docker-content-digest; done

# 4. signature — identity must name THIS tag, and the commit must be the release commit
cosign verify --certificate-identity-regexp 'https://github.com/buliwyf42/shellyadmin/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  ghcr.io/buliwyf42/shellyadmin:vX.Y.Z
```

**Expect exactly two signatures**, one per tag the workflow signs (`vX.Y.Z`
and `latest`) at the same digest. v0.6.4 and v0.6.5 carry **three**, because
`metadata-action` emitted `latest` twice until the duplicate `type=raw` line
was removed. v1.2.2 (2026-10-06) carries two, so the fix holds — keep counting,
and if it is ever three again the raw line is back or `flavor.latest` changed.
`cosign verify` prints one JSON object per signature.

Without `cosign`, the count and the identity can be read straight from the
registry — cosign stores the signatures as a manifest tagged
`sha256-<digest>.sig`, one layer per signature, each carrying its Fulcio
certificate:

```bash
D=<digest without the sha256: prefix>   # from check 3 above
curl -s -H "Authorization: Bearer $T" -H "Accept: application/vnd.oci.image.manifest.v1+json" \
  "https://ghcr.io/v2/buliwyf42/shellyadmin/manifests/sha256-$D.sig" \
  | python3 -c "import sys,json; [open(f'/tmp/sig{i}.pem','w').write(l['annotations']['dev.sigstore.cosign/certificate']) for i,l in enumerate(json.load(sys.stdin)['layers'])]"
for f in /tmp/sig*.pem; do openssl x509 -in "$f" -noout -ext subjectAltName | tail -1; done
```

Each SAN must read `…/publish-image.yml@refs/tags/vX.Y.Z`, and the
certificate's `1.3.6.1.4.1.57264.1.3` extension carries the release commit.
This checks count, identity and commit — **not** the signature itself against
Rekor; that half still needs `cosign verify`.

`cosign` is not installed on the dev machine; download the pinned release and
check it against sigstore's own signed checksums before trusting it (identity
`keyless@projectsigstore.iam.gserviceaccount.com`, issuer
`https://accounts.google.com` — *not* a GitHub Actions identity). If it fails
with `docker-credential-desktop not found`, point `DOCKER_CONFIG` at an empty
directory so it falls back to anonymous pulls.

## CI Gates & Branch Protection (v0.3.4)

The repo is on a GitHub Pro personal account — Pro is what makes branch protection + native auto-merge enforceable on a private repo (on Free they can be created but are not enforced); on public repos these features are free. The `main` branch is protected:

- **8 required status checks** (the `name:` fields of the jobs in `.github/workflows/test.yml`): `Release-file version sync`, `Toolchain sync`, `Go tests`, `Go vulnerability check`, `Go lint`, `Frontend build`, `Docker image build`, `Docs lint`. The last one (`image-build` job) smoke-builds `docker/Dockerfile` single-platform amd64 on every PR + push — it closes the gap where a breaking base-image bump previously only surfaced 17-22 min into `publish-image.yml` at release time.
- **`Docs lint`** (`docs-lint` job, required since 2026-10-06) runs `.claude/skills/doku-sync-shellyadmin/lint.sh` on every PR + push. Doc drift therefore blocks the merge — Dependabot's auto-merge included — so a PR that renames a file, cuts a release or adds an MCP tool has to bring its docs along. Its branch-protection check (9) cannot run in CI — `GITHUB_TOKEN` has no read access to protection rules — so adding or removing a required check is caught only by the local run; update this list in the same step.
- **Require a PR before merging**, 0 required approvals (0 so solo Dependabot auto-merge isn't blocked on a human review). `enforce_admins=false` — the operator can still push the release commit directly to `main`; the rule binds PRs, not admin. Direct pushes print a warning but go through.
- **Dependabot** (`.github/dependabot.yml`) is grouped (npm dev/prod, gomod, docker, github-actions) and `.github/workflows/dependabot-auto-merge.yml` enables GitHub auto-merge on patch/minor Dependabot PRs — the merge only fires after the required checks pass, so CI is never bypassed. Major bumps stay manual. To regroup pre-existing ungrouped PRs after a config change, comment `@dependabot recreate`.

**Toolchain alignment:** CI's `setup-go` / `setup-node` must match the `golang:` / `node:` tags in `docker/Dockerfile`, and the `go.mod` directive is the floor — it may lag the toolchain but must never outrank it. The `Toolchain sync` job enforces all three; read the current numbers there, not here. Being *required* is what makes it useful against Dependabot: a base-image bump is `semver-minor`, so without a failing required check `gh pr merge --auto` would land it with CI still on the old toolchain — which is why there is no `ignore` rule for `golang` in `.github/dependabot.yml`.

`golangci-lint` is the one link the job cannot check — nothing machine-readable ties a release to the Go it was built with — and it must be built with a Go ≥ the toolchain it analyzes: v2.6 (built with 1.25) panicked on the 1.26 stdlib, v2.12 (built with 1.26) on the 1.27 stdlib, both with `file requires newer Go version`. It has to be bumped by hand alongside `go-version`; the comment on the lint step carries the detail. Because the drift check now forces `setup-go` to move in the same PR as the image, that panic surfaces where it belongs instead of in an unrelated PR (as it did in #110).

### Workflow token permissions (post-public-flip gotcha)

When a repository is flipped from private to public, GitHub silently resets `default_workflow_permissions` to `read`. The publish-image workflow declares job-level `permissions: contents: write`, which should override the default — but in practice the `gh release create` step at the end of the workflow comes back with `401 Bad credentials` instead of the expected 403, suggesting GitHub's token-minting path does not respect job-level upgrades from a read-only default for this CLI handshake. The v0.5.0 release tripped this; the image built, signed, and pushed correctly, but the auto-Release step failed.

Fix is one API call after flipping public:

```bash
gh api -X PUT repos/<owner>/<repo>/actions/permissions/workflow \
  -f default_workflow_permissions=write \
  -F can_approve_pull_request_reviews=false
```

Verify with `gh api repos/<owner>/<repo>/actions/permissions/workflow`. After this, future tag pushes auto-publish Releases again. If a release tag has already failed mid-flow, create the Release manually with `gh release create vX.Y.Z --title "vX.Y.Z — subtitle" --notes-file …` — the image and signatures are already in GHCR, only the Release entry is missing.

## Deploying a release to the running container — measured, 2026-09-16 (v1.2.0)

Moved from `CLAUDE.md` on 2026-12-18.


A merge is not a deploy. The instance runs a published image, so `main` moving changes nothing
about it; v1.2.0's fix sat on `main` for a day while the container kept serving v1.1.1 and the
defect with it.

**For a pure image update, use the container manager's one-step update action** (Dockhand
`batch_update_containers`), not `down_stack` + `start_stack`. The down/up pair is what
`docs/DEVELOPMENT.md` used to prescribe and what went wrong on this container on 2026-07-22 — it
stayed down for minutes and did not come back reliably. The one-step update pulls, recreates and
starts in one go: measured 2026-09-16, the new container was `running` + `healthy` within ~6 s,
`RestartCount 0`, ports, caps, bind mount and Traefik labels preserved. `start_stack` on a running
stack remains a no-op that pulls nothing.

🩸 **Verify against the container's `ImageID`, never the tool's return value and never the
container's own labels.** `batch_update_containers` returns `{"success": true}` for a no-op as
readily as for a real swap; it also returns a **new container id**, so keep reading the one it
names. And the recreated container's `Config.Labels` still advertised
`org.opencontainers.image.version: v0.6.0` — stale by two releases, as it had been while v1.1.1 ran.
The chain that actually holds: container `Image` → `list_images` entry with that id → its
`repoDigests` → the manifest digest GHCR serves for the tag. On 2026-09-16 that was
`97c0e766…` → `@sha256:bfe15089…` = the digest of both `v1.2.0` and `latest`, image label
`version: v1.2.0`, `revision: 596b7e95…` (the release commit).

🩸 **The image is not the point — the answer is.** A green build proves the build. Finish with a
read-only call that exercises the new code: for v1.2.0 that was `scan_status` returning `job_id` /
`started_at`, absent before the deploy and present after. No scan needs to be started for this.
For a release with no behaviour change (v1.2.2, 2026-10-06: only the SQLite driver moved), the
already-connected MCP client was dead (next bullet) and no token was at hand; the public
`GET /api/setup/status` answered `{"configured":true}` — it reads `admin_credentials` through the
new binary and driver, which is the change under test. Pick the probe for what the release changed.

🩸 **An MCP client's session dies with the container it was talking to, and the error looks like an
outage.** After the recreate, every `scan_status` through the already-connected MCP client returned
`Session terminated` while the server was demonstrably fine (container `healthy`, log line
`MCP server starting addr 0.0.0.0:8081`). That is a client-side Streamable-HTTP session pointing at
a process that no longer exists. A fresh HTTP session against the same listener answered immediately.
**Check the service first — `RestartCount`, health, the startup log — before concluding the deploy
broke something.**

**Corrected in v1.5.1: "not a fix on the server" was wrong.** The cause was server-side: the listener
ran the go-sdk Streamable-HTTP handler in session mode, which keeps `Mcp-Session-Id` in memory and
answers an id from the previous process with `404 session not found`. The desktop client does not
recover from that (`Upstream handshake changed; restart the MCP client`) and stays dead until the app
restarts, even while the connector list shows it as `connected`. The listener is now stateless, so
an already-connected client keeps working across a restart.

**Measured on the v1.5.1 deploy (2026-11-30):** `tools/list` and `tools/call` with an invented
`Mcp-Session-Id` against the live port → `200`, no session id issued. Then, with the desktop client
connected to v1.5.1, a container restart on the same image (new process, new PID): the already-connected
connector answered `list_devices` straight away, no app restart. 🩸 A connector that connected
**before** the fix stays dead regardless — its session predates the stateless server, so the first
deploy of v1.5.1 itself still needed one app restart. **Version change measured too (v1.5.1 → v1.5.2,
2026-11-30):** right after the recreate, `scan_status` through the already-connected connector
answered, no app restart. The "handshake changed" wording does not mean the client compares
`serverInfo.version`; stateless holds across releases.

**Release path itself** is `docs/DEVELOPMENT.md`; the one addition from this cut: with the auto-mode
guard active, a direct release push to `main` is refused as a CI bypass. Routing the release commit
through a PR (squash, the repo's usual shape) runs the required checks over it and lands the
same content — strictly stricter than the admin bypass the docs allow, and the better default.
