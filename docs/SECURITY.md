# Security Model

## Intended Environment

ShellyAdmin is designed for:

- trusted LAN environments
- a single trusted operator
- local network device administration

It is not designed for:

- direct internet exposure
- multi-tenant use
- public API access

## Authentication

- single admin login
- session-cookie authentication
- login rate limiting
- POST logout
- optional TOTP 2FA with single-use backup codes (v0.3.0)
- personal access tokens (`pat_…`) with per-route scopes for headless
  callers; PAT-authed requests cannot mint, list, or revoke other PATs
  (v0.3.0)

### Admin credential storage

- Since **v0.4.0 (ADR-0017)** the operator login lives in the database
  (single-row `admin_credentials` table), not the environment. A fresh
  instance boots into **first-run setup** (`/setup`) where the admin account
  is created in the web UI; the stored value is an argon2id PHC hash,
  constant-time compared on login. No startup panic when unset — the server
  serves only the setup screen until configured.
- `SHELLYADMIN_PASS_HASH` (or `_FILE`) is now **optional**: if set on a fresh
  instance it is imported into the database once at boot (seamless upgrade),
  then ignored. Generate with `shellyctl hash-password <plaintext>`.
- Change the login later in Settings → "Operator Account". Recover a forgotten
  password with `shellyctl reset-auth --force`. It clears the login row and,
  in the same transaction, every server-side session, every personal access
  token, the TOTP enrollment and the lockout counters, so nothing issued under
  the old login keeps working. The server is in setup mode right away, unless
  `SHELLYADMIN_PASS_HASH[_FILE]` is set, which re-imports that login.
- Removed in v0.2.0: the deprecated plaintext `SHELLYADMIN_PASS` env var.
  v0.0.15 added `_HASH` and started warning on plaintext use; v0.2.0 closed
  the deprecation window.

## Session Security

- signed cookies
- `Secure` cookies supported for proxied TLS deployments
- sessions should be considered LAN-admin sessions, not internet-facing auth tokens

## Request Handling

- request size limits are enforced on JSON endpoints
- mutating operations require authenticated session access
- delete actions require explicit confirmation in UI
- preview coverage for risky actions is still being expanded

## Logging

Operator-facing logging is audit events in SQLite:

- stored in SQLite
- meaningful actions only
- intended as the in-app log surface

Secrets should never be written to logs in raw form.

## Provisioning Secrets

Current product decision:

- templates may contain real secrets
- auth groups may contain real secrets (`password` and/or `ha1`)

Required safeguards:

- secret-bearing templates should be clearly marked in the UI
- secret-bearing auth groups should be clearly marked in the UI
- exports should redact secret values by default
- password-derived device auth material should remain ephemeral during execution

### Encryption at Rest

Secrets stored in SQLite are encrypted with XSalsa20-Poly1305 (NaCl
secretbox). Sealed material includes:

- device credential `password` / `ha1` values (`credentials`,
  `credential_groups`)
- the MCP listener token persisted via Settings
- TOTP secrets and backup codes

The 32-byte key comes from `SHELLYADMIN_ENCRYPTION_KEY` (base64-encoded) or
`SHELLYADMIN_ENCRYPTION_KEY_FILE`. **Since v0.3.0 (ADR-0013) the key is
mandatory** — the server refuses to start without it. The pre-v0.3.0
auto-generated `${DATA_DIR}/shellyadmin.key` fallback was removed because a
key sitting next to the database shares its backup boundary: one stolen
volume snapshot defeated the encryption entirely. Upgraders: copy the legacy
file's contents to a secret store outside the data volume and point
`SHELLYADMIN_ENCRYPTION_KEY_FILE` at it (the startup error names the legacy
path when it detects one).

The key never leaves process memory at runtime; the SQLite file alone is not
enough to recover credentials. This defends against offline DB exposure
(stolen backup, container escape reading `/data`, misconfigured volume). It
does not defend against an attacker with live access to the running process.

#### Key backup

**Losing the key permanently orphans every sealed secret** — device
credentials, the MCP token, and TOTP enrollment. There is no recovery path.
Back up the key with the same rigor as the database, but in a **separate
location** (Docker secret, sops-encrypted file in a config repo, password
manager): keeping them in the same backup defeats the purpose of
externalizing the key.

#### Key rotation (`shellyctl rotate-key`)

`shellyctl rotate-key` re-encrypts every sealed value — device credentials,
credential groups, TOTP material, the persisted MCP token — from the
current key to a new one, in a single transaction. The admin login is
argon2id (not sealed) and unaffected.

Keys come from the environment, never argv (argv leaks into shell history
and `ps`): the current key from `SHELLYADMIN_ENCRYPTION_KEY[_FILE]` (the
same variables the server uses), the new key from
`SHELLYADMIN_NEW_ENCRYPTION_KEY[_FILE]`.

1. Stop the container. The command refuses to run while a server holds a
   fresh runtime-lock heartbeat — rotating under a live server would
   corrupt rows it writes concurrently.
2. Dry run (inside the container image or any host with the data dir):

   ```bash
   export SHELLYADMIN_NEW_ENCRYPTION_KEY="$(openssl rand -base64 32)"
   shellyctl rotate-key            # opens every blob with the old key, writes nothing
   ```

   A wrong current key fails here, before anything is touched.

3. `shellyctl rotate-key --force` — writes a timestamped DB backup
   (`shellyctl.db.backup-…`), then rotates. Any failure rolls the whole
   transaction back; the database is never left half-rotated. The
   auto-backup snapshots (`shellyctl.db.snap-*.sqlite`) are re-sealed too,
   one line per file; a snapshot that cannot be rotated is listed and still
   opens with the old key, so delete it before step 5.
4. Point `SHELLYADMIN_ENCRYPTION_KEY` / the key file at the **new** key and
   start the container. The old key no longer opens the database or its
   snapshots — only the pre-rotation backup from step 3.
5. Verify a refresh against an auth-protected device succeeds, then retire
   the old key and the pre-rotation backup.

Rollback: restore the backup file together with the old key.

Background for older versions (pre-rotate-key): any sealed row left in the
database after a manual key swap surfaces as a `decrypt …` error in
whatever reads it — credential listing breaks, the Settings read path
breaks on a stale MCP token, and a TOTP-enrolled login can lock the
operator out. The export-with-secrets → clear-all-sealed-surfaces →
swap-key → re-import procedure documented in this section's git history
still works as a fallback, but the command supersedes it.

## Network Scope

- scans may target any user-entered CIDR
- subnet-size and operational safeguards should still exist
- provisioning targets are validated as IP addresses and restricted to local/private/link-local ranges
- loopback, unspecified, and multicast targets are rejected for provisioning

## Operational Safety

- scan and refresh workflows use bounded worker pools
- concurrency limits cap active probes instead of spawning one goroutine per target

## Container Security

Recommended runtime posture:

- non-root user
- read-only root filesystem
- persistent writable data volume only where needed
- dropped Linux capabilities
- no-new-privileges

## TLS

The app itself does not need to terminate TLS.

Recommended pattern:

- optional reverse proxy terminates TLS
- app remains private and internal

## MCP Listener Token Hygiene

The MCP listener (`:8081`, ADR-0011) accepts its token two ways:

1. `Authorization: Bearer <token>` header — **preferred**.
2. First URL path segment (`http://host:8081/<token>/`) — kept because
   `mcp-remote`-style clients and Home Assistant make header configuration
   awkward.

**The path form writes the token into anything that logs request paths**:
reverse-proxy access logs, log aggregators consuming container stdout,
browser history if the URL is ever opened interactively, and shell history
when pasted into `curl`. The token authenticates every MCP tool including
the confirm-gated state-changing ones, so treat those logs as
secret-bearing.

Guidance:

- Use the Bearer header wherever the client supports it.
- If the path form is unavoidable behind a reverse proxy, redact the first
  path segment in the proxy's access-log format, or disable access logging
  for the MCP port.
- **Rotate on suspected exposure**: save a new token in Settings → MCP —
  the listener reconciles live, no restart needed. Instances locked via the
  `SHELLYADMIN_MCP_TOKEN` env var ignore Settings; change the env var and
  restart instead.
- After rotation, every MCP client needs the new token; stale clients fail
  closed with 401.

## Network Segmentation (M13)

ShellyAdmin's threat model assumes the LAN is hostile (ADR-0012 from
the consolidated review, post-v0.2.10). A compromised IoT device, a
visitor's phone on guest Wi-Fi, or a vulnerable smart appliance on
the same flat subnet is the highest-probability initial-access
vector. Operators are expected to mitigate at the network layer:

**Minimum recommended segmentation:**

- **Admin VLAN** — the operator workstation reaching the ShellyAdmin
  SPA at `:8100`. Restricted, MFA-protected if possible.
- **IoT VLAN** — Shelly devices, smart speakers, TVs, anything that
  speaks an unauthenticated LAN protocol. Egress to the Admin VLAN
  is blocked at the firewall (`deny inter-vlan` for source=IoT,
  dest=Admin). The ShellyAdmin container's outbound rules allow it
  to reach this VLAN; the reverse path is closed.
- **Guest VLAN** — visitor devices. No reach to Admin or IoT.

**Per-firewall examples:**

- *OPNsense*: separate interfaces per VLAN, "block from IoT_net to
  Admin_net" firewall rule before the default-allow rule.
- *UniFi*: traffic rules in the "LAN In" pipeline; assign each VLAN
  to its own network with `Inter-VLAN routing: disabled`.
- *Pure-Linux router*: `iptables -A FORWARD -i iot0 -o admin0 -j DROP`
  before the FORWARD-ACCEPT.

**Reverse-proxy posture:**

When ShellyAdmin sits behind a reverse proxy (typical homelab),
configure:

- TLS termination on the proxy (`COOKIE_SECURE=true` in compose).
- Operator-IP allowlist on the proxy if the SPA is reachable from
  outside the Admin VLAN.
- `SHELLYADMIN_TRUSTED_PROXIES=<proxy CIDR>` so the binary's
  `ClientIP()` reads `X-Forwarded-For` correctly. Per-IP rate-limit
  accounting depends on this, and since v1.4.0 so does the login
  lockout: it is keyed per account and client address, so without the
  setting every client is the proxy and one source can lock the
  operator out again.

## Off-Host Log Forwarding (M12)

The audit log is persisted in `audit_log` with the v0.2.11 hash
chain + append-only trigger. Tamper-evidence is on; tamper-
prevention against an attacker with filesystem access is not.
Forward logs off-host for a true append-only audit trail.

**Container stdout → Loki via Promtail:**

```yaml
# promtail-config.yaml fragment — pick up shellyadmin's structured
# slog output that v0.2.11 tees to stderr.
scrape_configs:
  - job_name: shellyadmin
    docker_sd_configs:
      - host: unix:///var/run/docker.sock
        filters:
          - name: name
            values: [shellyadmin]
    relabel_configs:
      - source_labels: [__meta_docker_container_name]
        target_label: container
    pipeline_stages:
      - json:
          expressions:
            level: level
            request_id: request_id
            risk_level: risk_level
            msg: msg
      - labels:
          level:
          risk_level:
```

**Useful Grafana panels / Loki alerts:**

- `count_over_time({container="shellyadmin"} |~ "login blocked: account locked" [1h])`
  — alert on >0 means brute-force attempt cleared rate-limit.
- `count_over_time({container="shellyadmin"} | json | risk_level="high" [24h])`
  — daily count of high-risk MCP/API actions; spike = investigate.
- `{container="shellyadmin"} | json | request_id="<id>"`
  — full forensic trace by correlation ID, paired with the
  matching `audit_log` row in SQLite.

The same approach works with Splunk, ELK, or any sink that consumes
Docker stdout JSON.

## Explicit Constraints

The current design intentionally does not include:

- multi-user RBAC
- public internet hardening beyond sensible defaults for a LAN appliance

## Implementation notes (moved from CLAUDE.md, 2026-12-18)

### Plaintext Password Removed

`SHELLYADMIN_PASS` (plaintext) was removed in **v0.2.0**. v0.0.15 added `_HASH` and started warning on plaintext use; v0.2.0 closed the deprecation window. The argon2id hash/verify in `internal/services/password.go` and the `shellyctl hash-password` subcommand remain — but as of first-run setup (below) `SHELLYADMIN_PASS_HASH` is no longer the *source of truth* for the login, only a one-time import seed.

---

### First-Run Setup — operator login in the DB (ADR-0017)

The operator login (username + argon2id hash) lives in the database, not the environment. See [docs/adr/0017-first-run-setup.md](./adr/0017-first-run-setup.md).

- **Storage**: single-row `admin_credentials` table (migration 031), accessed via `db.{Get,Save,Clear}AdminCredential` and the service helpers in [internal/services/app_auth.go](../internal/services/app_auth.go). NOT in `AppSettings` (which is mirrored to the SPA via `GET /api/settings` — a hash must never go there). The PHC hash is one-way, so it is stored verbatim, NOT secretbox-sealed.
- **Resolution**: the login handler resolves the credential at request time via `h.adminCredential()` ([internal/api/handler.go](../internal/api/handler.go)) — DB first, then a `cfg.User`/`cfg.PassHash` fallback kept so handler tests that seed `Config` (not the DB) still pass. The TOTP key uses the *resolved* username; the login lockout key is `loginLockKey(resolvedUser, c.ClientIP())` (v1.4.0, `internal/api/handler_auth.go`). 🩸 Keyed on the username alone, any peer could keep the single operator locked out from everywhere: 20 failures once, then one per 15 minutes, because an expired lockout does not reset the counter. Behind a reverse proxy the per-source key needs `SHELLYADMIN_TRUSTED_PROXIES`, otherwise every client is the proxy and the lockout is account-wide again.
- **Boot ([cmd/shellyctl/main.go](../cmd/shellyctl/main.go))**: the old "panic when `SHELLYADMIN_PASS_HASH` is empty" is GONE. `ImportEnvCredentialOnce(user, passHash)` imports a still-present env hash into the DB exactly once (only when no DB credential exists) — seamless upgrade for existing deployments. With no credential at all the server logs a setup-mode warning and boots anyway.
- **Setup mode**: no credential ⇒ the SPA renders the public setup screen (`/setup`) gated by `GET /api/setup/status` → `{configured: bool}`. `POST /api/setup` is the **only unauthenticated mutation** — public, rate-limited, one-shot (409 once configured), race-guarded by a service mutex + the single-instance lock. Since v1.4.0 it also rejects cross-site requests (`crossSiteSetupRequest`: `Content-Type: application/json` required, `Sec-Fetch-Site` same-origin/none, `Origin` host = request `Host`) — it has no CSRF token, and a `text/plain` fetch from any page on the LAN used to claim an unconfigured instance. DNS rebinding is not covered.
- **Change later**: `POST /api/account/credentials` (authenticated, **cookie-only** — a PAT cannot rotate the login that gates it). Verifies the current password, updates, then revokes all sessions (SPA redirects to `/login`). UI: `web/src/pages/settings/AccountCard.svelte`.
- **Recovery**: `shellyctl reset-auth --force` → `db.ResetAuth` deletes the login row **and** all sessions, PATs, the TOTP row and `login_state` in one transaction (v1.4.0), and prints the counts. It takes effect on a running server too. 🩸 Before v1.4.0 it deleted only the login row: every pre-reset cookie and PAT kept full API access, also in setup mode, and a re-setup under the same username still demanded the old TOTP factor. With `SHELLYADMIN_PASS_HASH[_FILE]` set, the env login is re-imported and setup mode is never reached. This is the forgotten-password path now that env is no longer authoritative.
- The encryption-key requirement (next section) is unaffected and still enforced — setup mode still needs `SHELLYADMIN_ENCRYPTION_KEY`.

---

### Encryption Key Required (v0.3.0)

S6 from the consolidated review (ADR-0013) closed the encryption-key auto-generation path in v0.3.0. The boot path's `loadEncryptionKey()` in [cmd/shellyctl/main.go](../cmd/shellyctl/main.go) refuses to start when neither `SHELLYADMIN_ENCRYPTION_KEY` nor `SHELLYADMIN_ENCRYPTION_KEY_FILE` is set. v0.2.11 added the deprecation warning; v0.3.0 turned it into a hard error.

Migration recipe for operators upgrading from v0.2.x with an auto-generated `{dataDir}/shellyadmin.key`: copy the file contents to a path outside the data volume (Docker secret, NixOS secret store, sops-encrypted file in the homelab config repo), then set `SHELLYADMIN_ENCRYPTION_KEY_FILE=/path/to/it` in the compose `.env`. The startup error message includes the legacy path when it's detected, so the recovery is one `cat` away.

Threat closed: a volume snapshot exfiltrating both the encrypted credentials in `shellyctl.db` AND the key file sitting next to it — defeated the at-rest encryption entirely. External key management = both halves no longer share a backup boundary.

**Key rotation (v0.5.3)**: `shellyctl rotate-key` re-seals every secretbox blob — credentials, credential groups, TOTP material, the MCP token inside the settings JSON — in ONE transaction (`internal/db/rotate.go` `RotateSealedColumns`). Old key from `SHELLYADMIN_ENCRYPTION_KEY[_FILE]`, new key from `SHELLYADMIN_NEW_ENCRYPTION_KEY[_FILE]`; without `--force` it's a dry run that verifies the old key opens everything. Writes a timestamped DB backup before applying; refuses while a fresh runtime-lock heartbeat exists (live server). Explicit-key seal/open variants: `secretbox.{Seal,Open}StringWithKey`. **A new sealed column anywhere must be added to `RotateSealedColumns`**, or rotation silently leaves it orphaned under the old key. Since v1.4.0 it also re-seals the auto-backup snapshots (`db.RotateSnapshots`, `shellyctl.db.snap-*.sqlite`, opened without migrations); 🩸 before that the retired key still opened every secret in up to 100 snapshot copies on the same volume. Snapshots that fail are listed — they still open with the old key. The pre-rotation `.backup-` file stays under the old key on purpose (rollback).

---

### Single-Instance Constraint (ADR-0015, v0.3.0)

The 030 migration adds a `runtime_locks` table; [internal/services/runtimelock](../internal/services/runtimelock/runtimelock.go) claims the `primary` row at startup, runs a 60s heartbeat, and releases on graceful shutdown. A second container starting against the same SQLite file finds a fresh row and refuses to boot — the error names the foreign hostname/pid + when the row will go stale.

A stale row (5+ minutes without heartbeat — covers `kill -9`'d previous container) is silently overwritten. Operators who don't want to wait the staleness window can run `shellyctl unlock --force` to clear the row manually.

Why: process-local state (rate-limit map, MCP listener, background workers) doesn't replicate across instances. Two containers reading the same DB would double-spawn the firmware-check scheduler, race audit-log retention, and try to re-bind `:8081`. The lock is the explicit door-closer for that misconfiguration.

---

### TOTP 2FA + Personal Access Tokens (Block 4c, v0.3.0)

Two new operator-facing auth surfaces, both built on the existing server-side session store (S5):

**TOTP 2FA (T1)** — operator enrolls a TOTP secret via the Settings UI; subsequent logins require a 6-digit code in addition to the password. RFC 6238 stdlib impl in [internal/services/totp/totp.go](../internal/services/totp/totp.go); 10 single-use backup codes issued at enrollment (sha256-hashed + secretbox-sealed in the DB row); wrong code bumps the same lockout counter as wrong-password. `/api/totp/disable` counts wrong codes on its own key `totp-disable:<user>@<ip>` (v1.4.0); before that it had no bound beyond the 300/min API limit. [internal/api/handler_totp.go](../internal/api/handler_totp.go) drives the `/api/totp/{status,enroll,verify-enroll,disable}` surface.

**Personal Access Tokens (T3)** — bearer-token credentials for headless callers (Home Assistant, cron, scripts) so `/api/*` mutations don't have to fake the cookie + CSRF dance. Token format `pat_<8hex id>_<64hex random>`. Scope catalog (`admin`, `devices:read/write`, `firmware:read/write`, `provision`, `settings:read/write`) gated per-route via `middleware.RequireScope`. Bearer-authed requests skip CSRF (the token IS the proof-of-intent). [internal/services/tokens/tokens.go](../internal/services/tokens/tokens.go) is the orchestration; [internal/middleware/auth.go](../internal/middleware/auth.go) extends RequireAuth to honor the `Authorization: Bearer pat_…` header. PAT-authed callers cannot mint, list, or revoke other PATs (privilege-escalation guard at the handler).

🩸 **A route's scope is not the effect's scope — three parallel paths had to be closed in v1.4.0.** `RequireScope` only sees the route-level string, so: `settings:write` could set `mcp_enabled`/`mcp_token` (all MCP device/firmware tools), `audit_webhook_url` (exfiltrate the admin-only audit log) and `audit_retention_days=1` (prune it); `devices:write` reached `firmware_update`, `ota_revert` and bulk `set_auto_update`. The handlers now check the effect: `adminOnlySettingsChanged` (`internal/api/handler_settings.go`) and `firmwareClassAction` (`internal/api/handler_devices.go`). A new setting that grants authority beyond its scope, or a new device/bulk action with firmware effect, must join those lists. `provision` remains a superset by design (template section `gen2_rpc` reaches any RPC).
