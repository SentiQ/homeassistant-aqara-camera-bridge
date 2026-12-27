package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

var errRecorded = errors.New("done")

// selfTest checks the whole path on any computer in the same network and
// records a few seconds, without Home Assistant.
func selfTest(ctx context.Context, eventsOnly bool) error {
	in := bufio.NewReader(os.Stdin)
	ask := func(q, k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		fmt.Print(q)
		s, _ := in.ReadString('\n')
		if s = strings.TrimSpace(s); s == "" {
			return def
		}
		return s
	}
	email := ask("Aqara-Konto (E-Mail): ", "G4_EMAIL", "")
	pw := os.Getenv("G4_PASSWORD")
	if pw == "" {
		fmt.Print("Passwort (wird nicht angezeigt): ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return err
		}
		pw = string(b)
	}
	region := strings.ToUpper(ask("Region [EU]: ", "G4_REGION", "EU"))

	c, err := newCloud(region, email, pw, "")
	if err != nil {
		return err
	}
	cams, err := c.findCameras(ctx, "", map[string]string{})
	if len(cams) == 0 {
		return err
	}
	fmt.Println("OK  Anmeldung, gefundene Kameras:")
	for _, cam := range cams {
		fmt.Printf("    %s (%s, %s)\n", cam.title(), cam.kind.label, cam.Model)
	}
	if eventsOnly {
		d, err := time.ParseDuration(os.Getenv("AQARA_EVENT_TIME"))
		if err != nil {
			d = 5 * time.Minute
		}
		return eventTest(ctx, c, cams, d)
	}
	// The G4 is known to work, so the test takes the other cameras if any.
	if others := slices.DeleteFunc(slices.Clone(cams), func(c camera) bool { return c.kind.bell }); len(others) > 0 {
		cams = others
	} else {
		fmt.Println("--  Keine andere Kamera in diesem Konto. Ich teste die G4.")
	}
	ip := ""
	if len(cams) == 1 {
		ip = ask("IP der Kamera (leer = automatisch suchen): ", "G4_HUB_IP", "")
	}
	failed := 0
	for _, cam := range cams {
		fmt.Printf("\n%s (%s)\n", cam.title(), cam.kind.label)
		if err := testCamera(ctx, c, cam, ip); err != nil {
			fmt.Printf("FEHLER  %v\n", err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d cameras failed", failed, len(cams))
	}
	return nil
}

func testCamera(ctx context.Context, c *cloud, cam camera, ip string) error {
	name := "aqara-test-" + cam.slug
	lf, err := os.Create(name + ".log")
	if err != nil {
		return err
	}
	defer lf.Close()
	var lm sync.Mutex
	begin := time.Now()
	wireLog = func(s string, a ...any) {
		lm.Lock()
		defer lm.Unlock()
		fmt.Fprintf(lf, "%7d "+s+"\n", append([]any{time.Since(begin).Milliseconds()}, a...)...)
	}
	wireLog("camera %s", cam.Model)

	before := probeEvents(ctx, c, cam)
	fmt.Printf("OK  %d Ereigniswerte lesbar\n", len(before))
	fmt.Println("    Bitte jetzt vor der Kamera bewegen ...")

	h := newHub(c, cam, ip, cam.kind.quality("1080p"), "")
	h.snapAt = time.Now().Add(time.Hour) // no ffmpeg needed
	ch := h.subscribe()
	defer h.unsubscribe(ch)
	f, err := os.Create(name + ".ts")
	if err != nil {
		return err
	}
	defer f.Close()
	var first time.Time
	var size, video, audio int
	var maxGap, lastTS uint64
	live := time.Now()
	err = writeTS(tap(ch, func(fr frame) {
		if !fr.video {
			audio++
			return
		}
		if video++; lastTS != 0 && fr.ts > lastTS {
			maxGap = max(maxGap, fr.ts-lastTS)
		}
		lastTS = fr.ts
		if first.IsZero() {
			first = time.Now()
			w, hh := spsSize(spsOf(fr.data))
			fmt.Printf("OK  Livebild da nach %.1f s, %dx%d\n", first.Sub(live).Seconds(), w, hh)
			fmt.Println("    nehme 15 Sekunden auf ...")
		}
	}), func(b []byte) error {
		size += len(b)
		if _, err := f.Write(b); err != nil {
			return err
		}
		if time.Since(first) > 15*time.Second || ctx.Err() != nil {
			return errRecorded
		}
		return nil
	})
	if err != nil && !errors.Is(err, errRecorded) {
		return err
	}
	if err == nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		return errors.New(h.lastErr)
	}
	fmt.Printf("OK  Aufnahme gespeichert: %s.ts (%.1f MB)\n", name, float64(size)/1e6)
	fmt.Printf("    %d Bilder, längste Lücke %.2f s, %d Tonpakete, Protokoll: %s.log\n", video, float64(maxGap)/1000, audio, name)

	changed := map[string]bool{}
	for n := 0; n < 4 && ctx.Err() == nil; n++ { // the cloud learns of motion with a delay
		for id, v := range probeEvents(ctx, c, cam) {
			if v != before[id] {
				changed[id] = true
			}
		}
		if n < 3 && len(changed) == 0 {
			time.Sleep(3 * time.Second)
		}
	}
	if len(changed) == 0 {
		fmt.Println("--  Keine Bewegung in der Aqara-Cloud angekommen")
		return nil
	}
	var ids []string
	for id := range changed {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	fmt.Printf("OK  Ereignisse erkannt: %s\n", strings.Join(ids, ", "))
	return nil
}

// probeEvents reads everything that might report motion, sound or persons. It
// shows which of these values a camera really has.
func probeEvents(ctx context.Context, c *cloud, cam camera) map[string]string {
	out := map[string]string{}
	note := func(id string, v, t any) {
		if s := stamp(v, t); s != "" {
			out[id] = s
			wireLog("event %s %.80s", id, s)
		}
	}
	for _, p := range []string{traitButton, traitOccupancy, traitHuman, "6.218.20216", "7.217.20214", "8.223.20221", "9.221.20219"} {
		ts, err := c.traits(ctx, cam.DID, p) // one by one, an unknown one may fail the whole call
		if err != nil {
			wireLog("event %s: %v", p, err)
		}
		for _, t := range ts {
			note(t.Path, t.Value, t.Time)
		}
	}
	for _, id := range []string{resMotion, resLinger, resRing, resFace, resCamMotion, "3.22.85", "13.25.85", "13.1.85"} {
		rs, err := c.resources(ctx, cam.DID, id)
		if err != nil {
			wireLog("event %s: %v", id, err)
		}
		for _, r := range rs {
			note(r.ID, r.Value, r.Time)
		}
	}
	as, err := c.attributes(ctx, cam.DID, "detect_human_event", "detect_pets_event", "human_detect_event", "person_detect_event", "mdtrigger", "soundtrigger")
	if err != nil {
		wireLog("event names: %v", err)
	}
	for _, a := range as {
		note(a.Attr, a.Value, a.Time)
	}
	return out
}

func tap(in chan frame, see func(frame)) chan frame {
	out := make(chan frame)
	go func() {
		defer close(out)
		for f := range in {
			see(f)
			out <- f
		}
	}()
	return out
}
