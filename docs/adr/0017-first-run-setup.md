# ADR-0017: First-Run Setup (operator login in the database)

- Status: `Accepted`
- Date: 2026-05-20
- Related: ADR-0013 (Encryption Key Externalization), ADR-0015 (Single-Instance Constraint)

## Context

Through v0.3.x the operator login came exclusively from environment
variables: `SHELLYADMIN_USER` (default `admin`) and
`SHELLYADMIN_PASS_HASH` (an argon2id PHC string from
`shellyctl hash-password`). A missing hash **panicked at startup**.
Both values were frozen into `api.Config` (`User`/`PassHash`) and
compared directly in the login handler.

This forced every operator to run `shellyctl hash-password` and hand-edit
an `.env` before the UI would even start — a poor first-run experience for
a homelab tool. We want a fresh instance to boot, present a setup screen,
and let the operator create the admin account from the browser.

## Decision

The operator login moves into the database as the single source of truth.

- **Storage**: a dedicated single-row table `admin_credentials`
  (migration 031), holding `username` + `pass_hash` (argon2id PHC) +
  `updated_at`. Deliberately NOT part of `AppSettings`, which round-trips
  to the SPA via `GET /api/settings` — a password hash must never reach
  that surface. The hash is one-way, so it is stored verbatim (not
  secretbox-sealed) and shares the `shellyctl.db` backup/rollback
  boundary like every other row.
- **Resolution**: the login handler resolves the credential at request
  time via `AppService.AdminCredential()` (DB-backed). A `cfg`-based
  fallback remains for handler tests that seed `Config` rather than the DB.
- **Boot**: the startup panic is gone. If no credential is configured the
  server boots into **setup mode** — it serves only the setup screen and
  the public status probe; every authenticated route is naturally
  unreachable because no login can succeed.
- **Env migration**: `ImportEnvCredentialOnce` imports a still-present
  `SHELLYADMIN_PASS_HASH` into the DB exactly once (only when no DB
  credential exists). Existing deployments upgrade seamlessly; afterward
  the env var is irrelevant.
- **Endpoints**:
  - `GET /api/setup/status` — public, returns `{configured: bool}` only.
  - `POST /api/setup` — public, rate-limited, one-shot (409 once
    configured). The single unauthenticated mutation in the app.
  - `POST /api/account/credentials` — authenticated + **cookie-only**
    (a PAT must not be able to rotate the login that gates it, same
    privilege-escalation guard as token management). Verifies the current
    password, then updates and revokes all sessions.
- **Recovery**: `shellyctl reset-auth --force` clears the row, returning
  the server to setup mode on the next boot. This is the supported
  forgotten-password path now that the env hash is no longer authoritative
  — mirrors `shellyctl unlock --force`.
  - **Addendum (2026-11-29):** clearing the row alone left every pre-reset
    session and PAT authorized, even in setup mode, and a re-setup under the
    same username still demanded the old TOTP factor. `reset-auth` now uses
    `db.ResetAuth`, which also deletes sessions, personal access tokens,
    `totp_state` and `login_state` in one transaction.

### Setup-endpoint race safety

`POST /api/setup` is the only unauthenticated write, so it must not be
exploitable into overwriting an account. Two layers guard it: the handler
rejects when `adminCredential()` already reports configured, and
`SetupAdminCredential` re-checks under a process-local mutex before
writing (check-then-insert). Cross-process races are already excluded by
the single-instance runtime lock (ADR-0015).

**Addendum (2026-11-29): cross-site claims.** The race guards do not stop
the *first* claim, and that claim could come from another website: the
endpoint has no CSRF token and accepted any `Content-Type`, so a `text/plain`
fetch or a form post (no CORS preflight) from a page opened by someone on the
LAN would create the login. The handler now requires
`Content-Type: application/json`, rejects `Sec-Fetch-Site` other than
`same-origin`/`none`, and rejects an `Origin` whose host differs from the
request `Host`. DNS rebinding is not covered (the page is same-origin then);
a `Host` allowlist would be the next layer.

## Consequences

- The encryption key requirement (ADR-0013) is unchanged and still
  enforced at boot — sessions and TOTP secrets are sealed with it, so
  setup mode still requires `SHELLYADMIN_ENCRYPTION_KEY`.
- `SHELLYADMIN_PASS_HASH` / `SHELLYADMIN_USER` are demoted from
  "required credential" to "optional one-time import seed". Documentation
  and deploy artifacts should stop presenting the hash as mandatory.
- Operators can change their username/password from Settings without a
  redeploy; the change revokes existing sessions and forces re-login.
