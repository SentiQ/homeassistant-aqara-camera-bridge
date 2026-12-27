// aqara-g4 brings the Aqara Doorbell G4, the Camera Hub G2H Pro and others into Home
// Assistant next to Apple Home. It uses the local protocol of the Aqara app, not HomeKit.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed placeholder.jpg
var placeholder []byte

var debug bool

func logf(format string, a ...any) { log.Printf(format, a...) }

type options struct {
	Email        string `json:"email"`
	Password     string `json:"password"`
	Region       string `json:"region"`
	HubIP        string `json:"hub_ip"`
	DeviceID     string `json:"device_id"`
	G2HIP        string `json:"g2h_ip"`
	G2HQuality   string `json:"g2h_quality"`
	Quality      string `json:"quality"`
	PollSeconds  int    `json:"poll_seconds"`
	RingSeconds  int    `json:"ring_live_seconds"`
	RTSPPassword string `json:"rtsp_password"`
	MQTTURL      string `json:"mqtt_url"`
	MQTTUser     string `json:"mqtt_user"`
	MQTTPassword string `json:"mqtt_password"`
	CreateCams   bool   `json:"create_cameras"`
	Language     string `json:"language"`
	Debug        bool   `json:"debug"`
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

var (
	httpAddr = env("G4_HTTP_ADDR", "127.0.0.1:8565")
	rtspPort = env("G4_RTSP_PORT", "8564")
	dataDir  = env("G4_DATA_DIR", "/data")
)

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if n, err := strconv.ParseUint(os.Getenv("G4_LAN_PORT"), 10, 16); err == nil {
		lanPort = uint16(n) // tests
	}
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(ctx)
	case "pipe":
		err = pipe(ctx, os.Args[2:])
	case "test":
		err = selfTest(ctx, false)
	case "events":
		err = selfTest(ctx, true)
	case "":
		if strings.HasPrefix(filepath.Base(os.Args[0]), "aqara-events") {
			err = selfTest(ctx, true)
			break
		}
		if strings.HasPrefix(filepath.Base(os.Args[0]), "g4-test") || strings.HasPrefix(filepath.Base(os.Args[0]), "aqara-test") {
			err = selfTest(ctx, false)
			break
		}
		fallthrough
	default:
		err = errors.New("usage: aqara-g4 serve | test")
	}
	if err != nil {
		logf("error: %v", err)
		os.Exit(1)
	}
}

func loadOptions() (options, error) {
	o := options{Region: "EU", Quality: "1080p", G2HQuality: "1080p", PollSeconds: 5, RingSeconds: 30, CreateCams: true}
	b, err := os.ReadFile(filepath.Join(dataDir, "options.json"))
	if err != nil {
		return o, err
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return o, fmt.Errorf("options.json: %w", err)
	}
	if o.Email == "" || o.Password == "" {
		return o, errors.New("enter e-mail and password of the Aqara account in the configuration")
	}
	for _, q := range []string{o.Quality, o.G2HQuality} {
		if _, ok := qualities[q]; !ok {
			return o, fmt.Errorf("unknown quality %q", q)
		}
	}
	o.PollSeconds = max(o.PollSeconds, 3)
	return o, nil
}

// brokerConfig uses the options or asks the Home Assistant Supervisor.
func brokerConfig(ctx context.Context, o options) (mqttConfig, bool) {
	if o.MQTTURL != "" {
		return mqttConfig{o.MQTTURL, o.MQTTUser, o.MQTTPassword}, true
	}
	token := os.Getenv("SUPERVISOR_TOKEN")
	if token == "" {
		return mqttConfig{}, false
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", env("G4_SUPERVISOR_URL", "http://supervisor")+"/services/mqtt", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := httpClient.Do(req)
	if err != nil {
		return mqttConfig{}, false
	}
	defer res.Body.Close()
	var r struct {
		Data struct {
			Host, Username, Password string
			Port                     int
			SSL                      bool
		}
	}
	if json.NewDecoder(res.Body).Decode(&r) != nil || r.Data.Host == "" {
		return mqttConfig{}, false
	}
	scheme := "tcp"
	if r.Data.SSL {
		scheme = "ssl"
	}
	return mqttConfig{fmt.Sprintf("%s://%s:%d", scheme, r.Data.Host, r.Data.Port), r.Data.Username, r.Data.Password}, true
}

func serve(ctx context.Context) error {
	o, err := loadOptions()
	if err != nil {
		return err
	}
	debug = o.Debug
	c, err := newCloud(o.Region, o.Email, o.Password, filepath.Join(dataDir, "session.json"))
	if err != nil {
		return err
	}

	var cams []camera
	namesPath := filepath.Join(dataDir, "cameras.json")
	names := loadNames(namesPath)
	for n, wait := 1, 10*time.Second; ; n, wait = n+1, min(wait*2, 15*time.Minute) {
		cams, err = c.findCameras(ctx, o.DeviceID, names)
		if err == nil || len(cams) > 0 && n >= 3 {
			break
		}
		logf("%v (next try in %s)", err, wait)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}

	saveNames(namesPath, names)
	warm := time.Duration(o.RingSeconds) * time.Second
	hubs := map[string]*hub{}
	var pubs []*publisher
	lang := &language{fixed: o.Language, ha: newHAClient(), path: filepath.Join(dataDir, "language")}
	perKind := map[*kind]int{}
	for _, cam := range cams {
		perKind[cam.kind]++
	}
	for _, cam := range cams {
		logf("camera %q (%s) as %s", cam.title(), cam.Model, cam.slug)
		if cam.kind.bell && perKind[cam.kind] > 1 {
			logf("%s: device_id is %s", cam.title(), cam.DID)
		}
		ip, q, snap := o.HubIP, o.Quality, "snapshot.jpg"
		if cam.kind.id != "g4" {
			ip, q = "", o.G2HQuality
		}
		if cam.kind.id == "g2hpro" {
			ip = o.G2HIP
		}
		if cam.kind.untested {
			logf("%s: the %s is not tested with this app yet, feedback is welcome", cam.title(), cam.kind.label)
		}
		if cam.slug != "g4" {
			snap = "snapshot_" + cam.slug + ".jpg"
		}
		if perKind[cam.kind] > 1 {
			ip = "" // one address cannot fit several cameras
		}
		h := newHub(c, cam, ip, cam.kind.quality(q), filepath.Join(dataDir, snap))
		hubs[cam.slug] = h
		p := newPublisher(cam, h, warm)
		p.lang = lang
		h.onActive = func(b bool) { p.retain("livebild_aktiv", onOff(b)) }
		h.onSnapshot = func(b []byte) { p.retain("image", b) }
		p.retain("livebild_aktiv", onOff(false))
		if b := h.snapshot(); b != nil {
			p.retain("image", b)
		}
		pubs = append(pubs, p)
		defer p.stop()
		go pollEvents(ctx, c, cam, time.Duration(o.PollSeconds)*time.Second, p)
	}
	go connectBroker(ctx, o, pubs)

	srv := &http.Server{Addr: httpAddr, Handler: handler(hubs)}
	if ha := newHAClient(); ha != nil && o.CreateCams {
		go createCameras(ctx, ha, cams, o.RTSPPassword, filepath.Join(dataDir, "ha_cameras.json"))
	}
	fail := make(chan error, 2)
	go func() { fail <- srv.ListenAndServe() }()
	go func() { fail <- runGo2rtc(ctx, o, cams) }()
	defer srv.Close()
	select {
	case <-ctx.Done():
		closeHubs(hubs)
		return nil
	case err := <-fail:
		return err
	}
}

// connectBroker waits for a broker, which may start later than this app.
func connectBroker(ctx context.Context, o options, pubs []*publisher) {
	for n, wait := 0, brokerRetry; ; n, wait = n+1, min(wait*2, 5*time.Minute) {
		if broker, ok := brokerConfig(ctx, o); ok {
			for _, p := range pubs {
				p.start(broker)
			}
			return
		}
		if n == 0 {
			logf("no MQTT broker yet: only the live view is available, no bell and motion entities. I keep looking for one")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// brokerRetry is the first pause before looking for a broker again.
var brokerRetry = 10 * time.Second

// closeHubs says goodbye to the cameras, for at most two seconds.
func closeHubs(hubs map[string]*hub) {
	for _, h := range hubs {
		h.close()
	}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if !slices.ContainsFunc(slices.Collect(maps.Values(hubs)), (*hub).running) {
			return
		}
	}
}

// handler serves /<name>.jpg and /<name>.ts per camera. The G4 also keeps the
// older path /snapshot.jpg.
func handler(hubs map[string]*hub) http.Handler {
	mux := http.NewServeMux()
	for slug, h := range hubs {
		mux.HandleFunc("GET /"+slug+".jpg", h.serveSnapshot)
		mux.HandleFunc("GET /"+slug+".ts", h.serveStream)
		if slug == "g4" {
			mux.HandleFunc("GET /snapshot.jpg", h.serveSnapshot)
		}
	}
	return mux
}

func (h *hub) serveSnapshot(w http.ResponseWriter, _ *http.Request) {
	b := h.snapshot() // never contacts the camera
	if b == nil {
		b = placeholder
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (h *hub) serveStream(w http.ResponseWriter, r *http.Request) {
	ch := h.subscribe()
	defer h.unsubscribe(ch)
	stop := context.AfterFunc(r.Context(), func() { h.unsubscribe(ch) })
	defer stop()
	w.Header().Set("Content-Type", "video/mp2t")
	rc := http.NewResponseController(w)
	if err := writeTS(ch, func(b []byte) error {
		if r.Context().Err() != nil {
			return r.Context().Err()
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
		return rc.Flush()
	}); err != nil && debug {
		h.logf("viewer left: %v", err)
	}
}

const go2rtcConfig = `# generated
api: {listen: ""}
webrtc: {listen: ""}
srtp: {listen: ""}
log: {level: warn}
rtsp:
  listen: %q
  username: %q
  password: %q
streams:
`

const go2rtcStream = `  %s: "exec:%s pipe %s#starttimeout=28#timeout=15#killsignal=15"
`

func runGo2rtc(ctx context.Context, o options, cams []camera) error {
	listen, user := "127.0.0.1:"+rtspPort, ""
	if o.RTSPPassword != "" { // other devices may connect, with a password
		listen, user = ":"+rtspPort, "g4"
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	path := filepath.Join(dataDir, "go2rtc.yaml")
	conf := fmt.Appendf(nil, go2rtcConfig, listen, user, o.RTSPPassword)
	for _, cam := range cams {
		conf = fmt.Appendf(conf, go2rtcStream, cam.slug, self, cam.slug)
	}
	if err := os.WriteFile(path, conf, 0o600); err != nil {
		return err
	}
	for {
		cmd := exec.CommandContext(ctx, env("G4_GO2RTC", "go2rtc"), "-config", path)
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = 3 * time.Second
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		for _, cam := range cams {
			logf("%s ready at rtsp://127.0.0.1:%s/%s", cam.title(), rtspPort, cam.slug)
		}
		err := cmd.Run()
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, exec.ErrNotFound) {
			return err
		}
		logf("go2rtc stopped (%v), restarting", err)
		time.Sleep(3 * time.Second)
	}
}

// pipe is started by go2rtc for the first viewer and copies the stream.
func pipe(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: aqara-g4 pipe NAME")
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+httpAddr+"/"+args[0]+".ts", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("live view: HTTP %d", res.StatusCode)
	}
	_, _ = io.Copy(os.Stdout, res.Body)
	return nil
}
