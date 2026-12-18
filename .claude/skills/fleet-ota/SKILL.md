---
name: fleet-ota
description: Firmware-Rollout über die Shelly-Flotte mit shellyadmin vorbereiten, ausführen und nachprüfen. Aufrufen bei „Flotte updaten", „Firmware X ausrollen", „OTA hängt/bricht ab", „warum ist Gerät noch auf alter Firmware".
---

Hintergrund und Messungen: `docs/FLEET-OPERATIONS.md` (OTA-Abbrüche, Mesh-AP 2026-09-23) und
`docs/SHELLY-API.md` (Firmware-Index, `stage`). Install-Aufrufe nur nach Vorschau und Okay.

1. **Changelog lesen**, bevor Code angefasst wird: neue RPC-Methoden oder Status-Felder? Gegen
   `Shelly.ListMethods` auf einem echten Gerät prüfen, nicht gegen die Changelog-Zeile.
2. **Funkweg vor dem Rollout:** in UniFi `list_devices` → `uplink.type`; Geräte hinter einem
   drahtlos angebundenen AP mit `ping -c 40 -i 0.25 <ip>` testen. Paketverlust sagt Abbrüche voraus,
   RSSI nicht. Mesh-AP lieber vorübergehend abschalten als hineinzuwiederholen.
3. **Zugangsdaten stimmen?** Falsche Credentials über die Flotte lösen ab 2.0.0 die geräteseitige
   Sperre (`429`) aus.
4. **Ausrollen** per `firmware_install` (Vorschau, dann `confirm: true`), Fortschritt mit
   `firmware_install_status`. Ein Gerät live beobachten: `curl -N http://<ip>/debug/log`
   (`ota_progress`, `ota_error`).
5. **`unknown` heißt nicht fehlgeschlagen** — manche Geräte sind nur langsamer als das Job-Fenster.
   Vor jedem Retry die Version direkt am Gerät lesen: `curl -s http://<ip>/shelly`.
6. **Abschluss belegen** per Versionszählung über alle Geräte (`/shelly` je Gerät), nicht per Klick
   oder Job-Status. Danach `firmware_check`, damit der Cache stimmt.
7. Ursache zufälliger `premature end of data`-Abbrüche ist unbekannt: nicht aus einem Paar Läufen
   erklären, A/B immer am selben Gerät.
