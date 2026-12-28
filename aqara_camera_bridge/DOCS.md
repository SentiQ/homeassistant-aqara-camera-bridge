# Aqara Camera Bridge

**English** · [Deutsch](#deutsch)

Adds Aqara cameras to Home Assistant as well. Their pairing with Apple Home stays as it is. That
HomeKit Secure Video keeps recording during a live view is confirmed for the G4 and the G2H
Pro, not yet for the other cameras.

The Doorbell G4 and the Camera Hub G2H Pro are tested. The Camera Hub G3, Camera E1, Camera Hub
G5 Pro and Camera Hub G2H are included as experimental: they speak the same protocol, but have
not been tried with this app on real devices yet. If a camera sends H.265, the app shows no picture.

## How it works

The app behaves like another phone running Aqara Home. It gets picture and sound through the local
protocol of that app straight from the camera, for the G4 from its chime. HomeKit is not involved:
no pairing, no HomeKit code, no removal from Apple Home.

- **Live view:** local in your home network, up to 1080p with sound. The doorbell is only contacted
  while someone is watching, and for 30 seconds after it rings.
- **Doorbell, motion, face:** through the Aqara cloud, asked every 5 seconds. Events therefore
  arrive with a delay of a few seconds.
- **Other cameras:** live view and motion. Motion detection has to be switched on in Aqara Home.
  Sound, pet and alarm functions are not included.
- **Login:** the live view needs the Aqara cloud for a moment too when it starts.
- **Home Assistant:** the app uses its interface only to add and name the cameras and to ask for
  the language.

## Requirements

1. The cameras are also set up in the **Aqara Home** app, not only in Apple Home. If you sign in
   there without a password, for example with Apple, you need a second account with e-mail and
   password that is invited to your home as admin. The steps are in the [readme](README.md).
2. Home Assistant OS or Supervised on amd64 or aarch64.
3. The MQTT integration with a broker (for example Mosquitto) for doorbell and motion. The live
   view works without it.

## Setup

1. Open **Settings → Apps → App store** (formerly “Add-ons”), choose **Repositories** from the menu
   at the top right and add `https://github.com/SentiQ/homeassistant-aqara-camera-bridge`.
2. Install **Aqara Camera Bridge**.
3. Enter e-mail, password and region in the configuration, then start the app. Doorbell, motion and
   last picture appear by themselves under MQTT.
4. The app adds the cameras with live view to Home Assistant after the start, as **Generic Camera**
   with the name from Aqara Home. To do so it opens every live view once for a moment. A camera that
   cannot be reached follows later (after a minute, then at longer intervals of up to an hour).
   Existing cameras with the same address are recognized and not changed, cameras you deleted are
   not added again. To turn this off: `create_cameras`.

If you prefer to add the cameras yourself, use these values:

- Still image URL: `http://127.0.0.1:8565/g4.jpg`
- Stream source: `rtsp://127.0.0.1:8564/g4`
- RTSP transport: TCP

The first G2H Pro is called `g2hpro` instead of `g4`, further ones `g2hpro_2`, `g2hpro_3` and so on.
For the other models the name is `g3`, `e1`, `g5pro` or `g2h`. Every camera keeps its name for good.
The log shows it at the start.

Do **not** switch on “Preload stream” for the camera. Otherwise the live view runs all the time,
which puts a strain on the battery and Wi-Fi of the doorbell.

The still image is always the last picture seen. It does not wake the doorbell.

## Language of the sensor names

The sensors are named to match the language of Home Assistant (**Settings → System → General**):
German, otherwise English. The option `language` sets it yourself. Restart the app after changing
it. Entity ids do not change.

## Motion and faces

Apple Home detects motion by itself. For Home Assistant, detection has to be switched on in the
**Aqara Home** app as well, in the settings of the camera:

- **Motion on the G4:** switch on the video recording of loitering detection and keep power saving
  mode off. This costs battery.
- **Faces on the G4:** More Settings → Detection → Face Recognition.
- **Other cameras:** switch on motion detection.

**Which face was it?** The sensor “Last recognized person” of the G4 shows it. Aqara only sends a
number for each person saved in Aqara Home, not the name. To see names:

1. Let the doorbell recognize the person once. The sensor then shows the number.
2. Add `number=name` to the option “Names of faces”, for example `123456=Anna`.
3. Restart the app. From the next time on the name appears.

“Unknown” means that a face was seen, but Aqara did not send a number. For automations, use the
event “Face recognized” with its attribute `person`.

The log of this app says at the start which of these is switched off. The menus may be named a
little differently depending on the version of the app.

## Checking that HomeKit Secure Video still records

Open the live view in Home Assistant, walk past the camera and then check in Apple Home whether the
clip is there.

## If something does not work

| Message in the log | Meaning |
|---|---|
| `code 810` | Wrong e-mail or password. Next attempt after 15 minutes or a restart. |
| `no supported camera in this Aqara account` | Wrong region, wrong account or invitation to the home not accepted. Or the model is not supported, then the message names it. |
| `no MQTT broker yet` | No broker found, so doorbell and sensors are missing. The app keeps looking. Check that Mosquitto is running, or set `mqtt_url`. |
| `cameras this app does not support` | The app skips these models. |
| `did not answer on the local network` | Chime or camera cannot be reached. Set `hub_ip` (G4) or `g2h_ip` (G2H Pro), and with VLANs allow UDP between both. They only apply if there is exactly one camera of that model. Several of the same model and the other models are only found in the same network. |
| `accepted the login but sent no video` | G4: outdoor unit cannot be reached or battery empty. G2H Pro: camera switched off in the app (sleep mode). |

## Removing the app

Uninstall the app, then delete the cameras (Generic Camera) and the devices under MQTT in Home
Assistant. Nothing is left behind on the cameras themselves.

## Origin

The protocol comes from [aqara-g4-for-windows](https://github.com/ahegaocore/aqara-g4-for-windows)
(MIT), which is proven on a real G4 (EU). Further findings from
[aqara-g5pro-mqtt](https://github.com/resonaura/aqara-g5pro-mqtt) (MIT),
[Aqara-LANLink](https://github.com/absent42/Aqara-LANLink) (MIT) and
[ha-aqara-devices](https://github.com/Darkdragon14/ha-aqara-devices). That other Aqara cameras speak
the same protocol is also shown by aqara-g5pro-mqtt. RTSP through
[go2rtc](https://github.com/AlexxIT/go2rtc) (MIT). Unofficial, a firmware update from Aqara can
break it.

---

# Deutsch

[English](#aqara-camera-bridge) · **Deutsch**

Bringt Aqara-Kameras zusätzlich in Home Assistant. Die Kopplung mit Apple Home bleibt,
wie sie ist. Dass HomeKit Secure Video auch während eines Livebilds weiter aufnimmt, ist bei
der G4 und der G2H Pro bestätigt, bei den übrigen Kameras noch nicht.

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
  benennen und um die eingestellte Sprache abzufragen.

## Voraussetzungen

1. Die Kameras sind auch in der App **Aqara Home** eingerichtet, nicht nur in Apple Home.
   Wer sich dort ohne Passwort anmeldet, etwa mit Apple, braucht ein Zweitkonto mit
   E-Mail und Passwort, das als Admin in das Zuhause eingeladen ist. Die Schritte stehen
   in der [Readme](README.md#deutsch).
2. Home Assistant OS oder Supervised auf amd64 oder aarch64.
3. MQTT-Integration mit Broker (z. B. Mosquitto) für Klingeln und Bewegung. Das
   Livebild geht auch ohne.

## Einrichten

1. **Einstellungen → Apps → App-Store** öffnen (früher „Add-ons“), oben rechts im Menü
   **Repositories** wählen und `https://github.com/SentiQ/homeassistant-aqara-camera-bridge` hinzufügen.
2. **Aqara Camera Bridge** installieren.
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

## Sprache der Sensornamen

Die Sensoren heißen so, wie es zur Sprache von Home Assistant passt (**Einstellungen → System →
Allgemein**): Deutsch, sonst Englisch. Mit der Option `language` legst du sie fest. Nach einer
Änderung dort die App neu starten. Entitäts-IDs ändern sich dabei nicht.

## Bewegung und Gesichter

Apple Home erkennt Bewegung selbst. Für Home Assistant muss die Erkennung zusätzlich in der App
**Aqara Home** eingeschaltet sein, in den Einstellungen der Kamera:

- **Bewegung bei der G4:** die Videoaufzeichnung der Verweilerkennung einschalten und den
  Energiesparmodus ausgeschaltet lassen. Das kostet Batterie.
- **Gesichter bei der G4:** Weitere Einstellungen → Erkennung → Gesichtserkennung.
- **Übrige Kameras:** die Bewegungserkennung einschalten.

**Welches Gesicht war es?** Das zeigt der Sensor „Zuletzt erkannte Person“ der G4. Aqara schickt
zu jeder in Aqara Home angelegten Person nur eine Nummer, keinen Namen. So siehst du Namen:

1. Lass die Klingel die Person einmal erkennen. Der Sensor zeigt danach die Nummer.
2. Trage in der Option „Namen der Gesichter“ `Nummer=Name` ein, zum Beispiel `123456=Anna`.
3. Starte die App neu. Ab der nächsten Erkennung erscheint der Name.

„Unbekannt“ heißt: Es wurde ein Gesicht gesehen, aber Aqara hat keine Nummer geschickt. Nutze für
Automationen das Ereignis „Gesicht erkannt“ mit seinem Attribut `person`.

Das Protokoll dieser App nennt beim Start, was davon ausgeschaltet ist. Die Menüs können je nach
Version der App etwas anders heißen.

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
