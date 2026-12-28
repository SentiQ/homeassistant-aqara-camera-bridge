# Aqara Camera Bridge

**English** · [Deutsch](#deutsch)

**Aqara cameras in Home Assistant, without removing them from Apple Home.**

This app adds your Aqara cameras to Home Assistant as well. Their pairing with Apple Home stays
as it is, and you can keep using HomeKit Secure Video.

![Dashboard with two cameras, doorbell and motion, with example pictures](images/dashboard.png)

## Supported cameras

| Camera | Status |
|---|---|
| Doorbell G4 | ✅ Tested on a real device |
| Camera Hub G2H Pro | ✅ Tested on a real device |
| Camera Hub G3 | 🧪 Experimental |
| Camera E1 | 🧪 Experimental |
| Camera Hub G5 Pro | 🧪 Experimental |
| Camera Hub G2H | 🧪 Experimental |

*Experimental* means: according to
[aqara-g5pro-mqtt](https://github.com/resonaura/aqara-g5pro-mqtt) the camera speaks the same
protocol, but nobody has tried it with this app yet. For some variants of the G5 Pro and the G2H
even that is an assumption. Motion may be missing, most likely on the G2H, and there is no
picture if the camera sends H.265. Whether HomeKit Secure Video keeps recording during a live view
is unknown too. Please fill in the
[camera report](https://github.com/SentiQ/homeassistant-aqara-camera-bridge/issues/new?template=camera-report.yml)
and say how it went, also if everything works.

## What you get

| | Doorbell G4 | Other cameras |
|---|:---:|:---:|
| Live view up to 1080p with sound | ✅ | ✅ |
| Motion | ✅ ¹ | ✅ ¹ |
| Last picture | ✅ | ✅ |
| Doorbell press | ✅ | – |
| Face recognised, with name | ✅ ¹ | – |
| Low battery warning | ✅ | – |
| Wi-Fi signal | ✅ | ✅ |

¹ Has to be switched on in Aqara Home, even if Apple Home already detects motion. The
[documentation](aqara_camera_bridge/DOCS.md#motion-and-faces) names the switches. Not certain on experimental cameras.

In Home Assistant every camera appears as two devices: the live view under **Generic Camera**,
everything else under **MQTT**. Without the MQTT integration you only get the live view.

<img src="images/sensors.png" width="560" alt="Device page of the G4 with its sensors, with an example picture">

Several cameras can run at the same time. If you add one to Aqara Home later, restart the app.
Other models are skipped, the log names them. Two-way audio is not included.

## How it works

The app behaves like another phone running Aqara Home. HomeKit is not involved.

- **Picture and sound** come straight over your home network. A camera is only contacted while
  someone is watching, and the G4 also for a short time after the bell rings.
- **Doorbell and motion events** are fetched from the Aqara cloud every 5 seconds, so they
  arrive with a delay of a few seconds.
- **The login** goes through the Aqara cloud, also when a live view starts. It therefore does
  not work entirely without internet access.

## Requirements

- Home Assistant OS or Supervised on amd64 or aarch64
- The cameras are set up in **Aqara Home**, not only in Apple Home
- An Aqara account with **e-mail and password** (see the next section)
- For the doorbell, motion and the other sensors: the MQTT integration with a broker, for
  example Mosquitto

## Which Aqara account?

| How you sign in to Aqara Home | What you enter in this app |
|---|---|
| With e-mail and password | This account or a second one |
| Without a password, for example “Sign in with Apple” | A **second account** with e-mail and password |

A second account is a good idea in both cases: the password of your main account is then not
stored in Home Assistant, and you can revoke the access at any time.

### Setting up a second account

1. **Register:** Sign out of Aqara Home and create a new account with a different e-mail
   address and a password. Choose the **same region** as for your main account. With a second
   phone or tablet you do not have to sign out.
2. **Invite:** Sign in with your main account again. Open the home settings in your profile,
   choose your home and then the option to invite new members. Invite the new account as
   **admin** and allow access to the security devices too.
3. **Accept:** Accept the invitation with the second account and check that you can see the
   cameras and their live view there.
4. **Enter:** Use the e-mail address and password of the second account in this app.

The names of the menu items may differ between versions of Aqara Home.

> **Important:** Do not remove the cameras from Aqara Home and do not reset them while doing
> this. It could cost you the pairing with Apple Home. The second account has to remain a
> member of your home.

## Installation

[![Add repository to Home Assistant](https://my.home-assistant.io/badges/supervisor_add_addon_repository.svg)](https://my.home-assistant.io/redirect/supervisor_add_addon_repository/?repository_url=https%3A%2F%2Fgithub.com%2FSentiQ%2Fhomeassistant-aqara-camera-bridge)

1. Click the button, or open **Settings → Apps → App store**, choose **Repositories** from the
   menu at the top right and add this address:

   ```
   https://github.com/SentiQ/homeassistant-aqara-camera-bridge
   ```
2. Install **Aqara Camera Bridge** from the app store. Home Assistant downloads a finished
   image, nothing is built on your device.
3. Enter e-mail, password and region under **Configuration** and start the app.

Everything else appears by itself: the cameras with live view as Generic Camera, the doorbell
and the sensors under MQTT. If a camera cannot be reached at the moment, the app adds it later.

## Tips

- **Is the live view of the G4 choppy?** Set the picture quality to `720p`. In testing it ran
  much more smoothly than 1080p.
- **Do not leave the live view of the G4 open all the time**, and do not switch on “Preload
  stream”. Both put a strain on the battery and Wi-Fi of the doorbell.
- **Check HomeKit Secure Video once:** Open the live view in Home Assistant, walk past the
  camera and see whether the clip shows up in Apple Home. This is confirmed for the G4 and
  the G2H Pro.

All settings, the addresses of the live views and help with errors are in the **Documentation**
tab ([DOCS.md](aqara_camera_bridge/DOCS.md)).

## Good to know

This is an unofficial project with no connection to Aqara or Apple. A firmware update from Aqara
can break it. Uninstalling leaves nothing behind on the cameras. In Home Assistant you have to
delete the added cameras and the devices under MQTT yourself.

The protocol comes from [aqara-g4-for-windows](https://github.com/ahegaocore/aqara-g4-for-windows),
and [go2rtc](https://github.com/AlexxIT/go2rtc) serves the live views. All sources are listed in
the documentation, the licence (MIT) is in [LICENSE](LICENSE).

---

# Deutsch

[English](#aqara-camera-bridge) · **Deutsch**

**Aqara-Kameras in Home Assistant, ohne sie aus Apple Home zu entfernen.**

Die App bringt deine Aqara-Kameras zusätzlich in Home Assistant.
Die Kopplung mit Apple Home bleibt unverändert, HomeKit Secure Video lässt sich weiter nutzen.

![Dashboard mit zwei Kameras, Klingel und Bewegung, mit Beispielbildern](images/dashboard.png)

## Unterstützte Kameras

| Kamera | Stand |
|---|---|
| Doorbell G4 | ✅ An einem echten Gerät erprobt |
| Camera Hub G2H Pro | ✅ An einem echten Gerät erprobt |
| Camera Hub G3 | 🧪 Experimentell |
| Camera E1 | 🧪 Experimentell |
| Camera Hub G5 Pro | 🧪 Experimentell |
| Camera Hub G2H | 🧪 Experimentell |

*Experimentell* heißt: Laut [aqara-g5pro-mqtt](https://github.com/resonaura/aqara-g5pro-mqtt)
spricht die Kamera dasselbe Protokoll, mit dieser App hat sie aber noch niemand ausprobiert.
Bei einzelnen Varianten von G5 Pro und G2H ist auch das nur eine Annahme. Bewegung kann fehlen, am
ehesten beim G2H, und wenn die Kamera H.265 sendet, gibt es kein Bild. Ob HomeKit Secure Video
während eines Livebilds weiter aufnimmt, ist hier ebenfalls offen. Fülle bitte die
[Rückmeldung zur Kamera](https://github.com/SentiQ/homeassistant-aqara-camera-bridge/issues/new?template=camera-report.yml)
aus, auch wenn alles klappt.

## Was du bekommst

| | Doorbell G4 | Übrige Kameras |
|---|:---:|:---:|
| Livebild bis 1080p mit Ton | ✅ | ✅ |
| Bewegung | ✅ ¹ | ✅ ¹ |
| Letztes Bild | ✅ | ✅ |
| Klingeln | ✅ | – |
| Gesicht erkannt, mit Namen | ✅ ¹ | – |
| Warnung bei schwacher Batterie | ✅ | – |
| WLAN-Signal | ✅ | ✅ |

¹ Muss in Aqara Home eingeschaltet sein, auch wenn Apple Home Bewegung schon erkennt. Die
[Dokumentation](aqara_camera_bridge/DOCS.md#bewegung-und-gesichter) nennt die Schalter. Bei experimentellen Kameras nicht sicher.

In Home Assistant erscheint jede Kamera als zwei Geräte: das Livebild unter **Generic Camera**
(Allgemeine Kamera), alles andere unter **MQTT**. Ohne die MQTT-Integration gibt es nur das Livebild.

<img src="images/sensors.png" width="560" alt="Geräteseite der G4 mit ihren Sensoren, mit einem Beispielbild">

Mehrere Kameras laufen gleichzeitig. Kommt in Aqara Home später eine dazu, starte die App neu.
Andere Modelle werden übersprungen, das Protokoll nennt sie. Gegensprechen ist nicht enthalten.

## So funktioniert es

Die App verhält sich wie ein weiteres Handy mit Aqara Home. HomeKit kommt darin nicht vor.

- **Bild und Ton** kommen direkt über dein Heimnetz. Eine Kamera wird nur angesprochen,
  solange jemand zusieht, bei der G4 auch kurz nach dem Klingeln.
- **Klingeln und Bewegung** fragt die App alle 5 Sekunden bei der Aqara-Cloud ab. Sie
  kommen deshalb einige Sekunden verzögert an.
- **Die Anmeldung** läuft über die Aqara-Cloud, auch beim Start eines Livebilds. Ganz ohne
  Internet geht es also nicht.

## Voraussetzungen

- Home Assistant OS oder Supervised auf amd64 oder aarch64
- Die Kameras sind in **Aqara Home** eingerichtet, nicht nur in Apple Home
- Ein Aqara-Konto mit **E-Mail und Passwort** (siehe nächster Abschnitt)
- Für Klingeln, Bewegung und die übrigen Sensoren: die MQTT-Integration mit einem Broker,
  zum Beispiel Mosquitto

## Welches Aqara-Konto?

| So meldest du dich in Aqara Home an | Das trägst du in der App ein |
|---|---|
| Mit E-Mail und Passwort | Dieses Konto oder ein Zweitkonto |
| Ohne Passwort, etwa „Mit Apple anmelden“ | Ein **Zweitkonto** mit E-Mail und Passwort |

Ein Zweitkonto ist in beiden Fällen empfehlenswert: Das Passwort deines Hauptkontos liegt
dann nicht in Home Assistant, und du kannst den Zugang jederzeit wieder entziehen.

### Zweitkonto einrichten

1. **Registrieren:** Melde dich in Aqara Home ab und lege ein neues Konto mit einer anderen
   E-Mail-Adresse und einem Passwort an. Wähle **dieselbe Region** wie beim Hauptkonto. Mit
   einem zweiten Handy oder Tablet musst du dich nicht abmelden.
2. **Einladen:** Melde dich wieder mit dem Hauptkonto an. Öffne im Profil die
   Home-Einstellungen, wähle dein Zuhause und dann „Neue Mitglieder einladen“. Lade das neue
   Konto als **Admin** ein und erlaube auch die Sicherheitsgeräte.
3. **Annehmen:** Nimm die Einladung mit dem Zweitkonto an und prüfe, ob du die Kameras und
   ihr Livebild dort siehst.
4. **Eintragen:** Verwende E-Mail und Passwort des Zweitkontos in der App.

Die Menüpunkte können je nach Version von Aqara Home etwas anders heißen.

> **Wichtig:** Entferne die Kameras dabei nicht aus Aqara Home und setze sie nicht zurück.
> Das könnte die Kopplung mit Apple Home kosten. Das Zweitkonto muss dauerhaft Mitglied
> deines Zuhauses bleiben.

## Installation

[![Repository zu Home Assistant hinzufügen](https://my.home-assistant.io/badges/supervisor_add_addon_repository.svg)](https://my.home-assistant.io/redirect/supervisor_add_addon_repository/?repository_url=https%3A%2F%2Fgithub.com%2FSentiQ%2Fhomeassistant-aqara-camera-bridge)

1. Klicke auf den Button oder öffne **Einstellungen → Apps → App-Store**, wähle im Menü oben
   rechts **Repositories** und füge diese Adresse hinzu:

   ```
   https://github.com/SentiQ/homeassistant-aqara-camera-bridge
   ```
2. Installiere **Aqara Camera Bridge** aus dem App-Store. Home Assistant lädt ein
   fertiges Image, auf deinem Gerät wird nichts gebaut.
3. Trage unter **Konfiguration** E-Mail, Passwort und Region ein und starte die App.

Danach erscheint alles von selbst: die Kameras mit Livebild als Generic Camera (Allgemeine
Kamera), Klingel und Sensoren unter MQTT. Ist eine Kamera gerade nicht erreichbar, legt die
App sie später an.

## Tipps

- **Ruckelt das Livebild der G4?** Stelle die Bildqualität auf `720p`. Im Test lief das
  deutlich flüssiger als 1080p.
- **Lass das Livebild der G4 nicht dauerhaft offen** und schalte „Preload stream“ nicht ein.
  Beides belastet Batterie und WLAN der Klingel.
- **Prüfe einmal HomeKit Secure Video:** Öffne das Livebild in Home Assistant, geh vor der
  Kamera vorbei und sieh in Apple Home nach, ob der Clip da ist. Bei der G4 und der
  G2H Pro ist das bestätigt.

Alle Einstellungen, die Adressen der Livebilder und Hilfe bei Fehlern stehen im Reiter
**Dokumentation** ([DOCS.md](aqara_camera_bridge/DOCS.md)).

## Gut zu wissen

Dies ist ein inoffizielles Projekt ohne Verbindung zu Aqara oder Apple. Ein Firmware-Update
von Aqara kann es unterbrechen. Beim Deinstallieren bleibt an den Kameras nichts zurück. In
Home Assistant löschst du die angelegten Kameras und die Geräte unter MQTT selbst.

Das Protokoll stammt aus [aqara-g4-for-windows](https://github.com/ahegaocore/aqara-g4-for-windows),
die Livebilder stellt [go2rtc](https://github.com/AlexxIT/go2rtc) bereit. Alle Quellen stehen in
der Dokumentation, die Lizenz (MIT) in [LICENSE](LICENSE).
