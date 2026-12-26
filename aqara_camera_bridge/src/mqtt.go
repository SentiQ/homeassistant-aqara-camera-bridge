package main

import (
	"encoding/json"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type mqttConfig struct{ URL, User, Password string }

// publisher announces one camera through MQTT discovery.
type publisher struct {
	client mqtt.Client
	node   string
	dev    camera
	hub    *hub
	warm   time.Duration

	mu    sync.Mutex
	state map[string][]byte // retained states, sent again after a reconnect
}

func (p *publisher) topic(name string) string { return p.dev.kind.topic + "/" + p.node + "/" + name }

func newPublisher(cfg mqttConfig, dev camera, h *hub, warm time.Duration) *publisher {
	p := &publisher{node: dev.kind.node + md5hex(dev.DID)[:10], dev: dev, hub: h, warm: warm, state: map[string][]byte{}}
	o := mqtt.NewClientOptions().AddBroker(cfg.URL).SetClientID("aqara_g4_bridge_"+p.node).
		SetUsername(cfg.User).SetPassword(cfg.Password).
		SetConnectRetry(true).SetConnectRetryInterval(10*time.Second).SetMaxReconnectInterval(time.Minute).
		SetWill(p.topic("availability"), "offline", 1, true).
		SetOnConnectHandler(func(c mqtt.Client) {
			logf("%s: MQTT connected", dev.title())
			c.Subscribe("homeassistant/status", 0, func(_ mqtt.Client, m mqtt.Message) {
				if string(m.Payload()) == "online" {
					go p.announce()
				}
			})
			go p.announce()
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) { logf("%s: MQTT connection lost: %v", dev.title(), err) })
	p.client = mqtt.NewClient(o)
	return p
}

func (p *publisher) announce() {
	dev := map[string]any{"identifiers": []string{p.node}, "manufacturer": "Aqara",
		"model": p.dev.kind.product, "model_id": p.dev.Model, "name": p.dev.title()}
	add := func(kind, key string, cfg map[string]any) {
		cfg["unique_id"] = p.node + "_" + key
		cfg["default_entity_id"] = kind + ".aqara_" + p.dev.slug + "_" + key
		cfg["device"] = dev
		cfg["availability"] = []any{map[string]string{"topic": p.topic("availability")}}
		if _, ok := cfg["state_topic"]; !ok && kind != "image" {
			cfg["state_topic"] = p.topic(key)
		}
		b, _ := json.Marshal(cfg)
		p.client.Publish("homeassistant/"+kind+"/"+p.node+"/"+key+"/config", 1, true, b)
	}
	diag := "diagnostic"
	if p.dev.kind.bell {
		add("event", "klingel", map[string]any{"name": "Klingel", "device_class": "doorbell", "event_types": []string{"ring"}})
		add("event", "gesicht", map[string]any{"name": "Gesicht erkannt", "icon": "mdi:face-recognition", "event_types": []string{"face"}})
		add("binary_sensor", "batterie", map[string]any{"name": "Batterie schwach", "device_class": "battery", "entity_category": diag})
	}
	add("binary_sensor", "bewegung", map[string]any{"name": "Bewegung", "device_class": "motion", "off_delay": 30})
	add("binary_sensor", "livebild_aktiv", map[string]any{"name": "Livebild aktiv", "device_class": "running", "entity_category": diag})
	add("binary_sensor", "cloud", map[string]any{"name": "Aqara-Cloud", "device_class": "connectivity", "entity_category": diag})
	add("sensor", "wlan", map[string]any{"name": "WLAN-Signal", "device_class": "signal_strength",
		"unit_of_measurement": "dBm", "state_class": "measurement", "entity_category": diag})
	add("image", "letztes_bild", map[string]any{"name": "Letztes Bild", "image_topic": p.topic("image"), "content_type": "image/jpeg"})

	p.client.Publish(p.topic("availability"), 1, true, "online")
	p.mu.Lock()
	defer p.mu.Unlock()
	for t, b := range p.state {
		p.client.Publish(t, 1, true, b)
	}
}

func (p *publisher) retain(name string, b []byte) {
	t := p.topic(name)
	p.mu.Lock()
	p.state[t] = b
	p.mu.Unlock()
	if p.client.IsConnectionOpen() {
		p.client.Publish(t, 1, true, b)
	}
}

// fire sends a momentary event. It is never stored or sent late.
func (p *publisher) fire(name, payload string) {
	if p.client.IsConnectionOpen() {
		p.client.Publish(p.topic(name), 1, false, payload)
	}
}

func onOff(b bool) []byte {
	if b {
		return []byte("ON")
	}
	return []byte("OFF")
}

func (p *publisher) ring() {
	logf("doorbell pressed")
	p.fire("klingel", `{"event_type":"ring"}`)
	if p.warm > 0 {
		go p.hub.warmUp(p.warm)
	}
}

func (p *publisher) motion() {
	if debug {
		p.hub.logf("motion")
	}
	p.fire("bewegung", "ON")
}

func (p *publisher) face() { p.fire("gesicht", `{"event_type":"face"}`) }

func (p *publisher) status(low *bool, rssi string) {
	if low != nil && p.dev.kind.bell {
		p.retain("batterie", onOff(*low))
	}
	if rssi != "" {
		p.retain("wlan", []byte(rssi))
	}
}

func (p *publisher) online(b bool) { p.retain("cloud", onOff(b)) }

func (p *publisher) stop() {
	if p.client.IsConnectionOpen() {
		p.client.Publish(p.topic("availability"), 1, true, "offline").WaitTimeout(time.Second)
	}
	p.client.Disconnect(250)
}

// logSink is used when no MQTT broker is available.
type logSink struct {
	hub  *hub
	warm time.Duration
}

func (l logSink) ring() {
	logf("doorbell pressed")
	if l.warm > 0 {
		go l.hub.warmUp(l.warm)
	}
}
func (l logSink) motion()              { l.hub.logf("motion") }
func (l logSink) face()                { l.hub.logf("face") }
func (l logSink) status(*bool, string) {}
func (l logSink) online(bool)          {}
