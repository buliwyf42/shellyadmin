#!/usr/bin/env node
// Bundle-size budget check. Runs after `vite build` and fails CI if the
// generated assets exceed the defined thresholds. Keeps both raw and gzipped
// budgets so regressions on either axis trip the gate.
//
// Budgets are set with ~25% headroom over the current build; tighten as the
// project matures. Update intentionally, not incidentally.
import { promises as fs } from 'node:fs';
import { gzipSync } from 'node:zlib';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

// Use fileURLToPath — `.pathname` on a URL leaves spaces/`+` percent-encoded,
// which breaks on paths like "Codex + Code Projects/".
const HERE = path.dirname(fileURLToPath(import.meta.url));
const DIST = path.resolve(HERE, '..', 'dist', 'assets');

// Budgets in bytes. Bumped at v0.1.6 to absorb the firmware-page rewrite
// (dual-channel cache, sortable table, install job modal), the auto-update
// surfaces (Firmware bulk buttons, Devices column, Provision form, Compliance
// rule), and the configurable gen-badge settings. Pre-v0.1.6 baseline was
// 260 kB raw / 75 kB gzip; v0.1.6 measured 263.06 kB raw / 72.62 kB gzip.
// v0.2.0 prep: vite 6 (rollup) → vite 8 (rolldown) added ~15 KB raw / 5 KB
// gzip from a different bundler with different code-splitting heuristics
// and runtime helpers. Measured 292.34 kB raw / 81.86 kB gzip after the jump.
// v0.2.4: WebhooksForm provisioner section added ~6 KB raw / 2 KB gzip.
// Measured 303.56 kB raw / 85.16 kB gzip after the form landed.
// v0.2.5: CoverForm provisioner section added ~11 KB raw / 3 KB gzip
// (more fields than Webhooks: id + name + 2 maxtimes + swap + power_limit
// + 6 slat sub-fields). Measured 314.29 kB raw / 88.32 kB gzip.
// v0.2.6: ZigbeeOpsForm added ~8 KB raw / 1 KB gzip (3 op cards with
// many fields). Measured 321.95 kB raw / 89.76 kB gzip.
// v0.2.7: minify swapped esbuild → oxc (vite 8 native; dropped the
// esbuild devDep added in v0.2.0). Bundle SHRANK ~13 KB raw / ~9 KB
// gzip — oxc squeezes more out than esbuild on this codebase. New
// baseline 309.18 kB raw / 81.10 kB gzip; tightened budgets to leave
// ~5% headroom rather than carrying the v0.2.6 ceiling.
// v0.3.0 T1: TOTPCard.svelte (3-state enroll flow + clipboard + backup
// codes download) added ~12 KB raw / ~3 KB gzip. Login.svelte's two-
// step prompt added negligible. Measured 320.87 kB raw / 84.21 kB
// gzip — bumped js raw budget +5 KB to leave headroom for the upcoming
// T3 PAT card.
// v0.3.0 T3: TokensCard.svelte (PAT mint/list/revoke + scope checkbox
// matrix) added ~15 KB raw / ~5 KB gzip. Measured 335.54 kB raw /
// 88.91 kB gzip — bumped both axes to leave ~3% headroom for the
// remaining v0.3.0 work (Settings page split, audit-webhook UI).
// Post-v0.3.1 polish: `qrcode` library (~24 KB raw / ~11 KB gzip)
// bundled for TOTP enrollment QR-code rendering — operators can now
// scan with a phone instead of typing the secret. Measured 351.72 kB
// raw / 95.24 kB gzip. Bumped budget to leave ~3% headroom; if a
// future minifier swap shrinks this back down, tighten the floor.
// v1.5.3 + svelte 5.57.3 → 5.59.2 (PR #200): the Svelte runtime alone
// added ~11.8 KB raw / ~4.2 KB gzip — web/src unchanged between the two
// builds (359.17 → 370.94 kB raw, 98.35 → 102.58 kB gzip). vite 8.4.0
// on top measured the same. Bumped to ~3% headroom again.
const BUDGETS = {
  js: { raw: 382 * 1024, gzip: 106 * 1024 },
  css: { raw: 30 * 1024, gzip: 8 * 1024 },
};

function fmt(bytes) {
  return `${(bytes / 1024).toFixed(2)} kB`;
}

async function collect() {
  const entries = await fs.readdir(DIST);
  const buckets = { js: [], css: [] };
  for (const name of entries) {
    const ext = path.extname(name).toLowerCase();
    if (ext === '.js') buckets.js.push(name);
    else if (ext === '.css') buckets.css.push(name);
  }
  return buckets;
}

async function measure(files) {
  let raw = 0;
  let gzip = 0;
  for (const name of files) {
    const buf = await fs.readFile(path.join(DIST, name));
    raw += buf.length;
    gzip += gzipSync(buf).length;
  }
  return { raw, gzip };
}

async function main() {
  let files;
  try {
    files = await collect();
  } catch (err) {
    console.error(`[bundle-size] could not read ${DIST}: ${err.message}`);
    console.error('[bundle-size] did you run `vite build` first?');
    process.exit(2);
  }

  const failures = [];
  for (const kind of ['js', 'css']) {
    if (files[kind].length === 0) {
      console.warn(`[bundle-size] no ${kind} assets found — skipping ${kind} budget`);
      continue;
    }
    const sizes = await measure(files[kind]);
    const budget = BUDGETS[kind];
    const rawOK = sizes.raw <= budget.raw;
    const gzipOK = sizes.gzip <= budget.gzip;
    const icon = rawOK && gzipOK ? 'OK ' : 'FAIL';
    console.log(
      `[bundle-size] ${icon} ${kind}: ${fmt(sizes.raw)} raw (budget ${fmt(budget.raw)}), ${fmt(sizes.gzip)} gzip (budget ${fmt(budget.gzip)})`,
    );
    if (!rawOK) failures.push(`${kind} raw ${fmt(sizes.raw)} > budget ${fmt(budget.raw)}`);
    if (!gzipOK) failures.push(`${kind} gzip ${fmt(sizes.gzip)} > budget ${fmt(budget.gzip)}`);
  }

  if (failures.length > 0) {
    console.error('[bundle-size] BUDGET EXCEEDED:');
    for (const msg of failures) console.error(`  - ${msg}`);
    console.error(
      '[bundle-size] If the growth is intentional, raise the budget in scripts/check-bundle-size.mjs.',
    );
    process.exit(1);
  }
}

main().catch((err) => {
  console.error(`[bundle-size] unexpected error: ${err.stack || err.message}`);
  process.exit(2);
});
