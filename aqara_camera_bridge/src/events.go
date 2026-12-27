package main

// Doorbell events. Aqara offers no local push for the G4 without a hub with
// "LAN Control", so the bridge asks the cloud every few seconds.

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	traitButton   = "2.170.32928" // Doorbell.ButtonEvent
	traitLowBatt  = "1.147.32969"
	traitWifiRSSI = "1.171.20119"

	resMotion = "13.9.85"
	resLinger = "13.10.85" // somebody stays at the door
	resRing   = "13.12.85" // bell_ring in the Aqara Open API
	resFace   = "13.95.85"

	resPIRRecord = "4.86.85" // G4: without it the doorbell reports no motion
	resMotionOn  = "14.70.85"
	resFaceOn    = "14.75.85"

	// G2H Pro
	traitOccupancy = "5.160.33000" // OccupancySensing, a state
	traitHuman     = "3.216.20215" // HumanRecognitionReport
	resCamMotion   = "3.21.85"     // mdtrigger
)

type eventSink interface {
	ring()
	motion()
	face()
	status(lowBattery *bool, rssi string)
	online(bool)
}

// watcher turns polled values into events. The first value of an id and the
// first one after a longer outage only set the baseline, so old events never
// fire. This is tracked per id, because one of the two sources can fail alone.
type watcher struct {
	seen     map[string]seenValue
	lastRing time.Time
	sink     eventSink
	kind     *kind
}

type seenValue struct {
	v  string
	at time.Time
}

const (
	maxPollGap    = 90 * time.Second
	ringDebounce  = 8 * time.Second // one press shows up in two values
	statusEvery   = 10 * time.Minute
	maxPollPeriod = 2 * time.Minute
)

func (w *watcher) update(now time.Time, values map[string]string) {
	if w.seen == nil {
		w.seen = map[string]seenValue{}
	}
	fired := map[string]bool{}
	for id, v := range values {
		old, known := w.seen[id]
		w.seen[id] = seenValue{v, now}
		if known && now.Sub(old.at) <= maxPollGap && v != "" && v != old.v {
			if debug {
				logf("event %s", id)
			}
			fired[id] = true
		}
	}
	if (fired[traitButton] || fired[resRing]) && now.Sub(w.lastRing) > ringDebounce {
		w.lastRing = now
		w.sink.ring()
	}
	for _, id := range w.kind.motion {
		if fired[id] {
			w.sink.motion()
			break
		}
	}
	if fired[resFace] {
		w.sink.face()
	}
}

// stamp combines value and time, so that a repeated equal value still counts.
func stamp(value, t any) string {
	if value == nil && t == nil {
		return ""
	}
	v := fmt.Sprint(value)
	if t == nil && (v == "" || v == "0") {
		return ""
	}
	return fmt.Sprint(v, "@", t)
}

func pollEvents(ctx context.Context, c *cloud, cam camera, every time.Duration, sink eventSink) {
	w := &watcher{sink: sink, kind: cam.kind}
	wait, failed := every, 0
	var nextStatus time.Time
	first := true
	off := map[string]bool{}
	for {
		values, err := readEvents(ctx, c, cam)
		if err == nil {
			if failed > 0 {
				logf("%s: events readable again", cam.title())
			}
			if first || failed >= 3 {
				sink.online(true)
			}
			first, failed, wait = false, 0, every
			w.update(time.Now(), values)
			if time.Now().After(nextStatus) {
				nextStatus = time.Now().Add(statusEvery)
				readStatus(ctx, c, cam, sink)
				checkSwitches(ctx, c, cam, off)
			}
		} else if ctx.Err() == nil {
			if failed++; failed == 1 {
				logf("%s: reading events failed: %v", cam.title(), err)
			}
			if failed == 3 || first {
				first = false
				failed = max(failed, 3)
				sink.online(false)
			}
			wait = min(wait*2, maxPollPeriod)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// readEvents returns the stamped values by id. An id without a value is empty,
// an id whose source could not be read is missing.
func readEvents(ctx context.Context, c *cloud, cam camera) (map[string]string, error) {
	out := map[string]string{}
	ts, err := c.traits(ctx, cam.DID, cam.kind.traits...)
	var ce *cloudError
	if err != nil && (cam.kind.bell || !errors.As(err, &ce)) {
		return nil, err
	}
	if err == nil {
		for _, id := range cam.kind.traits {
			out[id] = ""
		}
	}
	for _, t := range ts {
		switch {
		case t.Path == traitOccupancy:
			out[t.Path] = "" // only the start counts
			if v := fmt.Sprint(t.Value); v == "1" || v == "true" {
				out[t.Path] = stamp(v, t.Time)
			}
		case t.Time != nil:
			out[t.Path] = stamp(t.Value, t.Time)
		}
	}
	// One of the two sources is enough for a camera whose firmware lacks the other.
	rs, err2 := c.resources(ctx, cam.DID, cam.kind.resources...)
	if err2 != nil && (cam.kind.bell || err != nil || !errors.As(err2, &ce)) {
		return nil, err2
	}
	if err2 == nil {
		for _, id := range cam.kind.resources {
			out[id] = ""
		}
	}
	for _, r := range rs {
		out[r.ID] = stamp(r.Value, r.Time)
	}
	return out, nil
}

// checkSwitches tells in the log when a detection is switched off in the Aqara
// app. The camera then reports nothing, which looks like a fault of this app.
func checkSwitches(ctx context.Context, c *cloud, cam camera, off map[string]bool) {
	names := map[string]string{resMotionOn: "motion detection"}
	if cam.kind.bell {
		names = map[string]string{resPIRRecord: "recording of lingering persons", resFaceOn: "face recognition"}
	}
	for id, name := range names {
		rs, err := c.resources(ctx, cam.DID, id)
		if err != nil {
			continue
		}
		for _, r := range rs {
			now := r.ID == id && fmt.Sprint(r.Value) == "0"
			if now && !off[id] {
				logf("%s: %s is switched off in the Aqara app, so Home Assistant gets no such events", cam.title(), name)
			} else if !now && off[id] {
				logf("%s: %s is switched on now", cam.title(), name)
			}
			off[id] = now
		}
	}
}

func readStatus(ctx context.Context, c *cloud, cam camera, sink eventSink) {
	ids := []string{traitWifiRSSI}
	if cam.kind.bell { // an id the camera lacks may fail the whole call
		ids = append(ids, traitLowBatt)
	}
	ts, err := c.traits(ctx, cam.DID, ids...)
	if err != nil {
		return
	}
	var low *bool
	var rssi string
	for _, t := range ts {
		if t.Value == nil {
			continue
		}
		v := fmt.Sprint(t.Value)
		switch t.Path {
		case traitLowBatt:
			b := v == "1" || v == "true"
			low = &b
		case traitWifiRSSI:
			rssi = v
		}
	}
	sink.status(low, rssi)
}
