# Shelly device API notes

Device-side facts that the code depends on and that are not obvious from the Shelly docs.
Moved out of `CLAUDE.md` on 2026-12-18. Fleet measurements (OTA failures, scan misses, stale
rows) are in [FLEET-OPERATIONS.md](FLEET-OPERATIONS.md); "above"/"below" in a section here may
point into that file.

## Shelly Device Generations

Only Gen2+ devices are supported. Gen1 devices (HTTP REST / GET-based API) are not supported and will not be probed or provisioned.

| Gen   | Protocol                           | Endpoint |
| ----- | ---------------------------------- | -------- |
| Gen2+ | JSON-RPC 2.0 (POST with JSON body) | `/rpc`   |

Generation is detected via `GET /shelly` → `{"gen": N}`. Defaults to Gen2 if absent or zero.

---

## Shelly API Quirks

### Method-not-found error code

Shelly uses **non-standard JSON-RPC error code `404`** (not `-32601`) when a method is not supported on a specific device model. Example response:

```json
{ "error": { "code": 404, "message": "Not Found" } }
```

`isMethodNotFound()` in `provisioner.go` handles both `404` and `-32601` for safety.

### Firmware 2.0.0 auth — brute-force protection → `429`

Firmware **2.0.0** (2026-07-13) added device-side brute-force protection plus RFC-7616-compliant nonce management. Fleet operations (`bulk_action`, `refresh_all_devices`) run against a device with **wrong or stale credentials** can trip a per-device lockout, surfaced as HTTP `429 Too Many Requests`. No code fix is needed — `shellyclient` is already 2.0.0-shaped: RFC-7616 Digest with per-client nonce reuse + `nc` counter, a **stale-nonce retry** (re-parses the fresh challenge on a second 401, `client.go:316-358`), and `429` pass-through (`client.go:355`). Operational takeaway only: repeated wrong-credential attempts across the fleet will lock devices, so fix the credential before re-running a bulk job.

### Update availability is a version comparison, not a string compare

`firmware.IsNewer` (x/mod/semver, `internal/core/firmware/firmware.go`) decides
`Result.StableUpdate` / `BetaUpdate`. It must never go back to `!=`: a device on a beta sits
**ahead** of its model's stable channel, so string inequality advertises the older stable as
an available update. During the phased 2.0.0 rollout that mislabelled **36 of 44** fleet
devices (on `2.0.0-beta3`, offered stable `1.7.5` / `1.7.99-powerstripg4prod1` /
`1.8.99-plugmg3prod0`), and each triggered install was silently ignored by the device.

Shelly versions are semver-shaped, so prerelease < release gives `2.0.0-beta3 < 2.0.0`
correctly. Unparseable versions fall back to string inequality — an odd vendor string can
fail to suppress a downgrade, but can never *hide* a real update.

**The rollout is phased per device, not per model** — do not diagnose it as a device fault.
Two identical `S4PL-00416EU` strips, checked the same minute (2026-07-21): `shelly-strip4-01`
was offered stable `2.0.0`, `shelly-strip4-02` still stable `1.7.99-powerstripg4prod1`
(build `20250819`, the factory image). Same for their `alt` `PowerStripZB` entry. Ground
truth is the device's own `Shelly.CheckForUpdate` — the server answers per device id, so a
missing update on one unit says nothing about the model. Nothing to fix; wait for the bucket.

### The firmware index: `updates.shelly.cloud` — and why it can't shortcut a phased rollout

Contrary to the forum consensus that Gen2+ has no offline update path, there **is** a public index:

```
curl -k https://updates.shelly.cloud/update/<APP>     # APP = Shelly.GetDeviceInfo → "app", e.g. Mini1PMG3
→ {"stable":{"version","build_id","url"},"beta":{…},"alt":…,"time":…}
```

`-k` is required — `updates.` and `fwcdn.shelly.cloud` serve certificates from Allterco's internal CA, so
curl fails with a bare `https://` (exit 60, and a *silent* `000` if you don't check the status). The `url`
points at `https://fwcdn.shelly.cloud/gen2-ntest/<APP>/<sha256>` and serves the ZIP to a LAN host fine
(verified 2026-07-22: `200`, `Content-Type: application/zip`, 3,435,534 B for Mini1PMG3 beta3). That image
can be handed to a device via `Shelly.Update{"url": …}` — the one param ShellyAdmin does **not** send
(`TriggerUpdateOnClient` passes only `stage`).

**But the index does not carry the build the fleet is actually running.** Checked 2026-07-22 across all 12
fleet apps while 27 of 44 devices ran stable `2.0.0` (`20260710-101127/2.0.0-g87fbfa4`): **every** app
still advertised stable `1.7.5` (or the model's factory build) and beta `2.0.0-beta3`. 2.0.0 stable
appeared for **no app at all**. Device-identifying query params (`id`, `uid`, `mac`, `device_id`, `ver`)
do not change the answer. So a `url` install cannot pull a device forward; every reachable URL is either a
downgrade or the build it already runs. **Do not re-derive this.**

**RESOLVED 2026-09-05: it was a pause, and the fleet has converged.** The index snapshot the earlier
note asked for was taken 54 days later and answers it — every Gen3/Gen4 fleet app now serves stable
`2.0.0` (build `20260710-…`, i.e. the *same* build the manual OTA installed) plus beta **`2.0.1-beta1`**
(`20260819-…`; the beta slot moved on again to `2.0.1-beta2`, `20260910-125922`, checked 2026-09-11 — stable
unchanged at `2.0.0`). `2.0.0-beta3` is gone from the index entirely: the beta slot moved on. So the stable
channel did serve 1.7.5 on 2026-07-22 and serves 2.0.0 today — a withdrawal-then-resume of the phased
rollout, never announced either way. The census matches: **44 devices polled directly (`/shelly`, no auth
needed for `ver`) → 40× `2.0.0`, 4× `1.7.5` (the frozen Plus line), 0× `2.0.0-beta3`.** All 44 now carry
`fw_auto_update: stable` (two did on 2026-07-22), so the resumed stable channel carried them; no manual
install was needed and none is documented.

**The 2.0.1 betas need no code work here (checked 2026-09-11, beta2).** Both `2.0.1-beta1` and `-beta2` are
pure bugfix releases per Shelly's Gen2 changelog: no new RPC methods, no new `Shelly.GetStatus` /
`CheckForUpdate` / `Schedule` fields, no breaking changes — so nothing at the `sysAltVariants()` /
`firmware.*` seams moves. The one entry that looks like it touches us, *"Authentication: Echo digest
`algorithm` only when the challenge carried it"*, is device-side: `shellyclient` parses `algorithm` out of
the challenge and defaults to `MD5` when absent (`client.go:420`, `:441`), which stays RFC-7616-conform
either way. Re-read the changelog per release rather than assuming this holds — 2.0.0 itself added
`sys.alt` and `sys.provisioning`.

**2.0.1 went stable on 2026-09-23 and holds the same verdict.** The final changelog carries only *Fixed*
and *Local web → Fixed* — no Added / Changed / Breaking section, no new RPC method or config/status field.
The auth entry above shipped as-is, plus a device-side nonce-table slot leak on TTL expiry; the rest is
HTTP hardening (chunked-encoding overflow, use-after-free under flood), ADE7953 / Pro3EM / ProEM metering,
BLE/Matter and per-model fixes. Index the same day: `Mini1PMG3` and `PlugSG3` serve stable `2.0.1`
(`20260923-…/2.0.1-ge1a198b`), `Plus1` stays at `1.7.5`. The operator triggered the fleet update the same
day; the version census, not the click, is what says it landed.

🩸 **Uptime stopped being able to date the install, and that is the transferable part.** The 2026-07-22
reasoning leaned on "a firmware change reboots, so uptime dates the install" — sound only while reboots
are otherwise rare. Since then a documented reboot campaign (2026-09-03, eight devices rebooted to unstick
them from the wrong AP) overwrote exactly the clocks that carried the evidence: 24 of 44 devices now show
an uptime younger than 2026-07-22, far more than the 13 that were on beta3, and nothing distinguishes an
update-reboot from a maintenance-reboot. **A monotonic clock that any unrelated action resets is a dating
method with a shelf life** — read it early or not at all. The version census needs no dating and settled it.

🩸 **Positive control is mandatory on this endpoint** (same lesson as 2026-09-04): a freely invented app
name answers `HTTP 404 (Unknown firmware application)` — byte-identical to a real app with a missing
variant. Query a known-good app in the same run, or a dead endpoint reads as a finding.

Where the index *is* worth using: it's the missing piece for the `premature end of data` failures above —
fetch the ZIP once to a LAN host, serve it (`python3 -m http.server`), point `Shelly.Update{url}` at plain
`http://`, and the device never touches `fwcdn.shelly.cloud`. That sidesteps the whole untested TLS-
interception lead. Not yet tried against a real failure — there has been nothing to install since.
It would **not** have helped with the 2026-09-23 mesh-AP failures (see that section above), because
that bottleneck was on the LAN side of the path.

Second, unrelated use: **the index dates EOL hardware without trusting a vendor blog post.** `Plus1` and
`Plus2PM` are the only fleet apps with **no `beta` key at all**, while every Gen3/Gen4 app carries
`2.0.0-beta3` — independent confirmation that the Gen2 Plus line is frozen at 1.7.5.

🩸 **That signal has a shelf life too: a missing `beta` key is not a frozen line.** On 2026-09-23, right
after 2.0.1 went stable, `Mini1PMG3` and `PlugSG3` answered with **no `beta` key either** — the beta slot is
simply empty between cycles. Read on that day, the check above would have declared current Gen3 hardware
EOL. `firmware.IsFeatureFrozen` is a static SKU allowlist and never depended on it; keep it that way, and
treat an absent beta only as corroboration taken while the Gen3/Gen4 apps *do* carry one.

### OTA configuration on Gen2+ — implemented via `Schedule.*`, not `OTA.SetConfig`

The Shelly Gen2 API has **no `OTA.SetConfig` / `Sys.SetAutoUpdate` / dedicated OTA-config method**. The `OTA.*` methods that DO exist (`OTA.Start/Write/Data/Abort/Commit/Revert`) are byte-level chunked-upload plumbing, not configuration. Direct firmware update lives at:

- `Shelly.Update` — one-shot firmware update (requires `stage` param: `"stable"` or `"beta"`)
- `Shelly.CheckForUpdate` — check for available updates (returns BOTH `stable` and `beta` in one response)

**Auto-update is implemented as a Schedule entry.** The device's local web UI ("Enable auto update firmware", added in firmware 1.2.0) does NOT call a dedicated method. Instead it creates a `Schedule.*` job that calls `Shelly.Update` on a recurring timer with `origin: "shelly_service"` as the marker. ShellyAdmin reads/writes auto-update state through this same mechanism (see `internal/core/firmware/autoupdate.go`):

- **Read**: `Schedule.List` → filter for `calls[].origin == "shelly_service"` AND `calls[].method == "Shelly.Update"`. The `params.stage` field tells you `stable` or `beta`. Absent or disabled → `off`.
- **Set stable/beta**: `Schedule.Create` with `enable: true`, `timespec: "0 0 0 * * 0,1,2,3,4,5,6"` (cron-style; daily at midnight), `calls: [{method: "Shelly.Update", params: {stage: <stable|beta>}, origin: "shelly_service"}]`.
- **Disable**: `Schedule.Delete` for the matching job id.

**`stage` is a slot, not a floor.** `stage: "beta"` installs whatever the server lists under
`beta` — it does **not** mean "beta or anything newer". A device parked on `2.0.0-beta3` with
`stage: "beta"` is a permanent no-op (its beta slot already matches) and will *not* pick up
`2.0.0` when that lands, because the final release ships in the **stable** slot. For a device
sitting ahead of its own stable channel during a phased rollout, `stage: "stable"` is the
correct setting: it no-ops while the offered stable is older (the device ignores the install,
see the rollout note above) and installs the new build the moment the rollout reaches it.

Persisted on the Device row as `fw_auto_update` with values `""` (never read) | `off` | `stable` | `beta`. Read during every firmware check job. Bulk-settable via the Firmware page's "Auto → Off / Stable / Beta" buttons (action `set_auto_update`). Surfaced in compliance via the `auto_update_stage` rule.

### Device backups (firmware 2.2.0+): an unencrypted backup leaks the fleet's secrets (2026-11-16)

Firmware 2.2.0 added `Sys.CreateBackup` / `DownloadBackup` / `UploadBackup` / `RestoreBackup`,
`GET /backup.zip`, and a custom default config (`Sys.CreateDefaultConfig` / `Upload…` / `Apply…` /
`ClearDefaultConfig`). ShellyAdmin v1.3.0 only **shows** the state (`config_backup`, derived from
`sys.backup` / `sys.default_config`); nothing creates or restores. Keep it that way until the points
below are designed in.

🩸 **An unencrypted backup is the fleet's credentials in plain text, served without auth.** Measured
on `shelly-terasse-licht` (`.87`, Mini1PMG3, 2.2.1, `auth_en: false`): `backup.zip` is a 4 KB zip of
nine files; `conf9.json` holds the non-default config **including both Wi-Fi PSKs, the MQTT user and
password and the Shelly Cloud token in clear**, and the device serves it to anyone on the IoT VLAN with
a bare `curl`. `Shelly.GetConfig` never returns those values — the backup opens a read path that did
not exist before. Per the Shelly docs `/backup.zip` needs digest auth only when `http.auth_domain` /
`rpc.auth_domain` is set, which is not the case on this fleet.

🩸 **There is no delete.** `Shelly.ListMethods` on 2.2.1 lists Create/Download/Upload/Restore and the
four default-config methods, nothing that removes a backup. The only ways out are a factory reset or
overwriting: `Sys.CreateBackup {"encrypt": true}` → `Shelly.Reboot` (the old backup stays downloadable
until the reboot; `sys.backup.created` changes afterwards). Verified on `.87`: after that,
`manifest.json` is still clear (`"encrypt": true`, model, fw, device name), every other entry is an
encrypted zip member. With `encrypt: true` the **device generates** the password (AES-128, returned once
as `key`, not stored on the device) — there is no caller-supplied password, so a discarded `key` makes
the backup unrestorable. That was intended on `.87`.

**What this means for any future backup feature:**
- Always `encrypt: true`; store the returned `key` sealed with `secretbox` and add the column to
  `RotateSealedColumns`. Treat the downloaded zip the same way — it is plaintext once decrypted.
- Creation needs a reboot to take effect (`restart_required`), and `RestoreBackup` reboots immediately;
  both are confirm-gated actions, not background jobs.
- **A backup is not a provisioning template.** It is bound to the model (`manifest.model`) and carries
  the device's identity — name, MQTT `client_id` and topics, location, the Cloud token. Restored onto
  another unit it would clone that identity. Templates stay the fleet-wide mechanism; a backup is at
  most a per-device rollback point before provisioning, and the custom default config a reset-survival
  baseline after it. Whether the default config leaks the same way is **unmeasured**.
- `config_backup` cannot tell "firmware without `sys.backup`" from "no backup created": 2.2.x reports
  `sys.backup: {}` when empty, so every 2.2.x device carries `{"default_config": false}`. Harmless while
  the whole fleet is on 2.2.x.

🩸 **A "read-only" check created the leak.** The backup on `.87` was made by a verification session
whose brief said read-only, to get a positive test case. On this API "create a test backup" is not a
harmless probe — it writes credentials to an unauthenticated endpoint. Probe with what exists, or ask.

### Alternative firmware variants — `sys.alt` (firmware 2.0.0+), read-only

Firmware 2.0.0-beta3 added an `alt` object: alternative firmware **variants** for the same hardware — a Zigbee or Matter build, or an add-on profile (e.g. Power Strip Gen4 → `PowerStripZB` "with Zigbee", Mini 1PM Gen4 → `Mini1PMG4ZB`, Pro 3EM → `Pro3EMProAddon`). It is a **map** keyed by variant id → `{name, desc, stable?{version,build_id}, beta?{version,build_id}}`, NOT a scalar third channel.

**Source is `Shelly.GetStatus` → `sys.alt`**, not `Shelly.CheckForUpdate` — a deliberate choice, not the only option: as of firmware **2.0.0 stable** (2026-07-13) the `alt` object *is* also carried in `Shelly.CheckForUpdate` (during the betas it lived only in sys status, so the earlier note that "CheckForUpdate stayed stable+beta only" is now outdated). We keep reading `sys.alt` because it's free — the scanner already fetches `Shelly.GetStatus` into `Device.RawStatus`, so **no extra RPC and no new DB column** — `sysAltVariants()` in `internal/services/actions.go` derives `Device.FWAlt []models.AltFirmwareVariant` from the cached RawStatus at `GetDevices()` time, exactly like `SwitchCount`. Surfaced in `/api/devices` (DeviceListView) + MCP `get_device`/`list_devices`, and as an `alt: <id>` badge in the Model cell of the Firmware page.

**Read-only, by design.** `Shelly.Update` accepts only `stage` (stable|beta) or `url` — there is **no `stage:"alt"`** and the alt object carries **no `url`**. **Update 2026-11-29:** `Shelly.ListMethods` on fw 2.2.x lists an undocumented `Shelly.InstallAlt` on exactly the five fleet models that report `sys.alt` (Mini1PMG4, PowerStrip, PresenceG4, Pro3EM, S2PMG4). Not in the API docs, so not wired — but "can't be" is no longer true. So a variant/protocol switch (e.g. flashing a plug to Zigbee firmware) is NOT wired and can't be, with the currently documented API. ShellyAdmin only *shows* which devices could switch (useful for the ZHA fleet); the actual switch is done via the device's own web UI. If Shelly later documents an install path, wiring lives at the `TriggerUpdate*` seam in `internal/core/firmware/firmware.go`.

`sys.provisioning` (secure-provisioning state, same firmware) rides the same RawStatus read: `sysProvisioning()` → `Device.Provisioning map[string]any`, surfaced in `get_device`. Absent fleet-wide until a device is enrolled in secure provisioning.

### Feature-frozen firmware lines — static allowlist by model SKU

Some Gen2 "Plus" device lines are feature-frozen per Shelly's [Firmware Update Policy](https://shelly-api-docs.shelly.cloud/gen2/General/FirmwareUpdatePolicy/) — they keep working and get critical bug fixes, but will **never** receive 2.0.0+ (no end date given anywhere Shelly publishes). `firmware.IsFeatureFrozen(model)` (`internal/core/firmware/firmware.go`) answers this from a static `map[string]struct{}` keyed by **model SKU**, not the `app` string — Shelly's own docs list the frozen lines only by marketing name, no SKU or `app`-identifier table, so the SKUs were sourced from [aioshelly](https://github.com/home-assistant-libs/aioshelly) (`internal/const.py`, checked 2026-07-22), Home Assistant's actively-maintained Shelly library, cross-checked against the policy page's device names. The `Plus1`/`Plus2PM` entries are additionally confirmed against this fleet's own devices (`fw_available_beta == ""` on both).

Two policy-listed lines are deliberately **not** in the allowlist:
- **Plus i4's DC variant** (`SNSN-0D24X`) — the policy only names "Plus i4", not the DC variant separately; freezing it too is a plausible but unconfirmed inference.
- **BLU Gateway Gen3** (`S3GW-1DBT001`) — a different generation from the Gen2 "BLU Gateway" the policy means.

Extend the list only after confirming a new SKU (via a real device's `Shelly.GetDeviceInfo`, or a corroborated third-party source) — never by guessing; a wrong entry either silently mislabels a still-supported device or misses a genuinely frozen one.

`Device.FWFrozen` mirrors this at `GetDevices()` time (`fwFrozen()` in `internal/services/actions.go`, same derived/no-migration pattern as `FWAlt`/`Provisioning` — must run **before** `compliance.Evaluate` in `app.go`, since the opt-in `flag_frozen_firmware` compliance rule reads it). Surfaced as a `frozen` badge next to the `alt:` badge on the Firmware page, and via `get_device`/`list_devices`/`compliance_summary` with zero extra MCP code. Purely informational per ADR-0002 — never gates the install button, and the compliance rule defaults off.

Historical context: the `ota` provisioner section and an `ota_auto_update` compliance field that called `OTA.SetConfig` were **fully removed in v0.0.16** (the v0.0.14 removal was partial). If an `ota` block still appears in a user-supplied JSON template, it falls through to the catch-all handler (calls `Ota.SetConfig` → 404 → gracefully skipped).

### Model SKU → marketing name lookup (frontend-only)

The Model column on the Firmware and Devices pages only ever had the raw SKU (e.g. `SNSW-001X16EU`) or Shelly's own `app` code (e.g. `Plus1PM`) to show — neither is the human name a user recognizes. `modelName(sku)` in `web/src/lib/shellyModels.ts` resolves a SKU to its marketing name (e.g. `"Shelly Plus 1"`) from the same [aioshelly](https://github.com/home-assistant-libs/aioshelly) `const.py` `MODEL_NAMES` table used for the feature-frozen allowlist above (157 entries, checked 2026-07-22, extended 2026-11-29 with 13 Gen2+ SKUs aioshelly had added). One aioshelly SKU constant (`MODEL_WALL_DISPLAY_X2I`) ships with a leading-space typo in the upstream source — stripped when building the table here.

Deliberately **frontend-only**: this is pure display formatting, not business logic, so there's no Go lookup, no `Device` field, no migration — `modelName()` is called directly in `Firmware.svelte`, `devices/DeviceTable.svelte`, and `DeviceDetail.svelte` at render time (tooltip text + the model-column fallback display when `app` is empty). Contrast with `IsFeatureFrozen` above, which had to live server-side because it feeds a compliance rule.

### 🩸 Code written from beta release notes was never checked against `Shelly.ListMethods` (2026-11-29)

Several "FW 2.0.0-beta1" additions called RPCs or read paths that no firmware has: `BLE.Pair` (real:
`BLE.StartPairing`), `Cover.GoToTilt` (real: `Cover.GoToPosition{slat_pos}`), `sys.enhanced_security`
(real: `sys.device.enhanced_security`), `wifi.sta.hostname`, `ble.observer` (obsoleted in 1.5.0). The
action gate hid the missing methods silently, and the compliance rules either never fired or flagged
every device. Also found the same day: `Cover.SetConfig` / `LNM.SetConfig` need `id` **beside**
`config` (the device answers `-103 Missing required argument 'id'`), which broke the `cover` template
section on every cover device.

**Check a new RPC or field against a real device before shipping it**, and when nobody owns that
model, against the component page of the API docs — never from a changelog line. The cheap fleet-wide
check: one `Shelly.ListMethods` + `Shelly.GetConfig` + `Shelly.GetStatus` per model (unauthenticated on
this fleet), then diff against every `"X.Y"` method literal and config path in `internal/`. Read-only
probes such as `<Comp>.GetConfig` without `id` answer the argument-shape question without writing.

Battery devices (Plus H&T, Plus Smoke, H&T Gen3, Flood/Flood S Gen4) still have **no** handling at
all — no sleep state, so they would read as offline. That needs a design decision, not a patch.

### mqtt.ssl_ca valid values

The `mqtt.ssl_ca` field only accepts exactly four values:

- `""` / omitted — no TLS
- `"*"` — TLS, disable certificate validation
- `"ca.pem"` — TLS with built-in CA bundle
- `"user_ca.pem"` — TLS with user-uploaded CA certificate

### WS SSL CA

Same four-value pattern as MQTT: `""`, `"*"`, `"ca.pem"`, `"user_ca.pem"`.

---

