package main

// Names of the sensors. MQTT discovery has no translations, Home Assistant
// shows the name it is given. So the bridge asks for the language in use.

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"
)

// label is the name of an entity. The key is part of the MQTT topic and of the
// unique id, never change it. id is used for new entities in English.
type label struct{ key, de, id, en string }

var labels = []label{
	{"klingel", "Klingel", "doorbell", "Doorbell"},
	{"gesicht", "Gesicht erkannt", "face", "Face recognized"},
	{"person", "Zuletzt erkannte Person", "last_person", "Last recognized person"},
	{"batterie", "Batterie schwach", "battery", "Battery low"},
	{"bewegung", "Bewegung", "motion", "Motion"},
	{"livebild_aktiv", "Livebild aktiv", "live_view", "Live view active"},
	{"cloud", "Aqara-Cloud", "cloud", "Aqara cloud"},
	{"wlan", "WLAN-Signal", "wifi", "Wi-Fi signal"},
	{"letztes_bild", "Letztes Bild", "last_picture", "Last picture"},
}

func unknownPerson(lang string) string {
	if lang == "de" {
		return "Unbekannt"
	}
	return "Unknown"
}

// labelOf returns the name and the end of the entity id.
func labelOf(key, lang string) (name, id string) {
	for _, l := range labels {
		if l.key == key {
			if lang == "de" {
				return l.de, l.key
			}
			return l.en, l.id
		}
	}
	return key, key
}

// language is de or en. Home Assistant may start after this app, so the last
// known answer is kept in a file and used until it answers.
type language struct {
	fixed string // option, empty or auto to ask Home Assistant
	ha    *haClient
	path  string

	mu sync.Mutex
}

func (l *language) get(ctx context.Context) string {
	if l == nil {
		return "en"
	}
	if l.fixed != "" && l.fixed != "auto" {
		return l.fixed
	}
	l.mu.Lock() // the cameras ask at the same time
	defer l.mu.Unlock()
	if l.ha != nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var r struct{ Language string }
		if err := l.ha.do(ctx, "GET", "/config", nil, &r); err == nil && r.Language != "" {
			lang := "en"
			if r.Language == "de" || strings.HasPrefix(r.Language, "de-") {
				lang = "de"
			}
			_ = os.WriteFile(l.path, []byte(lang), 0o600)
			return lang
		}
	}
	if b, err := os.ReadFile(l.path); err == nil && string(b) == "de" {
		return "de"
	}
	return "en"
}
