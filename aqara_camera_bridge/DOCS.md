# Aqara Camera Bridge

Bringt Aqara-Kameras zusätzlich in Home Assistant. Die Kopplung mit Apple Home bleibt,
wie sie ist. Dass HomeKit Secure Video auch während eines Livebilds weiter aufnimmt, ist bei
der G4 bestätigt, bei den übrigen Kameras noch nicht.

Erprobt sind die Doorbell G4 und der Camera Hub G2H Pro. Experimentell dabei sind Camera
Hub G3, Camera E1, Camera Hub G5 Pro und Camera Hub G2H: Sie sprechen dasselbe Protokoll,
wurden mit dieser App aber noch nicht an echten Geräten geprüft. Sendet eine Kamera
H.265, zeigt die App kein Bild.

## Wie es funktioniert

Die App verhält sich wie ein weiteres Handy mit Aqara Home. Sie holt
Bild und Ton über das lokale Protokoll der App direkt von der Kamera, bei der G4 vom Gong.
HomeKit kommt darin nicht vor: keine Kopplung, kein HomeKit-Code, kein Entfernen
aus Apple Home.

- **Livebild:** lokal im Heimnetz, bis 1080p mit Ton. Die Klingel wird nur
  angesprochen, solange jemand zusieht, und nach dem Klingeln für 30 Sekunden.
- **Klingeln, Bewegung, Gesicht:** über die Aqara-Cloud, alle 5 Sekunden abgefragt.
  Eine Meldung kommt daher einige Sekunden verzögert.
- **Übrige Kameras:** Livebild und Bewegung. Für die Bewegung muss die Bewegungserkennung in
  Aqara Home eingeschaltet sein. Geräusch-, Tier- und Alarmfunktionen sind nicht enthalten.
- **Anmeldung:** Auch das Livebild braucht beim Start kurz die Aqara-Cloud.
- **Home Assistant:** Die App nutzt dessen Schnittstelle nur, um die Kameras anzulegen und zu
  benennen.

## Voraussetzungen

1. Die Kameras sind auch in der App **Aqara Home** eingerichtet, nicht nur in Apple Home.
   Wer sich dort ohne Passwort anmeldet, etwa mit Apple, braucht ein Zweitkonto mit
   E-Mail und Passwort, das als Admin in das Zuhause eingeladen ist. Die Schritte stehen
   in der [Readme](README.md).
2. Home Assistant OS oder Supervised auf amd64 oder aarch64.
3. MQTT-Integration mit Broker (z. B. Mosquitto) für Klingeln und Bewegung. Das
   Livebild geht auch ohne.

## Einrichten

1. **Einstellungen → Apps → App-Store** öffnen (früher „Add-ons“), oben rechts im Menü
   **Repositories** wählen und `https://github.com/SentiQ/homeassistant-aqara-camera-bridge` hinzufügen.
2. **Aqara Camera Bridge** installieren (baut einige Minuten).
3. In der Konfiguration E-Mail, Passwort und Region eintragen, dann starten.
   Klingel, Bewegung und letztes Bild erscheinen von selbst unter MQTT.
4. Die Kameras mit Livebild legt die App nach dem Start selbst in Home Assistant an,
   als **Generic Camera** (Allgemeine Kamera) mit dem Namen aus Aqara Home. Dafür öffnet
   sie jedes Livebild einmal kurz. Eine Kamera, die gerade nicht erreichbar ist, folgt
   später (nach einer Minute, dann in größeren Abständen bis zu einer Stunde).
   Vorhandene Kameras mit derselben Adresse werden erkannt und nicht verändert, von dir
   gelöschte nicht neu angelegt. Abschalten: `create_cameras`.

Wer die Kameras lieber selbst anlegt, trägt diese Werte ein:

- Standbild-URL: `http://127.0.0.1:8565/g4.jpg`
- Stream-URL: `rtsp://127.0.0.1:8564/g4`
- RTSP-Transport: TCP

Die erste G2H Pro heißt `g2hpro` statt `g4`, weitere heißen `g2hpro_2`, `g2hpro_3` und so
weiter. Bei den übrigen Modellen lautet der Name `g3`, `e1`, `g5pro` oder `g2h`. Jede Kamera behält ihren Namen dauerhaft. Das Protokoll nennt ihn beim Start.

„Preload stream“ bei der Kamera **nicht** einschalten. Sonst läuft das Bild
dauernd, was Batterie und WLAN der Klingel belastet.

Das Standbild ist immer das letzte gesehene Bild. Es weckt die Klingel nicht.

## Prüfen, ob HomeKit Secure Video weiter aufnimmt

Livebild in Home Assistant öffnen, vor der Kamera vorbeigehen und danach in
Apple Home nachsehen, ob der Clip vorhanden ist.

## Wenn etwas nicht geht

| Meldung im Protokoll | Bedeutung |
|---|---|
| `code 810` | E-Mail oder Passwort falsch. Nächster Versuch nach 15 Minuten oder Neustart. |
| `no supported camera in this Aqara account` | Falsche Region, falsches Konto oder Einladung ins Zuhause nicht angenommen. Oder das Modell wird nicht unterstützt, dann nennt die Meldung es. |
| `no MQTT broker yet` | Kein Broker gefunden, deshalb fehlen Klingel und Sensoren. Die App sucht weiter. Prüfe, ob Mosquitto läuft, oder trage `mqtt_url` ein. |
| `cameras this app does not support` | Diese Modelle überspringt die App. |
| `did not answer on the local network` | Gong oder Kamera nicht erreichbar. `hub_ip` (G4) oder `g2h_ip` (G2H Pro) setzen, bei VLANs UDP zwischen beiden erlauben. Beide gelten nur bei genau einer Kamera dieses Modells. Mehrere gleiche und die übrigen Modelle findet die App nur im selben Netz. |
| `accepted the login but sent no video` | G4: Außenteil nicht erreichbar oder Batterie leer. G2H Pro: Kamera in der App ausgeschaltet (Ruhemodus). |

## Entfernen

App deinstallieren, dann in Home Assistant die Kameras (Generic Camera) und die Geräte unter
MQTT löschen. An den Kameras selbst bleibt nichts zurück.

## Herkunft

Das Protokoll stammt aus [aqara-g4-for-windows](https://github.com/ahegaocore/aqara-g4-for-windows)
(MIT), das mit einer echten G4 (EU) erprobt ist. Zusätzliche Erkenntnisse aus
[aqara-g5pro-mqtt](https://github.com/resonaura/aqara-g5pro-mqtt) (MIT),
[Aqara-LANLink](https://github.com/absent42/Aqara-LANLink) (MIT) und
[ha-aqara-devices](https://github.com/Darkdragon14/ha-aqara-devices). Dass weitere Aqara-Kameras
dasselbe Protokoll sprechen, zeigt ebenfalls aqara-g5pro-mqtt. RTSP über
[go2rtc](https://github.com/AlexxIT/go2rtc) (MIT). Inoffiziell, ein
Firmware-Update von Aqara kann es unterbrechen.
