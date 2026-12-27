package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"time"
)

// Switches in the Aqara app that decide whether a camera reports anything.
var reportSettings = map[string]string{
	"14.70.85": "motion detection", "4.50.85": "motion recording", "4.51.85": "motion push",
	"4.86.85": "PIR recording", "4.54.85": "face recording", "4.55.85": "face push",
	"4.138.85": "bell recording", "4.154.85": "bell push", "14.77.85": "person detection",
	"4.56.85": "person recording", "14.75.85": "face detection", "14.118.85": "detection type",
	"14.125.85": "scheduled sleep", "14.74.85": "14.74.85",
}

var eventNames = []string{"detect_human_event", "human_detect_event", "person_detect_event", "detect_face_event",
	"detect_stranger_face_event", "detect_pets_event", "mdtrigger", "soundtrigger", "bell_ring",
	"pir_event", "pir_trigger", "pir_detect_event", "detect_pir_event", "motion_event", "move_event", "human_event",
	"linger_event", "human_linger_event", "detect_linger_event", "loitering_event", "human_stay_event", "stay_event",
	"damage_event", "dismantle_event", "tamper_event", "high_temp_event", "low_temp_event", "device_offline_event"}

// eventTest watches everything that might report motion for a few minutes and
// writes down what changes. It shows which values a camera really sends.
func eventTest(ctx context.Context, c *cloud, cams []camera, d time.Duration) error {
	lf, err := os.Create("aqara-events.log")
	if err != nil {
		return err
	}
	defer lf.Close()
	log := func(s string, a ...any) {
		fmt.Fprintf(lf, time.Now().Format("15:04:05.000 ")+s+"\n", a...)
	}
	short := func(v, t any) string { // names of persons stay out of the log
		s := fmt.Sprint(v)
		if digits(s) && len(s) <= 40 {
			// ids stay readable
		} else if len(s) > 13 || v != nil && s != "" && (s[0] < '0' || s[0] > '9') && s != "true" && s != "false" {
			s = fmt.Sprintf("<%d characters, %s>", len(s), md5hex(s)[:6])
		}
		if ms, ok := millis(t); ok {
			return s + " @ " + time.UnixMilli(ms).Format("2006-01-02 15:04:05")
		}
		return fmt.Sprint(s, " @ ", t)
	}

	type probe struct{ traits, resources []string }
	probes := map[string]*probe{}
	seen := map[string]string{}
	read := func(cam camera, p *probe, first bool) {
		got := map[string]string{}
		for part := range slices.Chunk(p.traits, 20) {
			ts, err := c.traits(ctx, cam.DID, part...)
			if err != nil {
				log("%s traits %v: %v", cam.slug, part, err)
			}
			for _, t := range ts {
				got[t.Path] = short(t.Value, t.Time)
			}
		}
		for part := range slices.Chunk(p.resources, 40) {
			rs, err := c.resources(ctx, cam.DID, part...)
			if err != nil {
				log("%s resources %v: %v", cam.slug, part, err)
			}
			for _, r := range rs {
				got[r.ID] = short(r.Value, r.Time)
			}
		}
		as, err := c.attributes(ctx, cam.DID, eventNames...)
		if err != nil {
			log("%s names: %v", cam.slug, err)
		}
		for _, a := range as {
			got[a.Attr] = short(a.Value, a.Time)
		}
		for id, v := range got {
			key := cam.slug + " " + id
			if old, ok := seen[key]; first || !ok || old != v {
				if first {
					log("START  %-28s %s", key, v)
				} else {
					log("CHANGE %-28s %s  (was %s)", key, v, old)
					fmt.Printf("    %s  %s: %s hat sich geändert\n", time.Now().Format("15:04:05"), cam.title(), id)
				}
			}
			seen[key] = v
		}
	}

	cams = slices.DeleteFunc(slices.Clone(cams), func(c camera) bool { return !c.kind.bell })
	if len(cams) == 0 {
		return fmt.Errorf("no doorbell in this account")
	}
	for _, cam := range cams {
		log("camera %s %s", cam.slug, cam.Model)
		for id, name := range reportSettings {
			rs, err := c.resources(ctx, cam.DID, id)
			if err != nil {
				log("SETTING %s %s (%s): %v", cam.slug, id, name, err)
			}
			for _, r := range rs {
				log("SETTING %s %s (%s) = %s", cam.slug, id, name, short(r.Value, r.Time))
			}
		}
		p := &probe{}
		// An unknown id may fail the whole call, so try each one once.
		for _, id := range []string{traitButton, traitOccupancy, traitHuman, "2.136.32930", "4.219.20217", "6.218.20216", "7.217.20214", "9.221.20219"} {
			if _, err := c.traits(ctx, cam.DID, id); err == nil {
				p.traits = append(p.traits, id)
			} else {
				log("%s trait %s: %v", cam.slug, id, err)
			}
		}
		ids := []string{resCamMotion, "3.22.85", "14.1.111"}
		for n := 1; n <= 200; n++ {
			ids = append(ids, fmt.Sprintf("13.%d.85", n))
		}
		for part := range slices.Chunk(ids, 40) {
			p.resources = append(p.resources, usable(ctx, c, cam, part)...)
		}
		if cam.kind.bell {
			p.resources = append(p.resources, survey(ctx, c, cam, log)...)
			slices.Sort(p.resources)
			p.resources = slices.Compact(p.resources)
		}
		log("%s usable: %v %v", cam.slug, p.traits, p.resources)
		probes[cam.DID] = p
		read(cam, p, true)
		fmt.Printf("OK  %s: %d Werte werden beobachtet\n", cam.title(), len(p.traits)+len(p.resources)+len(eventNames))
	}

	fmt.Printf("\nBitte jetzt vor die Klingel gehen, ohne zu klingeln:\nerst etwa 20 Sekunden davor stehen, dann direkt in die Kamera schauen.\nIch beobachte %d Minuten lang.\n\n", int(d.Minutes()))
	for end := time.Now().Add(d); time.Now().Before(end) && ctx.Err() == nil; {
		for _, cam := range cams {
			read(cam, probes[cam.DID], false)
		}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
	log("end")
	fmt.Println("\nFertig. Protokoll: aqara-events.log")
	return nil
}

// usable returns the ids the cloud accepts, halving a list that fails.
func usable(ctx context.Context, c *cloud, cam camera, ids []string) []string {
	if len(ids) == 0 || ctx.Err() != nil {
		return nil
	}
	if _, err := c.resources(ctx, cam.DID, ids...); err == nil {
		return ids
	}
	if len(ids) == 1 {
		return nil
	}
	h := len(ids) / 2
	return append(usable(ctx, c, cam, ids[:h]), usable(ctx, c, cam, ids[h:])...)
}

func millis(t any) (int64, bool) {
	var ms int64
	switch v := t.(type) {
	case float64:
		ms = int64(v)
	default:
		if _, err := fmt.Sscan(fmt.Sprint(t), &ms); err != nil {
			return 0, false
		}
	}
	return ms, ms > 1e12
}

func digits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// survey asks for a wide range of ids and returns those with a value. It logs
// all fields of an answer, one of them may name the id.
func survey(ctx context.Context, c *cloud, cam camera, log func(string, ...any)) (found []string) {
	fmt.Println("    Ich sehe nach, welche Werte die Klingel kennt, das dauert bis zu zwei Minuten ...")
	var ids []string
	for a := 0; a <= 15; a++ {
		for b := 0; b <= 220; b++ {
			ids = append(ids, fmt.Sprintf("%d.%d.85", a, b))
		}
	}
	start := time.Now()
	for part := range slices.Chunk(ids, 60) {
		if ctx.Err() != nil || time.Since(start) > 2*time.Minute {
			log("survey stopped at %s", part[0])
			break
		}
		body, _ := json.Marshal(map[string]any{"data": []any{map[string]any{"options": part, "subjectId": cam.DID}}})
		var res []map[string]any
		if err := c.call(ctx, "POST", "/app/v1.0/lumi/res/query/by/resourceId", string(body), &res); err != nil {
			log("survey from %s: %v", part[0], err)
			continue
		}
		for _, r := range res {
			id, _ := r["resourceId"].(string)
			v := fmt.Sprint(r["value"])
			if id == "" || r["value"] == nil || v == "" {
				continue
			}
			found = append(found, id)
			fields := ""
			for k, x := range r {
				if k != "value" && k != "subjectId" && k != "resourceId" && k != "timeStamp" {
					fields += fmt.Sprintf(" %s=%.40v", k, x)
				}
			}
			if !digits(v) {
				v = fmt.Sprintf("<%d characters>", len(v))
			}
			log("KNOWN %s = %s @ %v%s", id, v, r["timeStamp"], fields)
		}
	}
	log("survey: %d values in %s", len(found), time.Since(start))
	return found
}
