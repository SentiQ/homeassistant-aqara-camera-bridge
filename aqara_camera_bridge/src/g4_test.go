package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testHub(t *testing.T) *hub { return testHubOf(t, "g4") }

func testHubOf(t *testing.T, slug string) *hub {
	c, err := newCloud("EU", "a@b.c", "pw", t.TempDir()+"/s.json")
	if err != nil {
		t.Fatal(err)
	}
	cams, err := c.findCameras(context.Background(), "", map[string]string{})
	if err != nil || len(cams) != 2 {
		t.Fatal(cams, err)
	}
	for _, cam := range cams {
		if cam.slug == slug {
			return newHub(c, cam, "127.0.0.1", qualities["1080p"], t.TempDir()+"/snap.jpg")
		}
	}
	t.Fatal("no", slug)
	return nil
}

func record(t *testing.T, h *hub, d time.Duration) string {
	ch := h.subscribe()
	var out bytes.Buffer
	stop := errors.New("stop")
	var first time.Time
	err := writeTS(ch, func(b []byte) error {
		if first.IsZero() {
			first = time.Now()
		}
		out.Write(b)
		if time.Since(first) > d {
			return stop
		}
		return nil
	})
	if err != stop {
		t.Fatalf("stream ended early: %v %s", err, h.lastErr)
	}
	h.unsubscribe(ch)
	p := t.TempDir() + "/out.ts"
	_ = os.WriteFile(p, out.Bytes(), 0o600)
	return p
}

func decodeErrors(p string) string {
	b, _ := exec.Command("ffmpeg", "-v", "warning", "-i", p, "-f", "null", "-").CombinedOutput()
	return string(b)
}

func TestLiveView(t *testing.T) {
	g := startSim(t, 0)
	h := testHub(t)
	p := record(t, h, 8*time.Second)
	if e := decodeErrors(p); e != "" {
		t.Errorf("decoder complains: %s", e)
	}
	b, _ := exec.Command("ffprobe", "-v", "error", "-count_frames", "-show_entries",
		"stream=codec_name,width,height,nb_read_frames,duration", "-of", "csv", p).CombinedOutput()
	t.Logf("%s", b)
	if !strings.Contains(string(b), "h264,1920,1080") || !strings.Contains(string(b), "aac") {
		t.Error("wrong tracks")
	}
	if len(h.snapshot()) == 0 {
		t.Error("no snapshot")
	}
	time.Sleep(lingerTime + time.Second)
	if g.active.Load() != 0 {
		t.Error("the doorbell is still busy although nobody watches")
	}
}

func TestSharedSessionAndInstantJoin(t *testing.T) {
	g := startSim(t, 0)
	h := testHub(t)
	a := h.subscribe()
	go func() {
		for range a {
		}
	}()
	time.Sleep(4 * time.Second)
	b := h.subscribe()
	if f := <-b; spsOf(f.data) == nil {
		t.Error("second viewer does not start with a key frame")
	}
	h.unsubscribe(a)
	h.unsubscribe(b)
	c := h.subscribe() // back within the linger time
	<-c
	h.unsubscribe(c)
	if n := g.sessions.Load(); n != 1 {
		t.Errorf("%d sessions", n)
	}
}

func TestPacketLossNeverShowsBrokenFrames(t *testing.T) {
	startSim(t, 400)
	p := record(t, testHub(t), 10*time.Second)
	if e := decodeErrors(p); strings.Contains(e, "error") || strings.Contains(e, "concealing") {
		t.Error(e)
	}
}

func TestRejectedLoginAndExpiredToken(t *testing.T) {
	g := startSim(t, 0)
	h := testHub(t)
	g.badAuth.Store(true)
	for range h.subscribe() {
	}
	if !strings.Contains(h.lastErr, "rejected") {
		t.Error(h.lastErr)
	}
	g.badAuth.Store(false)
	g.expire.Store(true)
	h.cloud.nextLogin = time.Time{}
	if _, err := readEvents(context.Background(), h.cloud, camera{device{DID: simDID}, kinds[0], "g4"}); err != nil || g.logins.Load() != 2 {
		t.Error(err, g.logins.Load())
	}
}

type countSink struct {
	rings, motions int
	faces          []string
}

func (c *countSink) ring()                { c.rings++ }
func (c *countSink) motion()              { c.motions++ }
func (c *countSink) face(p string)        { c.faces = append(c.faces, p) }
func (c *countSink) status(*bool, string) {}
func (c *countSink) online(bool)          {}

func TestEvents(t *testing.T) {
	s := &countSink{}
	w := &watcher{sink: s, kind: kinds[0]}
	now := time.Now()
	step := func(d time.Duration, v map[string]string) { now = now.Add(d); w.update(now, v) }
	step(0, map[string]string{traitButton: "1@1", resPIR: "a"})
	step(5*time.Second, map[string]string{traitButton: "1@1", resPIR: "a"})
	if s.rings+s.motions != 0 {
		t.Fatal("old events fired")
	}
	step(5*time.Second, map[string]string{traitButton: "1@2", resPIR: "a"})
	step(5*time.Second, map[string]string{traitButton: "1@2", resRing: "x", resPIR: "b"})
	if s.rings != 1 || s.motions != 1 {
		t.Fatal(s)
	}
	step(5*time.Minute, map[string]string{traitButton: "1@3"})
	if s.rings != 1 {
		t.Fatal("event from an outage fired late")
	}
	step(5*time.Second, map[string]string{traitButton: "1@4"})
	if s.rings != 2 {
		t.Fatal(s)
	}
}

func TestFaces(t *testing.T) {
	const anna, ben = "912345678901234567", "42"
	for _, c := range []struct {
		name  string
		polls []string // value|previous value, one per poll
		want  string
	}{
		{"person stays", []string{"|", anna + "|"}, anna},
		{"replaced by 0 before the poll", []string{"|", "|" + anna}, anna},
		{"replaced by 0 after the poll", []string{"|", anna + "|", "|" + anna}, anna},
		{"unknown", []string{"|", "|"}, "?"},
		{"other person between two polls", []string{"|", anna + "|", "|" + ben}, anna + " " + ben},
	} {
		s := &countSink{}
		w := &watcher{sink: s, kind: kinds[0]}
		now := time.Now()
		for i, p := range c.polls {
			now = now.Add(5 * time.Second)
			w.update(now, map[string]string{resFace: fmt.Sprint("x@", i), faceDetail: p})
		}
		if got := strings.Join(s.faces, " "); got != strings.ReplaceAll(c.want, "?", "") || len(s.faces) == 0 {
			t.Errorf("%s: %q, want %q", c.name, s.faces, c.want)
		}
	}
	if s := personOf(json.Number(anna)); s != anna {
		t.Error(s)
	}
	if m := parseFaces([]string{" 42 = Ben Beispiel", "nonsense"}); len(m) != 1 || m["42"] != "Ben Beispiel" {
		t.Error(m)
	}
}

// One of the two sources fails alone at the start: what it reports later is old.
func TestEventsAfterOneSourceFailed(t *testing.T) {
	s := &countSink{}
	w := &watcher{sink: s, kind: kinds[1]}
	now := time.Now()
	step := func(want int, v map[string]string) {
		t.Helper()
		now = now.Add(5 * time.Second)
		if w.update(now, v); s.motions != want {
			t.Fatal(s.motions, "motions, want", want)
		}
	}
	step(0, map[string]string{resCamMotion: "old"})
	step(0, map[string]string{resCamMotion: "old", traitOccupancy: "1@1", traitHuman: ""})
	step(1, map[string]string{resCamMotion: "old", traitOccupancy: "1@2", traitHuman: ""})
	step(2, map[string]string{resCamMotion: "old", traitOccupancy: "1@2", traitHuman: "x@3"}) // first one ever
}

func TestSwitchedOffDetections(t *testing.T) {
	g := startSim(t, 0)
	h := testHub(t)
	var out strings.Builder
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	off := map[string]bool{}
	cam := camera{device{DID: simDID2, Name: "Room"}, kinds[1], "g2hpro"}
	check := func(want string) {
		t.Helper()
		out.Reset()
		checkSwitches(t.Context(), h.cloud, cam, off)
		if s := out.String(); want == "" && s != "" || !strings.Contains(s, want) {
			t.Errorf("log %q, want %q", s, want)
		}
	}
	check("") // the camera does not know the switch
	g.second.motionSwitch.Store("0")
	check("motion detection is switched off")
	check("")
	g.second.motionSwitch.Store("1")
	check("switched on now")
	check("")
}

func TestLanguage(t *testing.T) {
	answer := "de-CH"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if answer == "" { // Home Assistant is still starting
			w.WriteHeader(502)
			return
		}
		_, _ = fmt.Fprintf(w, `{"language":%q}`, answer)
	}))
	defer srv.Close()
	path := t.TempDir() + "/language"
	l := &language{fixed: "auto", ha: &haClient{api: srv.URL}, path: path}
	for _, s := range []struct{ answer, want string }{{"", "en"}, {"de-CH", "de"}, {"", "de"}, {"fr", "en"}, {"", "en"}} {
		answer = s.answer
		if got := l.get(t.Context()); got != s.want {
			t.Errorf("%q: %s, want %s", s.answer, got, s.want)
		}
	}
	l.fixed = "de"
	name, id := labelOf("klingel", l.get(t.Context()))
	if name != "Klingel" || id != "klingel" {
		t.Error(name, id)
	}
	if name, id = labelOf("klingel", "en"); name != "Doorbell" || id != "doorbell" {
		t.Error(name, id)
	}
}

func TestDamagedNames(t *testing.T) {
	path := t.TempDir() + "/cameras.json"
	saveNames(path, map[string]string{"a": "g4"})
	if n := loadNames(path); n["a"] != "g4" {
		t.Error(n)
	}
	_ = os.WriteFile(path, []byte(`{"a":"g`), 0o600)
	if n := loadNames(path); n == nil || len(n) != 0 {
		t.Error(n)
	}
}

// The broker shows up after the app: it must be found without a restart.
func TestLateBroker(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if asked.Add(1) < 3 {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"result":"error","message":"Service not enabled"}`))
			return
		}
		_, port, _ := net.SplitHostPort(l.Addr().String())
		_, _ = fmt.Fprintf(w, `{"result":"ok","data":{"host":"127.0.0.1","port":%s}}`, port)
	}))
	defer srv.Close()
	t.Setenv("SUPERVISOR_TOKEN", "x")
	t.Setenv("G4_SUPERVISOR_URL", srv.URL)
	old := brokerRetry
	brokerRetry = 50 * time.Millisecond
	defer func() { brokerRetry = old }()
	p := newPublisher(camera{device{DID: simDID}, kinds[0], "g4"}, &hub{name: "x"}, 0)
	p.retain("cloud", onOff(true)) // collected, nothing to send it to
	p.motion()
	connectBroker(t.Context(), options{}, []*publisher{p})
	defer p.stop()
	_ = l.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
	c, err := l.Accept()
	if err != nil {
		t.Fatal("no connection to the broker:", err)
	}
	_ = c.Close()
	if asked.Load() != 3 {
		t.Error(asked.Load(), "requests")
	}
}

// Stopping the app says goodbye to the camera and accepts no new viewer.
func TestCloseEndsSession(t *testing.T) {
	g := startSim(t, 0)
	h := testHub(t)
	ch := h.subscribe()
	<-ch
	closeHubs(map[string]*hub{"g4": h})
	time.Sleep(200 * time.Millisecond)
	if h.running() || g.stops.Load() != 1 {
		t.Error("session still open", g.stops.Load())
	}
	for range ch {
	}
	if _, ok := <-h.subscribe(); ok {
		t.Error("new viewer after the end")
	}
}

// The first viewer gives up while the connection is being made, the next one
// joins at that moment and must get a picture.
func TestViewerAfterCancelledSetup(t *testing.T) {
	startSim(t, 0)
	h := testHub(t)
	a := h.subscribe()
	h.mu.Lock()
	h.cancel()
	h.mu.Unlock()
	h.unsubscribe(a)
	b := h.subscribe()
	if _, ok := <-b; !ok {
		t.Error("dropped")
	}
	h.unsubscribe(b)
}

func TestFrozenPictureWithSound(t *testing.T) {
	g := startSim(t, 0)
	g.frozen.Store(1)
	ch := testHub(t).subscribe()
	last := time.Time{}
	var longest time.Duration
	for end := time.Now().Add(9 * time.Second); time.Now().Before(end); {
		f, ok := <-ch
		if !ok {
			t.Fatal("stream ended")
		}
		if f.video {
			if !last.IsZero() {
				longest = max(longest, time.Since(last))
			}
			last = time.Now()
		}
	}
	t.Logf("longest pause %s", longest)
	if g.frozen.Load() != 0 || longest < videoPause || longest > videoPause+time.Second {
		t.Error("no recovery")
	}
}

func TestSPS(t *testing.T) {
	for _, s := range []string{"1920x1080", "1280x720", "640x360"} {
		b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s="+s, "-frames:v", "1", "-pix_fmt", "yuv420p", "-c:v", "libx264", "-f", "h264", "-").Output()
		if err != nil {
			t.Fatal(err)
		}
		w, h := spsSize(spsOf(b))
		if got := fmt.Sprintf("%dx%d", w, h); got != s {
			t.Errorf("%s != %s", got, s)
		}
	}
}

// TestSelfTest runs the check for the user's computer, with automatic search.
func TestSelfTest(t *testing.T) {
	startSim(t, 0)
	t.Chdir(t.TempDir())
	for k, v := range map[string]string{"G4_EMAIL": "a@b.c", "G4_PASSWORD": "pw", "G4_REGION": "EU"} {
		t.Setenv(k, v)
	}
	null, _ := os.Open(os.DevNull)
	defer null.Close()
	old := os.Stdin
	os.Stdin = null
	defer func() { os.Stdin = old }()
	if err := selfTest(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e := decodeErrors("aqara-test-g2hpro.ts"); e != "" {
		t.Error(e)
	}
}

func TestHandshakeVariants(t *testing.T) {
	g := startSim(t, 0)
	g.split.Store(true)
	g.lossy.Store(true)
	record(t, testHub(t), 3*time.Second)
}

// Lost datagrams that the chime repeats must not cost a single picture, and
// a doorbell without sound still gives a steady audio track.
func TestRepeatedDatagramsAndNoSound(t *testing.T) {
	g := startSim(t, 300)
	g.repeat.Store(true)
	g.mute.Store(true)
	p := record(t, testHub(t), 8*time.Second)
	if e := decodeErrors(p); e != "" {
		t.Errorf("decoder complains: %s", e)
	}
	for _, s := range []string{"v", "a"} {
		b, _ := exec.Command("ffprobe", "-v", "error", "-select_streams", s, "-show_entries", "packet=pts_time", "-of", "csv=p=0", p).Output()
		last, n := 0.0, 0
		for _, l := range strings.Fields(string(b)) {
			v, err := strconv.ParseFloat(strings.Trim(l, ","), 64)
			if err != nil {
				t.Fatal(l, err)
			}
			if n > 0 && v-last > 0.3 {
				t.Errorf("%s: gap of %.2f s at %.2f", s, v-last, v)
			}
			last = v
			n++
		}
		t.Logf("%s: %d packets, last at %.2f s", s, n, last)
		if n < 50 {
			t.Errorf("%s: only %d packets", s, n)
		}
	}
}

func TestAcknowledgements(t *testing.T) {
	g := startSim(t, 0)
	record(t, testHub(t), 5*time.Second)
	acked := 0
	g.acked.Range(func(any, any) bool { acked++; return true })
	sent, pkts := int(g.sent.Load()), int(g.ackPkts.Load())
	t.Logf("%d datagrams, %d acknowledged in %d packets", sent, acked, pkts)
	if acked < sent*98/100 || pkts > sent/2 {
		t.Error("acknowledgements missing or not combined")
	}
}

func TestStallAsksForKeyFrame(t *testing.T) {
	g := startSim(t, 0)
	g.stall.Store(true)
	ch := testHub(t).subscribe()
	var last time.Time
	var longest time.Duration
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); {
		f, ok := <-ch
		if !ok {
			t.Fatal("stream ended")
		}
		if f.video {
			if !last.IsZero() {
				longest = max(longest, time.Since(last))
			}
			last = time.Now()
		}
	}
	t.Logf("longest pause %s", longest)
	if g.stall.Load() || longest > time.Second || longest < pauseLimit {
		t.Error("no quick recovery")
	}
}

// Both cameras at the same time: each gets its own session and picture.
func TestTwoCameras(t *testing.T) {
	g := startSim(t, 0)
	a, b := testHub(t), testHubOf(t, "g2hpro")
	other := a.subscribe()
	go func() {
		for range other {
		}
	}()
	p := record(t, b, 5*time.Second)
	a.unsubscribe(other)
	if e := decodeErrors(p); e != "" {
		t.Error(e)
	}
	if g.sessions.Load() != 1 || g.second.sessions.Load() != 1 {
		t.Error("sessions", g.sessions.Load(), g.second.sessions.Load())
	}
}

func TestG2HEvents(t *testing.T) {
	g := startSim(t, 0)
	h := testHub(t)
	s := &countSink{}
	cam := camera{device{DID: simDID2}, kinds[1], "g2hpro"}
	w := &watcher{sink: s, kind: cam.kind}
	step := func(want int, what string) {
		t.Helper()
		v, err := readEvents(context.Background(), h.cloud, cam)
		if err != nil {
			t.Fatal(err)
		}
		if w.update(time.Now(), v); s.motions != want {
			t.Fatalf("%s: %d motions, want %d", what, s.motions, want)
		}
	}
	step(0, "start")
	g.second.occupied.Store(true)
	step(1, "motion begins")
	step(1, "motion lasts")
	g.second.occupied.Store(false)
	step(1, "motion ends")
	g.second.occupied.Store(true)
	step(2, "motion again")
	g.second.humanAt.Store(5)
	step(3, "person")
	g.second.noTraits.Store(true)
	step(3, "traits refused, resources still work")
}

func TestExperimentalModels(t *testing.T) {
	in := []device{{"1", "", "lumi.camera.gwpgl1"}, {"2", "", "lumi.camera.acn006"}, {"3", "", "lumi.camera.agl004"},
		{"4", "", "lumi.camera.gwag03"}, {"5", "", "lumi.camera.agl001"}, {"6", "", "lumi.camera.agl006"}}
	var got []string
	for _, c := range pickCameras(in, "", map[string]string{}) {
		got = append(got, fmt.Sprintf("%s=%s/%d", c.slug, c.DID, c.kind.quality("720p").channel))
	}
	if s := strings.Join(got, " "); s != "g2hpro=5/1 g3=1/1 e1=2/1 g5pro=3/0 g2h=4/1" {
		t.Error(s)
	}
	seen := map[string]bool{}
	for _, k := range kinds {
		for _, id := range append([]string{k.id, k.node, k.topic}, k.models...) {
			if seen[id] {
				t.Error("used twice:", id)
			}
			seen[id] = true
		}
	}
}

func TestCameraNames(t *testing.T) {
	in := []device{{"c", "", "lumi.camera.agl001"}, {"b", "", "lumi.camera.agl002"}, {"a", "", "lumi.camera.agl001"}, {"d", "", "lumi.plug"}}
	names := map[string]string{}
	var got []string
	for _, c := range pickCameras(in, "", names) {
		got = append(got, c.slug+"="+c.DID)
	}
	if s := strings.Join(got, " "); s != "g4=b g2hpro=a g2hpro_2=c" {
		t.Error(s)
	}
	path := t.TempDir() + "/cameras.json"
	saveNames(path, names)
	in = append(in[:2:2], device{"0", "", "lumi.camera.agl001"}) // "a" is gone, "0" is new
	got = nil
	for _, c := range pickCameras(in, "", loadNames(path)) {
		got = append(got, c.slug+"="+c.DID)
	}
	if s := strings.Join(got, " "); s != "g4=b g2hpro_3=0 g2hpro_2=c" {
		t.Error("names changed:", s)
	}
}
