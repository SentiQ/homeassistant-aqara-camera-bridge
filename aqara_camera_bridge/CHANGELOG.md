# Changelog

## 0.6.2

- The log tells when motion detection or face recognition is switched off in the Aqara app. The camera then reports nothing, and Home Assistant shows no motion
- The documentation explains which switches the G4 and the other cameras need
- HomeKit Secure Video during a live view is confirmed for the G2H Pro as well

## 0.6.1

- Home Assistant downloads a finished image now instead of building the app itself. Installing and updating is much faster

## 0.6.0

- Settings in English and German
- Sensor names follow the language of Home Assistant (German, otherwise English). The new option `language` overrides this. Existing entity ids do not change
- Documentation in English and German
- Fixed the German names of the settings, the file was damaged

## 0.5.1

- Sensors also appear if the MQTT broker starts after the app
- No more reports of old motion when one cloud request fails for a while
- If the picture freezes while the sound goes on, the app requests it again
- Live views are closed properly when the app stops
- Camera names survive a power cut while they are being saved
- The log names cameras that are not supported
- Corrected wrong and missing statements in the readme and the documentation

## 0.5.0

- More cameras, experimental: Camera Hub G3, Camera E1, Camera Hub G5 Pro, Camera Hub G2H

## 0.4.0

- New name: Aqara Camera Bridge (formerly Aqara G4 Bridge)
- Installation and updates through a GitHub repository

## 0.3.0

- The app adds the cameras with live view to Home Assistant by itself

## 0.2.0

- Camera Hub G2H Pro and several cameras at the same time

## 0.1.5

- First version for the Doorbell G4
