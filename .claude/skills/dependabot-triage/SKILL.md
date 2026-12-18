---
name: dependabot-triage
description: Offene oder rote Dependabot-PRs in shellyadmin sichten und durchbringen (grün-aber-offen, Bundle-Budget, Prettier-Umformatierung, startup_failure). Aufrufen bei „Dependabot-Sichtung", „warum ist PR #N noch offen/rot?".
---

Langfassung und Belege: `docs/CI-AND-DEPENDENCIES.md`. Zuerst dort und in `CLAUDE.md` nachsehen,
dann erst `gh` fragen — die meisten Befunde sind dokumentierte Historie.

1. **Zustand statt Archiv:** `gh pr list --state open` und je Branch der neueste Lauf
   (`gh run list --branch <b> --limit 1`). `--status failure` listet auch längst behobene Läufe.
2. **Grün, aber offen** → das Auto-Merge-Gate, kein CI-Fehler. Die PR-Body-Tabelle lesen: hat ein
   Gruppenmitglied einen Major-Sprung, gilt die ganze Gruppe als major. Dann die Gates auf dem
   PR-Branch in einem Wegwerf-Worktree laufen lassen
   (`npm ci && npm run lint && npm run test:coverage && npm run build` bzw. Go-Prüfliste),
   Breaking Changes des Majors gegen den Code halten, Ergebnis berichten. Mergen nur auf Ansage.
3. **`startup_failure` ohne Jobs** im Auto-Merge-Workflow → GitHub-Sperre für `pull_request_target`;
   Grund steht nur auf der Web-Seite des Laufs (Annotations). Neu anstoßen mit `@dependabot rebase`.
4. **`check:bundle-size` rot** → erst zuordnen: gleicher `web/src`, nur anderes Lockfile, beide in
   Wegwerf-Worktrees bauen (`npm ci && npm run build && npm run check:bundle-size`). Nur wenn das
   Wachstum aus der Abhängigkeit kommt, `BUDGETS.js` in `web/scripts/check-bundle-size.mjs` mit ~3 %
   Luft anheben und im Kommentarblock begründen. Geschwister-PRs derselben Woche mitmessen.
5. **`format:check` rot nach Formatter-Bump** → `npx prettier --write .` auf dem PR-Branch, volle
   Gate-Liste. Belegen, dass das Bundle byte-gleich bleibt (`vite build --outDir` vorher/nachher,
   `diff -rq`), mit einer Positivkontrolle, die der Compiler **behält** (sichtbares Zeichen, kein
   Whitespace).
6. **Eigener Commit auf einem Dependabot-Branch** beendet dessen Rebases. Vorher prüfen, ob sich die
   offenen PRs vertragen: `git merge-tree --write-tree` und danach `npm ci` auf dem kombinierten Baum.
7. **Toolchain-Bump** (Dockerfile `golang:`/`node:`) scheitert bewusst an `Toolchain sync`: als
   manuellen PR setup-go/setup-node, Dockerfile und ggf. `golangci-lint` zusammen bewegen.
