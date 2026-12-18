---
name: fleet-scan
description: Subnetz-Scan der Shelly-Flotte über das shellyadmin-MCP starten, auswerten und nur sicher bestätigen (confirm_scan). Aufrufen bei „Scan machen", „neue IP übernehmen", „Gerät fehlt in der Liste", „confirm_scan".
---

Hintergrund und Messreihen: `docs/FLEET-OPERATIONS.md` (Rescan-Fallen, `shelly-hz2`). Schreibende
Aufrufe nur nach Vorschau und Okay des Betreibers.

1. **Exklusiv arbeiten:** Ist die ShellyAdmin-Oberfläche offen, kann sie selbst scannen.
   Scans haben genau zwei Auslöser (MCP und SPA), keinen Zeitplan.
2. **Immer `start_scan` zuerst** (Vorschau, dann `confirm: true`). `scan_status` vor einem eigenen
   Scan zeigt die Liste des **vorigen** Scans. `job_id` und `started_at` nach dem Start notieren und
   bei jedem Poll vergleichen — eine andere `job_id` ist ein fremder Scan.
3. **Bruch statt Zahl:** gefunden gegen `list_devices` → `total` im selben Lauf. Jedes fehlende Gerät
   per mDNS (`dscacheutil -q host -a name shelly-<name>.local`) und `curl -s http://<ip>/shelly`
   prüfen, mit einem erreichbaren Gerät als Positivkontrolle. Kein HTTP und kein mDNS = aus.
4. **`confirm_scan` nur mit vollständiger Liste.** `UpsertDevices` behandelt die übergebenen MACs als
   gesamten Fund: jedes andere Gerät bekommt einen Fehlversuch und geht ab zwei offline. Also nie eine
   schmale Liste „nur für das eine Gerät", und nie bestätigen, wenn weniger gefunden wurde als im
   Inventar steht. Vorher prüfen, dass `.47` (`shelly-hz2`) in `pending` steht — der Pro 3EM fällt
   gelegentlich aus dem Scan (Tail-Latenz, akzeptiertes Restrisiko).
5. **Vor dem Bestätigen** ein bekannt geändertes Feld (z. B. die neue IP) in `pending` nachsehen.
6. **Belege:** `get_logs` ist unter Scan-Last unvollständig; die Wahrheit über einen Scan ist
   `pending` aus `scan_status`, für Paketebene `tcpdump` auf dem scannenden Host.
