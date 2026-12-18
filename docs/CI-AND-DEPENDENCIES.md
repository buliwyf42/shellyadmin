# CI, dependencies and release lessons

Measured lessons from Dependabot PRs, CI runs and release cuts. Moved out of `CLAUDE.md` on
2026-12-18 to keep that file short; `CLAUDE.md` keeps a one-line pointer per trap. The release
procedure itself is in [DEVELOPMENT.md](DEVELOPMENT.md).

## Toolchain and the Go floor

Go 1.25 (single binary, `cmd/shellyctl/main.go`). The Go floor moved from 1.24 → 1.25 in v0.1.16 — gin v1.12.0 pulls `quic-go/quic-go` for HTTP/3, which requires Go 1.25.0 in its `go.mod`. CI's `setup-go` / `setup-node` and the `docker/Dockerfile` base-image tags are held in lockstep by the required **`Toolchain sync`** job in `.github/workflows/test.yml` — read the current toolchain numbers there rather than from prose, which has gone stale twice. Dependabot bumps the image but never the workflow, so before that job existed the two drifted silently (five days in 2026-08/09, PRs #105 → #110). The `go.mod` directive is the floor (it read `go 1.25.0` when this was written; **outdated** — a dependency group bump, PR #115, raised it to `go 1.26.x`, so read it from `go.mod`) — and the newer toolchain builds it backward-compatibly; the same job fails if a dep bump ever raises that directive past the toolchain CI runs, which is the v0.1.14 breakage above. **The binary links quic-go but does NOT open any UDP/QUIC listener** — the HTTP server in main.go is plain `net/http` over TCP. Phase 2 (v0.2.11) verified this; the QUIC code paths in the binary are dead weight at runtime, not an attack surface.

Docker image: Multi-stage Docker image — Node builds the frontend, Go builds the backend, Alpine is the runtime. The pinned tags and digests live in `docker/Dockerfile`; the `golang:`/`node:` ones are held to CI by the `Toolchain sync` check, `alpine:` has no CI counterpart and is only ever set there.

## Dependency-bump trap (lesson from v0.1.14 / v0.1.15)

A bump of gin or any `golang.org/x/{net,text,sync}` to its latest version can silently raise the `go` directive in `go.mod` past whatever CI is running. v0.1.14 hit this: dep bumps pushed `go.mod` to `1.25.0` while CI was still on Go 1.24, breaking the Test + Publish-Image workflows. Two-line check before any dep bump:

```bash
go list -m -f "{{if .GoVersion}}{{.GoVersion}} {{.Path}}@{{.Version}}{{end}}" all 2>/dev/null | sort -V -r | head -10
grep -E "^go " go.mod
```

If anything in the top of that list outranks `go.mod`'s directive, either bump CI/Dockerfile/go.mod together (the v0.1.16 path) or pick an older version of the offending dep.

## Dependabot groups are all-or-nothing (2026-08-01)

`typescript` is excluded from the `npm-dev-dependencies` group in `.github/dependabot.yml`. Reason: a grouped PR merges as one unit, so a single incompatible member blocks every healthy update beside it. PR #89 bumped `typescript` to `^7.0.2` while `@typescript-eslint/eslint-plugin@8.65.0` still peer-requires `typescript >=4.8.4 <6.1.0` → `npm ERESOLVE`, and it took 10 unrelated dev bumps down with it. Because Dependabot rebuilds the group PR weekly, that was not a one-off but a recurring red PR.

Only the bare `typescript` name is excluded (no wildcard), so `typescript-eslint` and `@typescript-eslint/*` stay in the group — they are not the problem, they are the constraint. `web/package.json` sits on `typescript: ^6.0.3`, and 6.0.3 is the last 6.x release, so the caret can never drift past the peer bound on its own.

Re-add `typescript` to the group once a `typescript-eslint` release accepts TS 7 (check with `npm view @typescript-eslint/eslint-plugin@latest peerDependencies` — 8.68.0 still peers `typescript >=4.8.4 <6.1.0`).

**Resolved 2026-08-28:** `exclude-patterns` does split the dependency out — the 2026-08-03 run opened PR #95 (`typescript 6.0.3 → 7.0.2`) on its own, exactly as Dependabot documents. The 2026-08-02 "unverified" note is settled; TypeScript does not need bumping by hand. But that solo PR is unmergeable *and* rebuilt weekly, so it was the only recurring red run on `main`. An `ignore` rule (`typescript` `>=7`) in `.github/dependabot.yml` now stops it from coming back. Drop the ignore rule together with the group exclusion when TS 7 becomes installable.

## Docker digest bumps look like major bumps (2026-09-02)

`dependabot/fetch-metadata` has no version to compare on a digest-only bump — the tag is unchanged, only the `@sha256` pin moves — so it reports `update-type: version-update:semver-major` with `previous-version` = `` `<sha>` `` and `new-version` = the tag. The patch+minor gate in `.github/workflows/dependabot-auto-merge.yml` skipped those, and they sat green-but-open (PR #107 for a day). The gate now also accepts `package-ecosystem == 'docker' && contains(previous-version, '`')` — the backtick is fetch-metadata's own formatting for a digest, and a real major image bump (`26-alpine` → `27-alpine`) carries a plain version in both fields, so it still goes to manual review. If that formatting ever changes, digest bumps stop auto-merging (fails safe); the fallback is diffing the Dockerfile, which costs a checkout of the untrusted PR ref with a write token.

## `startup_failure` on auto-merge = GitHub's `pull_request_target` block (2026-11-16)

GitHub blocks `pull_request_target` by default in public repos: brownout windows on 2026-11-09 and
2026-11-16 (both ending 18:00 UTC, both swallowing the Monday 17:45 UTC Dependabot run), enforced
from 2026-12-02. Symptom: `Dependabot auto-merge` ends in `startup_failure` with zero jobs while the
workflow file is unchanged, and green minor/patch PRs stay open. **The reason is only on the run's
web page (Annotations), not in `gh run view` or the API.** The workflow now triggers on
`pull_request`; missed runs are not replayed — `@dependabot rebase` re-triggers them.

## A grouped PR inherits the HIGHEST update-type — one major blocks the whole group (2026-09-11)

Same gate, third way it misleads. `fetch-metadata` reports **one** `update-type` for a grouped PR, the
highest among its members, so a single major member makes the entire group read
`version-update:semver-major` and the patch+minor gate skips it. PR #117 bundled six dev deps of which
only `vitest`/`@vitest/coverage-v8` went 4.1.11 → 5.0.0; it sat green-but-open for four days.

🩸 **The `previous-version` / `new-version` pair does not belong to the member that set the update-type.**
#117's auto-merge run printed `update-type: version-update:semver-major` next to `previous-version: 8.68.0`
/ `new-version: 8.69.0` — that is `@typescript-eslint/*`, a *minor*. Reading those two lines together says
"the gate is broken"; it is not. Only the PR body's table names the actual major. Check the table, not the
outputs, before touching the gate.

This is working as intended — a major dev-dep bump *should* get eyes — so the fix is operational, not a
code change: a green Dependabot PR that stays open is the gate, not a CI failure. Verify before merging by
running the frontend gates on the PR branch (`npm ci && npm run lint && npm run test:coverage && npm run build`
in a throwaway worktree); for #117 that was 88 tests green and coverage 36.38 % statements, unchanged from
the 4.x baseline, so vitest 5's documented breaking changes (Node ≥ 22 / Vite ≥ 6.4 floors, `sequential`
removed, mocks cleared per default, coverage glob matching, reporters moved to `.vitest/`) touched nothing
here. Note the `Frontend build` job already runs `npm run test:coverage`, so a green check on such a PR is
real evidence — the gate blocked on the *label*, never on an untested change.

## `continue-on-error` steps report `conclusion: success` — the API cannot tell you they fired (2026-09-11)

`.github/workflows/test.yml` has two informational steps (`govulncheck`, the all-deps `npm audit`). For
both, `gh api repos/<o>/<r>/actions/jobs/<id> --jq '.steps[]'` shows `success` **even when the step exited
non-zero** — GitHub rewrites the conclusion, so step conclusions are worthless for checking whether an
informational step found anything. Ground truth is the job log (`##[error]Process completed with exit
code 1` plus the tool's own output), and `gh run view --log` refuses while any job in the run is still
in progress. Verified on PR #120: API said `success`, log showed the audit reporting GHSA-rgw5-rvv9-x895
and exiting 1 while the job stayed green — which is the intended behaviour, but is only visible in the log.

## A runtime-dep bump alone can trip the bundle budget — measure before raising it (2026-12-02)

PR #200 (`svelte` 5.57.3 → 5.59.2, two minors of patch fixes, nothing in the release notes about size)
went red on `check:bundle-size`, not on a test: JS 370.94 kB raw / 102.58 kB gzip against the 365 / 100 kB
budget. The step names the axis but not the cause, and a budget miss on a pure dependency PR reads like
"someone added code". Nobody had: `git diff --stat <pr-base> origin/main -- web/src web/package.json` was
empty, and building both in throwaway worktrees (`npm ci && npm run build && npm run check:bundle-size`)
gave 359.17 → 370.94 kB raw, 98.35 → 102.58 kB gzip — **+11.8 kB raw / +4.2 kB gzip from the Svelte
runtime alone**. The fix was the documented one (`docs/DEVELOPMENT.md` §Bundle-size budget): raise
`BUDGETS.js` to 382 / 106 kB, ~3 % headroom like the earlier bumps, and say why in the comment block of
`web/scripts/check-bundle-size.mjs`.

Three things that were not obvious:
- **Attribute before you raise.** Same `web/src`, different lockfile is the only comparison that pins the
  growth on the dependency. Without it a budget bump can silently absorb a real regression from our code.
- **Check the sibling PRs that land next to it.** #232 (vite 8.3.8 → 8.4.0, same week) was measured on top
  of #200 with `npm install --no-save vite@8.4.0 …`, then `npm ci` to restore: 370.90 kB, no change. A
  budget set on one PR alone can be eaten by the next one.
- **Pushing a fix onto a Dependabot branch ends Dependabot's rebases of it** — the PR now carries a foreign
  commit. Both #200 and #232 touch `web/package-lock.json`, so whichever merged second could have hit a
  conflict nobody would resolve automatically. Checked up front: `git merge-tree --write-tree` of main +
  #232 + #200 came out clean, and `npm ci` plus all five frontend gates passed on the combined tree. A
  textually clean lockfile merge is not proof on its own; the `npm ci` is.

## A formatter minor bump reformats 20 files — prove the output is unchanged, and pick a probe that can fail (2026-12-02)

PR #232 (dev-deps group) went red on `format:check`, which runs before tests and build and so hides
whether anything else is wrong. The cause was `prettier-plugin-svelte` 4.1.1 → 4.2.0, whose only minor
change is putting an element's content on its own lines instead of hugging `>` and `</` — the plugin
argues this is safe because Svelte 5 trims whitespace at the start and end of an element. 20 `.svelte`
files changed (+431 / −347 lines); `git diff -w` does not shrink that, because line breaks moved, so the
diff alone cannot show the change is cosmetic. The fix is `npx prettier --write .` on the PR branch, then
the full gate list (`lint`, `format:check`, `test:coverage`, `build`, `check:bundle-size`).

**The release note's claim was checked, not trusted:** `vite build --outDir <elsewhere>` before and after
the reformat (the "before" from `git checkout -- src` with the reformat saved as a patch) gave
**byte-identical** bundles (`diff -rq`). That comparison only counts if it can fail, so a deliberate
template change was built as a positive control.

🩸 **The first control proved nothing.** It added a trailing space before `</span>`, and the bundle came out
identical. That is exactly the whitespace Svelte 5 trims, so the probe could not tell "the comparison
works" from "the comparison is blind". The second control added a visible character (`X`), and the bundle
changed. Only then did "byte-identical" mean something. A positive control has to be a change the system
under test is known to *keep*. A probe from the same class as the change you are vetting is no control.

## `gh pr merge --delete-branch` writes to your checkout — that reflog entry is yours (2026-09-12)

`gh` (2.100.0) does not stop at the API call: after merging it checks the base branch out and runs
`git pull --ff-only`. So a session that only ever types `fetch` + `merge --ff-only` still finds

```
09:36:59  checkout: moving from docs/session-lessons to main
09:37:00  pull --ff-only origin main: Fast-forward      <- gh, not a human
09:19:00  merge origin/main: Fast-forward               <- what this session's own updates look like
```

in its reflog, and `Fast-forward / CLAUDE.md | 44 +++` in the terminal — which reads like GitHub
confirming the merge but is `gh` reporting a **write to the local worktree**.

🩸 On 2026-09-12 that entry was taken as proof of a foreign actor in the worktree, on the reasoning
"I don't use `pull`". True of everything typed by hand, and still wrong: **the list of commands you
typed is not the list of commands that ran under your identity.** `gh`, hooks and IDE integrations
all write as you. An unrecognised reflog entry is your own tooling first and a stranger second.

**Concurrency, same hour, the part that nearly cost something.** A second Claude session was
cleaning up the same worktree and deleted eleven stale local branches at 09:40:06; this session's
own `git branch -d` ran 40 s later into "branch not found". Harmless — but its safety filter was
"tip is contained in `main`", and two minutes earlier that filter would have waved through
`docs/session-lessons`, whose commit (09:33:19, the whole content of PR #121) was not in `main` yet
and not pushed. **A "merged into main" filter is blind to exactly one branch: the one someone is
working on right now.** Before deleting branches in a worktree you do not own, check for a foreign
`index.lock` / recent reflog activity, or just announce it first.

## A digest-pinned base image freezes package CVEs, and the pin may already be the newest tag (2026-09-12)

The `v0.6.4` publish run was blocked by the Trivy gate in `publish-image.yml`
(`severity: HIGH,CRITICAL`, `ignore-unfixed: true`, `exit-code: 1`) over
CVE-2026-14456 — `libcrypto3` / `libssl3` 3.5.7-r0, fixed in 3.5.8-r0.

🩸 **The reflex fix does not work here: bump the base-image digest.** The pinned
`alpine:3.24@sha256:28bd5fe8…` **was** the current digest of the `3.24` tag on
Docker Hub — Alpine does not rebuild a point-release image for every package
CVE, so there was no newer base image to move to. Check that before reaching for
a bump, it costs one registry call:

```bash
T=$(curl -s "https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/alpine:pull" | python3 -c "import sys,json;print(json.load(sys.stdin)['token'])")
curl -sI -H "Authorization: Bearer $T" -H "Accept: application/vnd.oci.image.index.v1+json" \
  https://registry-1.docker.io/v2/library/alpine/manifests/3.24 | grep -i docker-content-digest
```

The fix is `apk upgrade --no-cache` ahead of the `apk add` in the runtime stage
(v0.6.5). It gives up nothing that `apk add --no-cache` had not already given
up — package versions were always resolved against the repo, only the base layer
is pinned. Verify the repo actually carries the fix first, rather than hoping:
fetch `https://dl-cdn.alpinelinux.org/alpine/v3.24/main/x86_64/APKINDEX.tar.gz`
and read the `P:`/`V:` pairs. A `.trivyignore` was the alternative and was
rejected — the "not exploitable here" argument (static Go binary, never links
OpenSSL, no QUIC server in the image) is sound but is an argument, and the gate
checks the package set.

🩸 **A failed publish run can still have published something.** `publish-image`
is one job: build+push, sign, scan, extract notes, create Release. The Trivy
failure came *after* push and sign, so `v0.6.4` ended up in GHCR — tagged,
`latest` moved onto it, cosign signature and Rekor entry present — while the
release-notes and Release steps were skipped. The run's conclusion says
`failure` and tells you nothing about which half landed. **Read the step list
(`gh api repos/<o>/<r>/actions/jobs/<id> --jq '.steps[]'`), not the run
conclusion.**

Recovering that state by hand-creating the Release would publish exactly what
the project's own gate rejected. v0.6.5 was cut instead with the fix as its only
content, which also moved `latest` off the unscanned image; the orphaned v0.6.4
image and its `.sig` were deleted from GHCR afterwards. Note that the delete
needs `delete:packages` on the `gh` token (the usual `repo, workflow, read:org,
gist` set is not enough) — otherwise it is a browser job.

## A run-failure list is an archive, not a state (2026-09-14)

`gh run list --status failure` returns every run that ever failed — forever, including one whose
**very next commit on the same PR** fixed it. The GitHub notification inbox shows the same archive.
Two "unread failed runs" reported from a sweep of this repo were both settled history:

- **`ci/go-1.27` is a branch name, not a check name.** It is PR #110: commit `24d4c352` failed at
  12:35 Z on 2026-09-02 with `panic: file requires newer Go version go1.27 (application built with
  go1.26)` (golangci-lint v2.12.2 — the stdlib-lag trap documented in `docs/DEVELOPMENT.md`), commit
  `d4e51788` bumped golangci-lint to v2.13.2 and went green at 12:39 Z, and the PR **merged at
  12:43 Z**. The branch is gone. Eight minutes of red, preserved indefinitely.
- **`v0.6.4`** is the Trivy-gate failure described two sections above, superseded by v0.6.5.

Read the state, not the archive: `gh run list --branch <b>` (newest run wins) plus
`gh pr list --state open`. Three traps came with this one:

🩸 **The count was the window edge, not a finding.** "Exactly two failures" came from `--limit 10`;
`--limit 20` returns 20, back to 2026-07-22. A limit reads like a result.

🩸 **A branch name reads like a check name.** The required checks are in
`gh api repos/<o>/<r>/branches/main/protection` — currently `Release-file version sync`, `Go tests`,
`Go vulnerability check`, `Go lint`, `Frontend build`, `Docker image build`, `Toolchain sync`, plus
`Docs lint` since 2026-10-06. None is
named after a branch, so the hypothesis "that red check is silently blocking Dependabot auto-merge"
was structurally impossible before it was worth measuring (and there were zero open PRs anyway).

🩸 **Read this file before reaching for `gh`.** Both causes were already written down here and in
`docs/DEVELOPMENT.md`; the sweep that raised the alarm had not read either, and handed a settled
state on as an open item. The repo memory is the first query, the API the second.

