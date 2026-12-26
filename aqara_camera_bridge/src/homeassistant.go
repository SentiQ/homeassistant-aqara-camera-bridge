package main

// Creates the live cameras in Home Assistant. MQTT discovery cannot do that,
// because MQTT cameras only show single pictures. So the bridge fills in the
// "Generic Camera" form through the Home Assistant API, like a person would.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type haClient struct{ api, ws, token string }

func newHAClient() *haClient {
	token := os.Getenv("SUPERVISOR_TOKEN")
	if token == "" {
		return nil
	}
	base := env("G4_SUPERVISOR_URL", "http://supervisor") + "/core"
	return &haClient{env("G4_HA_API", base+"/api"),
		env("G4_HA_WS", "ws"+strings.TrimPrefix(base, "http")+"/websocket"), token}
}

// The form waits up to 30 s for the first picture.
var haHTTP = &http.Client{Timeout: 90 * time.Second}

func (c *haClient) do(ctx context.Context, method, path string, in, out any) error {
	var body bytes.Buffer
	if in != nil {
		_ = json.NewEncoder(&body).Encode(in)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.api+path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := haHTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("Home Assistant API: HTTP %d", res.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

type haField struct {
	Name        string
	Description struct {
		Suggested any `json:"suggested_value"`
	}
}

type haFlow struct {
	ID     string `json:"flow_id"`
	Type   string
	Step   string `json:"step_id"`
	Errors map[string]string
	Fields []haField `json:"data_schema"`
	Result struct {
		EntryID string `json:"entry_id"`
	}
}

const (
	haEntries    = "/config/config_entries/entry"
	haFlowPath   = "/config/config_entries/flow"
	haOptionFlow = "/config/config_entries/options/flow"
)

func streamURL(slug string) string { return "rtsp://127.0.0.1:" + rtspPort + "/" + slug }

// existing lists the stream addresses of all generic cameras. They only show
// up in the options form, which is opened and discarded again.
func (c *haClient) existing(ctx context.Context) (out []string, err error) {
	var entries []struct {
		ID         string `json:"entry_id"`
		DisabledBy any    `json:"disabled_by"`
	}
	if err := c.do(ctx, "GET", haEntries+"?domain=generic", nil, &entries); err != nil {
		return nil, err
	}
	for _, e := range entries {
		var f haFlow
		if err := c.do(ctx, "POST", haOptionFlow, map[string]any{"handler": e.ID}, &f); err != nil {
			return nil, fmt.Errorf("reading an existing camera: %w", err)
		}
		_ = c.do(ctx, "DELETE", haOptionFlow+"/"+f.ID, nil, nil)
		for _, x := range f.Fields {
			if s, ok := x.Description.Suggested.(string); ok && x.Name == "stream_source" {
				out = append(out, s)
			}
		}
	}
	return out, nil
}

// create adds one camera and returns the id of its config entry.
func (c *haClient) create(ctx context.Context, slug, rtspPassword string) (string, error) {
	var f haFlow
	if err := c.do(ctx, "POST", haFlowPath, map[string]any{"handler": "generic"}, &f); err != nil {
		return "", err
	}
	id, done := f.ID, false
	defer func() {
		if !done {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = c.do(ctx, "DELETE", haFlowPath+"/"+id, nil, nil)
		}
	}()
	in := map[string]any{"stream_source": streamURL(slug), "still_image_url": "http://" + httpAddr + "/" + slug + ".jpg"}
	more := map[string]any{"framerate": 2, "verify_ssl": true, "rtsp_transport": "tcp", "authentication": "basic"}
	if slices.ContainsFunc(f.Fields, func(x haField) bool { return x.Name == "advanced" }) {
		in["advanced"] = more
	} else { // older versions of Home Assistant have no section
		maps.Copy(in, more)
	}
	if rtspPassword != "" {
		in["username"], in["password"] = "g4", rtspPassword
	}
	f = haFlow{}
	if err := c.do(ctx, "POST", haFlowPath+"/"+id, in, &f); err != nil {
		return "", err
	}
	if len(f.Errors) > 0 || f.Step != "user_confirm" {
		return "", fmt.Errorf("Home Assistant got no picture %v", f.Errors)
	}
	f = haFlow{}
	if err := c.do(ctx, "POST", haFlowPath+"/"+id, map[string]any{"confirmed_ok": true}, &f); err != nil {
		return "", err
	}
	if f.Type != "create_entry" {
		return "", errors.New("Home Assistant did not create the camera")
	}
	done = true
	return f.Result.EntryID, nil
}

// rename replaces the default name, which is the IP address.
func (c *haClient) rename(ctx context.Context, entry, title, entityID string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, c.ws, nil)
	if err != nil {
		return err
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	var m struct{ Type string }
	if err := ws.ReadJSON(&m); err != nil {
		return err
	}
	if err := ws.WriteJSON(map[string]string{"type": "auth", "access_token": c.token}); err != nil {
		return err
	}
	if err := ws.ReadJSON(&m); err != nil || m.Type != "auth_ok" {
		return errors.Join(errors.New("Home Assistant refused the login"), err)
	}
	n := 0
	call := func(out any, cmd map[string]any) error {
		n++
		cmd["id"] = n
		if err := ws.WriteJSON(cmd); err != nil {
			return err
		}
		for {
			var r struct {
				ID      int
				Success bool
				Result  json.RawMessage
				Error   struct{ Message string }
			}
			if err := ws.ReadJSON(&r); err != nil {
				return err
			}
			if r.ID != n {
				continue
			}
			if !r.Success {
				return errors.New(r.Error.Message)
			}
			if out != nil {
				return json.Unmarshal(r.Result, out)
			}
			return nil
		}
	}
	if err := call(nil, map[string]any{"type": "config_entries/update", "entry_id": entry, "title": title}); err != nil {
		return err
	}
	var all []struct {
		Entry  string `json:"config_entry_id"`
		Entity string `json:"entity_id"`
		Device string `json:"device_id"`
	}
	if err := call(&all, map[string]any{"type": "config/entity_registry/list"}); err != nil {
		return err
	}
	for _, e := range all {
		if e.Entry == entry {
			if err := call(nil, map[string]any{"type": "config/device_registry/update", "device_id": e.Device, "name_by_user": title}); err != nil {
				return err
			}
			if err := call(nil, map[string]any{"type": "config/entity_registry/update", "entity_id": e.Entity, "new_entity_id": entityID}); err != nil {
				return err
			}
		}
	}
	return c.do(ctx, "POST", haEntries+"/"+entry+"/reload", nil, nil)
}

// createCameras runs until every camera exists. What it created once is noted
// in a file, so that a camera deleted by the user stays deleted.
func createCameras(ctx context.Context, c *haClient, cams []camera, rtspPassword, path string) {
	made := loadNames(path)
	for wait := 5 * time.Second; ; wait = min(max(wait*2, time.Minute), time.Hour) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		open := 0
		for _, cam := range cams {
			if made[cam.DID] != "" {
				continue
			}
			how, err := c.ensure(ctx, cam, rtspPassword)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				open++
				logf("%s: not yet added to Home Assistant: %v", cam.title(), err)
				continue
			}
			logf("%s: camera %s", cam.title(), how)
			made[cam.DID] = how
			saveNames(path, made)
		}
		if open == 0 {
			return
		}
	}
}

func (c *haClient) ensure(ctx context.Context, cam camera, rtspPassword string) (string, error) {
	have, err := c.existing(ctx)
	if err != nil {
		return "", err
	}
	for _, s := range have {
		if strings.HasSuffix(strings.TrimSpace(s), ":"+rtspPort+"/"+cam.slug) {
			return "already exists in Home Assistant", nil
		}
	}
	entry, err := c.create(ctx, cam.slug, rtspPassword)
	if err != nil {
		return "", err
	}
	if err := c.rename(ctx, entry, cam.title(), "camera.aqara_"+cam.slug); err != nil {
		logf("%s: camera added, but not renamed: %v", cam.title(), err)
	}
	return "added to Home Assistant", nil
}
