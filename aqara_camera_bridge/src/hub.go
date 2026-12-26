package main

// hub shares one camera session between all viewers. The camera is only
// contacted while somebody watches, which protects battery, Wi-Fi and HKSV.

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"sync"
	"time"
)

type hub struct {
	cloud      *cloud
	did, hubIP string
	name       string // for the log
	quality    quality
	snapPath   string
	onActive   func(bool)
	onSnapshot func([]byte)

	mu      sync.Mutex
	subs    map[chan frame]bool
	cancel  context.CancelFunc // set while a session runs
	idle    *time.Timer
	closed  bool    // the app is stopping
	gop     []frame // since the last key frame, for instant start
	lastErr string
	base    *p2pCreds
	knownIP string

	snapMu   sync.Mutex
	snap     []byte
	snapAt   time.Time
	snapBusy bool
}

const (
	lingerTime    = 5 * time.Second
	snapshotEvery = 10 * time.Second
)

func newHub(c *cloud, cam camera, hubIP string, q quality, snapPath string) *hub {
	h := &hub{cloud: c, did: cam.DID, name: cam.title(), hubIP: hubIP, quality: q, snapPath: snapPath,
		subs: map[chan frame]bool{}, onActive: func(bool) {}, onSnapshot: func([]byte) {}}
	if b, err := os.ReadFile(snapPath); err == nil && len(b) > 0 {
		h.snap = b
	}
	return h
}

// subscribe joins the live view. The channel is closed when the session ends.
func (h *hub) subscribe() chan frame {
	h.mu.Lock()
	defer h.mu.Unlock()
	ch := make(chan frame, len(h.gop)+600)
	for _, f := range h.gop {
		ch <- f
	}
	if h.idle != nil {
		h.idle.Stop()
		h.idle = nil
	}
	if h.closed {
		close(ch)
		return ch
	}
	h.subs[ch] = true
	if h.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		h.cancel = cancel
		go h.run(ctx)
	}
	return ch
}

func (h *hub) unsubscribe(ch chan frame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.subs[ch] {
		return
	}
	delete(h.subs, ch)
	close(ch) // nobody else sends or closes once it is out of subs
	if len(h.subs) == 0 && h.cancel != nil {
		cancel := h.cancel
		var t *time.Timer
		t = time.AfterFunc(lingerTime, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.idle == t && len(h.subs) == 0 {
				cancel()
			}
		})
		h.idle = t
	}
}

// close ends a running session for good, running tells when it is over.
func (h *hub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.cancel != nil {
		h.cancel()
	}
}

func (h *hub) running() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cancel != nil
}

func (h *hub) logf(format string, a ...any) { logf("%s: "+format, append([]any{h.name}, a...)...) }

func (h *hub) run(ctx context.Context) {
	h.onActive(true)
	started := time.Now()
	err := h.session(ctx, func() { h.logf("live view started after %.1f s", time.Since(started).Seconds()) })
	if ctx.Err() != nil {
		err = nil // ended on purpose, also while still connecting
	}
	h.mu.Lock()
	h.cancel()
	h.cancel, h.gop, h.idle = nil, nil, nil
	h.lastErr = ""
	if err != nil {
		h.lastErr = err.Error()
	} else if len(h.subs) > 0 && !h.closed { // somebody joined while the session was closing
		ctx, cancel := context.WithCancel(context.Background())
		h.cancel = cancel
		h.mu.Unlock()
		h.run(ctx)
		return
	}
	for ch := range h.subs {
		close(ch)
		delete(h.subs, ch)
	}
	h.mu.Unlock()
	if err != nil {
		h.logf("live view failed: %v", err)
	} else {
		h.logf("live view stopped")
	}
	h.onActive(false)
}

func (h *hub) creds(ctx context.Context) (*p2pCreds, error) {
	h.mu.Lock()
	base := h.base
	h.mu.Unlock()
	if base == nil {
		var err error
		if base, err = h.cloud.p2pInfo(ctx, h.did); err != nil {
			return nil, err
		}
		h.mu.Lock()
		h.base = base
		h.mu.Unlock()
	}
	return h.cloud.p2pSign(ctx, h.did, base)
}

func (h *hub) session(ctx context.Context, onLive func()) error {
	setup, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	cr, err := h.creds(setup)
	if err != nil {
		return err
	}
	ip := h.hubIP
	if ip == "" {
		h.mu.Lock()
		ip = h.knownIP
		h.mu.Unlock()
	}
	s, err := connect(setup, cr, ip)
	if s != nil {
		s.name = h.name
	}
	if err != nil {
		h.mu.Lock()
		h.base, h.knownIP = nil, "" // fetch and search again next time
		h.mu.Unlock()
		return err
	}
	defer s.close()
	h.mu.Lock()
	if h.knownIP != s.peer.Addr().String() {
		h.knownIP = s.peer.Addr().String()
		h.logf("found at %s", h.knownIP)
	}
	h.mu.Unlock()

	live := false
	return s.stream(ctx, cr.mediaKey, h.quality, func(f frame) {
		if !live {
			live = true
			onLive()
		}
		h.publish(f)
	})
}

func (h *hub) publish(f frame) {
	key := f.video && spsOf(f.data) != nil
	h.mu.Lock()
	if key {
		h.gop = h.gop[:0:0]
	}
	if len(h.gop) < 2000 && (key || len(h.gop) > 0) {
		h.gop = append(h.gop, f)
	}
	for ch := range h.subs {
		select {
		case ch <- f:
		default: // viewer hangs, drop it instead of growing without limit
			close(ch)
			delete(h.subs, ch)
		}
	}
	h.mu.Unlock()
	if key {
		h.takeSnapshot(f.data)
	}
}

func (h *hub) takeSnapshot(au []byte) {
	h.snapMu.Lock()
	defer h.snapMu.Unlock()
	if h.snapBusy || time.Since(h.snapAt) < snapshotEvery {
		return
	}
	h.snapBusy, h.snapAt = true, time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-f", "h264", "-i", "pipe:0",
			"-frames:v", "1", "-q:v", "4", "-f", "mjpeg", "pipe:1")
		cmd.Stdin = bytes.NewReader(au)
		jpg, err := cmd.Output()
		ok := err == nil && len(jpg) > 0
		h.snapMu.Lock()
		h.snapBusy = false
		if ok {
			h.snap = jpg
		}
		h.snapMu.Unlock()
		if !ok {
			h.logf("snapshot failed: %v", err)
			return
		}
		if h.snapPath != "" {
			tmp := h.snapPath + ".tmp"
			if os.WriteFile(tmp, jpg, 0o600) == nil {
				_ = os.Rename(tmp, h.snapPath)
			}
		}
		h.onSnapshot(jpg)
	}()
}

func (h *hub) snapshot() []byte {
	h.snapMu.Lock()
	defer h.snapMu.Unlock()
	return h.snap
}

// warmUp opens the live view for a while, so that the picture is there at once
// when somebody reacts to the bell, and so that the snapshot is current.
func (h *hub) warmUp(d time.Duration) {
	h.snapMu.Lock()
	h.snapAt = time.Time{}
	h.snapMu.Unlock()
	ch := h.subscribe()
	end := time.After(d)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-end:
			h.unsubscribe(ch)
			return
		}
	}
}

// clock maps camera time to a steady 90 kHz time line.
type clock struct {
	set    bool
	offset int64
	start  time.Time
	last   map[bool]int64
}

func (c *clock) pts(f frame, now time.Time) uint64 {
	if c.start.IsZero() {
		c.start, c.last = now, map[bool]int64{}
	}
	wall := now.Sub(c.start).Milliseconds() + 1000
	ms := wall
	if f.ts != 0 {
		if d := int64(f.ts) + c.offset - wall; !c.set || d > 15000 || d < -15000 {
			c.offset, c.set = wall-int64(f.ts), true
		}
		ms = int64(f.ts) + c.offset
	}
	if ms <= c.last[f.video] {
		ms = c.last[f.video] + 1
	}
	c.last[f.video] = ms
	return uint64(ms) * 90
}

// silence is one AAC frame (16 kHz, mono, 64 ms) without sound.
var silence = []byte{0xff, 0xf1, 0x60, 0x40, 0x01, 0x7f, 0xfc, 0x01, 0x18, 0x20, 0x07}

const silenceTicks = 1024 * 90000 / 16000

// writeTS copies a live view as MPEG-TS until the viewer or the session ends.
// Players need all tracks up front and steady audio, but the doorbell may send
// sound late or not at all. Silence fills in until there is real sound.
func writeTS(ch chan frame, write func([]byte) error) error {
	var (
		m     = &tsMuxer{audio: true}
		ck    clock
		open  bool
		sound bool   // the doorbell sent sound
		next  uint64 // time from which more audio is needed
	)
	for f := range ch {
		if !open && !f.video {
			continue
		}
		pts := ck.pts(f, time.Now())
		if !f.video {
			if pts+silenceTicks/2 < next {
				continue // covered by silence already
			}
			sound, next = true, pts+silenceTicks
			if err := write(m.write(f, pts, false)); err != nil {
				return err
			}
			continue
		}
		var out []byte
		key := spsOf(f.data) != nil
		if key {
			out = m.tables()
		}
		if !open {
			open, next = true, pts
		}
		out = append(out, m.write(f, pts, key)...)
		if !sound || pts > next+90000 {
			for ; next <= pts; next += silenceTicks {
				out = append(out, m.write(frame{data: silence}, next, false)...)
			}
		}
		if err := write(out); err != nil {
			return err
		}
	}
	return nil
}
