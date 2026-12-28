package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// TestEndToEnd runs the real program with the real go2rtc and an MQTT broker.
func TestEndToEnd(t *testing.T) {
	bin, broker := os.Getenv("G4_BIN"), os.Getenv("G4_BROKER")
	if bin == "" || broker == "" {
		t.Skip("G4_BIN and G4_BROKER not set")
	}
	g := startSim(t, 0)
	g.ringTime.Store(1000)
	dir := t.TempDir()
	o, _ := json.Marshal(map[string]any{"email": "a@b.c", "password": "pw", "hub_ip": "127.0.0.1", "poll_seconds": 3,
		"ring_live_seconds": 10, "mqtt_url": broker, "faces": []string{"912345678901234567=Anna"}})
	_ = os.WriteFile(dir+"/options.json", o, 0o600)

	var mu sync.Mutex
	got := map[string][]string{}
	mc := mqtt.NewClient(mqtt.NewClientOptions().AddBroker(broker).SetClientID("test"))
	if tk := mc.Connect(); tk.Wait() && tk.Error() != nil {
		t.Fatal(tk.Error())
	}
	mc.Subscribe("#", 0, func(_ mqtt.Client, m mqtt.Message) {
		mu.Lock()
		got[m.Topic()] = append(got[m.Topic()], string(m.Payload()))
		mu.Unlock()
	}).Wait()
	find := func(suffix string) []string { // of the G4, whose topics must not change
		suffix = "/g4_" + md5hex(simDID)[:10] + suffix
		mu.Lock()
		defer mu.Unlock()
		for k, v := range got {
			if strings.HasSuffix(k, suffix) {
				return v
			}
		}
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "serve")
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.Env = append(os.Environ(), "G4_DATA_DIR="+dir, "G4_LAN_PORT="+strconv.Itoa(int(lanPort)))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(6 * time.Second)
	if g.sessions.Load() != 0 {
		t.Error("doorbell contacted without a viewer")
	}
	res, err := http.Get("http://127.0.0.1:8565/snapshot.jpg")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != string(placeholder) || g.sessions.Load() != 0 {
		t.Error("the still image must not wake the doorbell")
	}

	begin := time.Now()
	out, err := exec.Command("ffmpeg", "-v", "error", "-rtsp_transport", "tcp", "-i", "rtsp://127.0.0.1:8564/g4", "-t", "5",
		"-map", "0", "-f", "null", "-").CombinedOutput()
	t.Logf("RTSP: %v after %s: %s", err, time.Since(begin), out)
	if err != nil {
		t.Error("RTSP failed")
	}
	pr, _ := exec.Command("ffprobe", "-v", "error", "-rtsp_transport", "tcp", "-show_entries", "stream=codec_name,width,height", "-of", "csv", "rtsp://127.0.0.1:8564/g4").CombinedOutput()
	t.Logf("%s", pr)
	if !strings.Contains(string(pr), "h264,1920,1080") || !strings.Contains(string(pr), "aac") {
		t.Error("wrong tracks")
	}
	pr, _ = exec.Command("ffprobe", "-v", "error", "-rtsp_transport", "tcp", "-show_entries", "stream=codec_name,width,height", "-of", "csv", "rtsp://127.0.0.1:8564/g2hpro").CombinedOutput()
	if !strings.Contains(string(pr), "h264,1920,1080") || g.second.sessions.Load() == 0 {
		t.Errorf("G2H Pro: %s", pr)
	}
	time.Sleep(9 * time.Second)
	if g.second.active.Load() != 0 {
		t.Error("G2H Pro session not released")
	}
	g.second.occupied.Store(true)
	if g.active.Load() != 0 {
		t.Error("session not released")
	}

	before := g.sessions.Load()
	g.ringTime.Store(2000)
	g.pirAt.Store(5)
	g.faceAt.Store(5)
	time.Sleep(6 * time.Second)
	if v := find("/klingel"); len(v) != 1 || v[0] != `{"event_type":"ring"}` {
		t.Error("ring", v)
	}
	if v := find("/bewegung"); len(v) != 1 || v[0] != "ON" {
		t.Error("G4 motion", v)
	}
	if v := find("/gesicht"); len(v) != 1 || v[0] != `{"event_type":"face","person":"Anna","person_id":"912345678901234567"}` {
		t.Error("face", v)
	}
	if v := find("/person"); len(v) == 0 || v[0] != "Anna" {
		t.Error("person", v)
	}
	if g.sessions.Load() != before+1 {
		t.Error("no live view after the bell")
	}
	time.Sleep(2 * time.Second)
	if v := find("/image"); len(v) == 0 || !strings.HasPrefix(v[len(v)-1], "\xff\xd8") {
		t.Error("no picture")
	}
	for _, s := range []string{"/wlan", "/batterie", "/cloud", "/klingel/config", "/letztes_bild/config"} {
		t.Log(s, find(s))
	}
	mu.Lock()
	node := "aqara_g2hpro/g2hpro_" + md5hex(simDID2)[:10]
	if v := got[node+"/bewegung"]; len(v) != 1 || v[0] != "ON" {
		t.Error("G2H Pro motion", v)
	}
	if v := got[node+"/image"]; len(v) == 0 {
		t.Error("G2H Pro picture missing")
	}
	for k, v := range got {
		if strings.HasSuffix(k, "/config") {
			t.Log(k, v[0])
		}
	}
	mu.Unlock()
	cancel()
	_ = cmd.Wait()
	time.Sleep(300 * time.Millisecond)
	if v := find("/availability"); len(v) == 0 || v[len(v)-1] != "offline" {
		t.Error("availability", v)
	}
}
