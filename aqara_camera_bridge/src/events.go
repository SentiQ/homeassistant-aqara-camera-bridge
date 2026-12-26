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

// watcher turns polled values into events. The first poll and the first poll
// after a longer outage only set the baseline, so old events never fire.
type watcher struct {
	seen     map[string]string
	lastPoll time.Time
	lastRing time.Time
	sink     eventSink
	kind     *kind
}

const (
	maxPollGap    = 90 * time.Second
	ringDebounce  = 8 * time.Second // one press shows up in two values
	statusEvery   = 10 * time.Minute
	maxPollPeriod = 2 * time.Minute
)

func (w *watcher) update(now time.Time, values map[string]string) {
	baseline := w.seen == nil || now.Sub(w.lastPoll) > maxPollGap
	if baseline {
		w.seen = map[string]string{}
	}
	w.lastPoll = now
	fired := map[string]bool{}
	for id, v := range values {
		old, known := w.seen[id]
		w.seen[id] = v
		if !baseline && v != "" && v != old {
			if debug {
				logf("event %s: known=%v", id, known)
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
	did := cam.DID
	wait, failed := every, 0
	var nextStatus time.Time
	first := true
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
				readStatus(ctx, c, did, sink)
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

func readEvents(ctx context.Context, c *cloud, cam camera) (map[string]string, error) {
	out := map[string]string{}
	ts, err := c.traits(ctx, cam.DID, cam.kind.traits...)
	var ce *cloudError
	if err != nil && (cam.kind.bell || !errors.As(err, &ce)) {
		return nil, err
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
	for _, r := range rs {
		out[r.ID] = stamp(r.Value, r.Time)
	}
	return out, nil
}

func readStatus(ctx context.Context, c *cloud, did string, sink eventSink) {
	ts, err := c.traits(ctx, did, traitLowBatt, traitWifiRSSI)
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
