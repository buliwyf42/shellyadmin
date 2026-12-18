---
name: release-deploy
description: shellyadmin-Release schneiden, auf den laufenden Container ausrollen und den Rollout belegen. Aufrufen bei „Release machen", „vX.Y.Z ausrollen", „läuft die neue Version?" oder nach einem Merge, der in Produktion soll.
---

Langfassung und Messbelege: `docs/DEVELOPMENT.md` §Release path, §Post-release verification,
§Deploying a release to the running container. Ein Merge ist kein Deploy.

1. **Release-Commit über einen PR** (direkter Push auf `main` wird vom Auto-Mode-Guard abgelehnt):
   `VERSION`, `web/package.json` und `web/package-lock.json` (`npm install --package-lock-only` in
   `web/`) synchron bumpen, `CHANGELOG.md`-Kopf `## [X.Y.Z] - YYYY-MM-DD — Untertitel`
   (`publish-image` zieht den Untertitel), `SECURITY.md`-Versionstabelle, README-Status.
   Vorher lokal die volle Prüfliste aus `CLAUDE.md` §Commands, dann
   `bash .claude/skills/doku-sync-shellyadmin/lint.sh`.
2. **Tag** nach dem Squash-Merge: leichtgewichtig `git tag vX.Y.Z <merge-commit>`,
   `git push origin vX.Y.Z`. Nur auf ausdrückliche Ansage des Betreibers.
3. **`publish-image` prüfen** (~17–22 min): nicht die Run-Conclusion lesen, sondern die Steps
   (`gh api repos/<o>/<r>/actions/jobs/<id> --jq '.steps[]'`) — ein roter Lauf kann schon gepusht und
   signiert haben. Dann die vier Punkte aus §Post-release verification.
4. **DB-Snapshot** vor dem Recreate: `scripts/snapshot-prod-db.sh` (nie `cp`, WAL-Modus).
5. **Ausrollen** mit der Ein-Schritt-Aktualisierung des Container-Managers
   (`batch_update_containers` mit der Container-ID von `shellyadmin`). Nicht `start_stack` /
   `restart_stack` (tauschen das Image nicht), nicht `down_stack` + `start_stack` (2026-07-22 kam der
   Stack nicht zuverlässig wieder).
6. **Belegen, nicht glauben:** die zurückgegebene **neue** Container-ID lesen →
   `running`/`healthy`, `RestartCount 0` → Container-`Image` → `list_images`-Eintrag → `repoDigests`
   = Digest, den GHCR für den Tag ausliefert. Das Label `org.opencontainers.image.version` zählt nicht.
7. **Antwort statt Image:** ein lesender Aufruf, der den geänderten Code durchläuft (Beispiel v1.2.0:
   `scan_status` liefert `job_id`). Ohne Verhaltensänderung: `GET /api/setup/status`.
   Meldet ein MCP-Client danach `Session terminated`, zuerst Container-Health und Startlog prüfen.
