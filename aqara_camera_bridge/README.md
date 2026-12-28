# Aqara Camera Bridge

**English** · [Deutsch](#deutsch)

**Aqara cameras in Home Assistant, without removing them from Apple Home.**

This app adds your Aqara cameras to Home Assistant as well. Their pairing with Apple Home stays
as it is, and you can keep using HomeKit Secure Video.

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
[documentation](https://github.com/SentiQ/homeassistant-aqara-camera-bridge/blob/main/aqara_camera_bridge/DOCS.md#motion-and-faces) names the switches. Not certain on experimental cameras.

In Home Assistant every camera appears as two devices: the live view under **Generic Camera**,
everything else under **MQTT**. Without the MQTT integration you only get the live view.

Several cameras can run at the same time. If you add one to Aqara Home later, restart the app.
Other models are skipped, the log names them. Two-way audio is not included.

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

## Setup

Enter e-mail, password and region under **Configuration** and start the app. Everything else
appears by itself: the cameras with live view as Generic Camera, the doorbell and the sensors
under MQTT.

All settings, the addresses of the live views and help with errors are in the **Documentation**
tab ([DOCS.md](DOCS.md)).

Unofficial project with no connection to Aqara or Apple. Source code and full readme:
[github.com/SentiQ/homeassistant-aqara-camera-bridge](https://github.com/SentiQ/homeassistant-aqara-camera-bridge)

---

# Deutsch

[English](#aqara-camera-bridge) · **Deutsch**

**Aqara-Kameras in Home Assistant, ohne sie aus Apple Home zu entfernen.**

Die App bringt deine Aqara-Kameras zusätzlich in Home Assistant.
Die Kopplung mit Apple Home bleibt unverändert, HomeKit Secure Video lässt sich weiter nutzen.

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
[Dokumentation](https://github.com/SentiQ/homeassistant-aqara-camera-bridge/blob/main/aqara_camera_bridge/DOCS.md#bewegung-und-gesichter) nennt die Schalter. Bei experimentellen Kameras nicht sicher.

In Home Assistant erscheint jede Kamera als zwei Geräte: das Livebild unter **Generic Camera**
(Allgemeine Kamera), alles andere unter **MQTT**. Ohne die MQTT-Integration gibt es nur das Livebild.

Mehrere Kameras laufen gleichzeitig. Kommt in Aqara Home später eine dazu, starte die App neu.
Andere Modelle werden übersprungen, das Protokoll nennt sie. Gegensprechen ist nicht enthalten.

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

## Einrichten

Trage unter **Konfiguration** E-Mail, Passwort und Region ein und starte die App. Danach
erscheint alles von selbst: die Kameras mit Livebild als Generic Camera (Allgemeine Kamera),
Klingel und Sensoren unter MQTT.

Alle Einstellungen, die Adressen der Livebilder und Hilfe bei Fehlern stehen im Reiter
**Dokumentation** ([DOCS.md](DOCS.md)).

Inoffizielles Projekt ohne Verbindung zu Aqara oder Apple. Quellcode und ausführliche Readme:
[github.com/SentiQ/homeassistant-aqara-camera-bridge](https://github.com/SentiQ/homeassistant-aqara-camera-bridge)
