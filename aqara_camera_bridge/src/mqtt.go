package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type mqttConfig struct{ URL, User, Password string }

// publisher announces one camera through MQTT discovery. Until start is called
// it only collects states and writes events to the log.
type publisher struct {
	node  string
	dev   camera
	hub   *hub
	lang  *language
	warm  time.Duration
	faces map[string]string // names by number of the person

	mu     sync.Mutex
	client mqtt.Client       // nil without a broker
	state  map[string][]byte // retained states, sent again after a reconnect
}

func (p *publisher) topic(name string) string { return p.dev.kind.topic + "/" + p.node + "/" + name }

func newPublisher(dev camera, h *hub, warm time.Duration) *publisher {
	return &publisher{node: dev.kind.node + md5hex(dev.DID)[:10], dev: dev, hub: h, warm: warm, state: map[string][]byte{}}
}

func (p *publisher) start(cfg mqttConfig) {
	dev := p.dev
	o := mqtt.NewClientOptions().AddBroker(cfg.URL).SetClientID("aqara_g4_bridge_"+p.node).
		SetUsername(cfg.User).SetPassword(cfg.Password).
		SetConnectRetry(true).SetConnectRetryInterval(10*time.Second).SetMaxReconnectInterval(time.Minute).
		SetWill(p.topic("availability"), "offline", 1, true).
		SetOnConnectHandler(func(c mqtt.Client) {
			logf("%s: MQTT connected", dev.title())
			c.Subscribe("homeassistant/status", 0, func(_ mqtt.Client, m mqtt.Message) {
				if string(m.Payload()) == "online" {
					go p.announce(c)
				}
			})
			go p.announce(c)
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) { logf("%s: MQTT connection lost: %v", dev.title(), err) })
	c := mqtt.NewClient(o)
	p.mu.Lock()
	p.client = c
	p.mu.Unlock()
	c.Connect()
}

// connected returns the client if messages can be sent right now.
func (p *publisher) connected() mqtt.Client {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client != nil && p.client.IsConnectionOpen() {
		return p.client
	}
	return nil
}

func (p *publisher) announce(c mqtt.Client) {
	dev := map[string]any{"identifiers": []string{p.node}, "manufacturer": "Aqara",
		"model": p.dev.kind.product, "model_id": p.dev.Model, "name": p.dev.title()}
	lang := p.lang.get(context.Background())
	add := func(kind, key string, cfg map[string]any) {
		name, id := labelOf(key, lang)
		cfg["name"] = name
		cfg["unique_id"] = p.node + "_" + key
		cfg["default_entity_id"] = kind + ".aqara_" + p.dev.slug + "_" + id
		cfg["device"] = dev
		cfg["availability"] = []any{map[string]string{"topic": p.topic("availability")}}
		if _, ok := cfg["state_topic"]; !ok && kind != "image" {
			cfg["state_topic"] = p.topic(key)
		}
		b, _ := json.Marshal(cfg)
		c.Publish("homeassistant/"+kind+"/"+p.node+"/"+key+"/config", 1, true, b)
	}
	diag := "diagnostic"
	if p.dev.kind.bell {
		add("event", "klingel", map[string]any{"device_class": "doorbell", "event_types": []string{"ring"}})
		add("event", "gesicht", map[string]any{"icon": "mdi:face-recognition", "event_types": []string{"face"}})
		add("sensor", "person", map[string]any{"icon": "mdi:account-eye"})
		add("binary_sensor", "batterie", map[string]any{"device_class": "battery", "entity_category": diag})
	}
	add("binary_sensor", "bewegung", map[string]any{"device_class": "motion", "off_delay": 30})
	add("binary_sensor", "livebild_aktiv", map[string]any{"device_class": "running", "entity_category": diag})
	add("binary_sensor", "cloud", map[string]any{"device_class": "connectivity", "entity_category": diag})
	add("sensor", "wlan", map[string]any{"device_class": "signal_strength",
		"unit_of_measurement": "dBm", "state_class": "measurement", "entity_category": diag})
	add("image", "letztes_bild", map[string]any{"image_topic": p.topic("image"), "content_type": "image/jpeg"})

	c.Publish(p.topic("availability"), 1, true, "online")
	p.mu.Lock()
	defer p.mu.Unlock()
	for t, b := range p.state {
		c.Publish(t, 1, true, b)
	}
}

func (p *publisher) retain(name string, b []byte) {
	t := p.topic(name)
	p.mu.Lock()
	p.state[t] = b
	p.mu.Unlock()
	if c := p.connected(); c != nil {
		c.Publish(t, 1, true, b)
	}
}

// fire sends a momentary event. It is never stored or sent late.
func (p *publisher) fire(name, payload string) {
	if c := p.connected(); c != nil {
		c.Publish(p.topic(name), 1, false, payload)
	} else {
		p.hub.logf("event %s not sent, no MQTT connection", name)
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

// face tells who was recognized. Aqara sends a number, the names come from the
// option faces.
func (p *publisher) face(person string) {
	name := p.faces[person]
	switch {
	case person == "":
		person, name = "0", unknownPerson(p.lang.get(context.Background()))
	case name == "":
		name = person
		logf("%s: face of person %s recognized. To see a name, add %s=Name to the option faces", p.dev.title(), person, person)
	}
	b, _ := json.Marshal(map[string]string{"event_type": "face", "person": name, "person_id": person})
	p.retain("person", []byte(name))
	p.fire("gesicht", string(b))
}

// parseFaces reads entries like 123456=Anna.
func parseFaces(list []string) map[string]string {
	m := map[string]string{}
	for _, s := range list {
		id, name, ok := strings.Cut(s, "=")
		if id, name = strings.TrimSpace(id), strings.TrimSpace(name); !ok || id == "" || name == "" {
			logf("option faces: %q is not in the form number=name", s)
			continue
		}
		m[id] = name
	}
	return m
}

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
	if c := p.connected(); c != nil {
		c.Publish(p.topic("availability"), 1, true, "offline").WaitTimeout(time.Second)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client != nil {
		p.client.Disconnect(250)
	}
}
