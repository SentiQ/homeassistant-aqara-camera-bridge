package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestHomeAssistant lets the real program add cameras to a real Home
// Assistant. It needs G4_HA_API, G4_HA_WS, SUPERVISOR_TOKEN and G4_BIN.
func TestHomeAssistant(t *testing.T) {
	bin := os.Getenv("G4_BIN")
	if bin == "" || os.Getenv("G4_HA_API") == "" {
		t.Skip("no Home Assistant")
	}
	g := startSim(t, 0)
	dir := t.TempDir()
	run := func(d time.Duration, during func(context.Context)) string {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		var out strings.Builder
		cmd := exec.CommandContext(ctx, bin, "serve")
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.Env = append(os.Environ(), "G4_DATA_DIR="+dir, "G4_LAN_PORT="+strconv.Itoa(int(lanPort)))
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if during != nil {
			during(ctx)
		}
		_ = cmd.Wait()
		t.Log(out.String())
		return out.String()
	}
	c := newHAClient()
	cameras := func() (names []string) {
		var all []struct {
			ID         string `json:"entity_id"`
			State      string
			Attributes struct {
				Name string `json:"friendly_name"`
			}
		}
		if err := c.do(context.Background(), "GET", "/states", nil, &all); err != nil {
			t.Fatal(err)
		}
		for _, e := range all {
			if strings.HasPrefix(e.ID, "camera.") {
				names = append(names, e.ID+"="+e.Attributes.Name+"/"+e.State)
			}
		}
		return names
	}

	// The G4 exists already, added by hand while the bridge was running.
	set := func(create bool) {
		o, _ := json.Marshal(map[string]any{"email": "a@b.c", "password": "pw", "hub_ip": "127.0.0.1", "g2h_ip": "127.0.0.1", "create_cameras": create})
		_ = os.WriteFile(dir+"/options.json", o, 0o600)
	}
	set(false)
	run(14*time.Second, func(ctx context.Context) {
		time.Sleep(2 * time.Second)
		if _, err := c.create(ctx, "g4", ""); err != nil {
			t.Error(err)
		}
	})
	set(true)
	run(17*time.Second, nil)
	first := cameras()
	t.Log(first)
	if len(first) != 2 || !strings.Contains(strings.Join(first, " "), "camera.aqara_g2hpro=Wohnzimmer/") {
		t.Error("cameras", first)
	}
	req, _ := http.NewRequest("GET", c.api+"/camera_proxy/camera.aqara_g2hpro", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 && res.StatusCode != 500 {
		t.Error("picture", err, res.StatusCode)
	}
	before := g.sessions.Load() + g.second.sessions.Load()
	_ = os.Remove(dir + "/ha_cameras.json") // even without its notes it finds the cameras
	run(10*time.Second, nil)
	if n := cameras(); len(n) != 2 {
		t.Error("cameras after a restart", n)
	}
	if n := g.sessions.Load() + g.second.sessions.Load(); n != before {
		t.Error("restart contacted the cameras", n-before)
	}
}
