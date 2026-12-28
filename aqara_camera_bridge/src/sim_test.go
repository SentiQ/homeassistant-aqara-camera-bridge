package main

// A simulated G4: Aqara cloud plus chime, written from the device side.

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	simDID, simP2P, simKey    = "lumi1.abcdef", "AQARADE-123456-ABCDE", "SimKey123"
	simDID2, simP2P2, simKey2 = "lumi1.fedcba", "AQARAEU-1234567-QWERT", "OtherKey99"
)

type simG4 struct {
	did, p2p      string
	second        *simG4 // a G2H Pro in the same home and network
	occupied      atomic.Bool
	humanAt       atomic.Int64
	noTraits      atomic.Bool
	pirAt, faceAt atomic.Int64
	motionSwitch  atomic.Value // string, unset: unknown to the camera
	t             testing.TB
	key           cs2Key
	priv          *ecdh.PrivateKey
	clips         map[int][]frame // by quality channel
	mute          atomic.Bool     // sends no sound
	repeat        atomic.Bool     // sends lost datagrams again after 700 ms
	sent          atomic.Int32    // datagrams, first copies
	ackPkts       atomic.Int32
	acked         sync.Map
	frozen        atomic.Int32 // 1: the picture stops after 3 s, 2: it has stopped until a key frame is requested
	stops         atomic.Int32 // sessions ended by the app
	stall         atomic.Bool  // stops after 3 s until a key frame is requested
	drop          int          // lose every nth video datagram
	mu            sync.Mutex
	appPub        []byte
	ringTime      atomic.Int64
	sessions      atomic.Int32
	active        atomic.Int32
	badAuth       atomic.Bool
	expire        atomic.Bool
	logins        atomic.Int32
	split         atomic.Bool // answers search and handshake from different ports
	lossy         atomic.Bool // loses the first copy of every command
}

func clip(t testing.TB, size string) []frame {
	dir := t.TempDir()
	v, a := filepath.Join(dir, "v.h264"), filepath.Join(dir, "a.aac")
	run := func(args ...string) {
		if out, err := exec.Command("ffmpeg", append([]string{"-v", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v %s", err, out)
		}
	}
	run("-f", "lavfi", "-i", "testsrc2=s="+size+":r=15", "-t", "25", "-c:v", "libx264", "-preset", "ultrafast",
		"-tune", "zerolatency", "-x264-params", "sliced-threads=0:slices=1", "-bf", "0", "-g", "75", "-b:v", "1500k", "-maxrate", "1500k", "-bufsize", "750k", v)
	run("-f", "lavfi", "-i", "sine=440:r=16000", "-t", "25", "-ac", "1", "-c:a", "aac", "-f", "adts", a)
	vb, _ := os.ReadFile(v)
	ab, _ := os.ReadFile(a)
	var out []frame
	var au []byte
	var n uint64
	flush := func() {
		if au != nil {
			out = append(out, frame{video: true, ts: n * 1000 / 15, data: au})
			n++
			au = nil
		}
	}
	pend := []byte{}
	for _, nal := range nalUnits(vb) {
		unit := append([]byte{0, 0, 0, 1}, nal...)
		if k := nal[0] & 31; k == 1 || k == 5 {
			au = append(pend, unit...)
			pend = nil
			flush()
		} else {
			pend = append(pend, unit...)
		}
	}
	var aud []frame
	for i := uint64(0); len(ab) > 7; i++ {
		l := int(ab[3]&3)<<11 | int(ab[4])<<3 | int(ab[5])>>5
		aud = append(aud, frame{ts: i * 64, data: ab[:l]})
		ab = ab[l:]
	}
	var all []frame
	for len(out)+len(aud) > 0 { // merge by time
		if len(aud) == 0 || len(out) > 0 && out[0].ts <= aud[0].ts {
			all, out = append(all, out[0]), out[1:]
		} else {
			all, aud = append(all, aud[0]), aud[1:]
		}
	}
	return all
}

func (g *simG4) avio(f frame, media []byte) []byte {
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce)
	var p []byte
	codec, flags := uint16(codecAAC), uint16(0x0e)
	if f.video {
		codec, flags = codecH264, 0
		// table with offsets measured from the start code of each NAL
		data := bytes.Clone(f.data)
		var offs []int
		for i := 0; i+4 <= len(data); i++ {
			if bytes.Equal(data[i:i+4], []byte{0, 0, 0, 1}) {
				offs = append(offs, i)
			}
		}
		p = append(bytes.Clone(nonce), byte(len(offs)))
		ks := chachaXOR(media, nonce, make([]byte, 16))
		for i, o := range offs {
			end := len(data)
			if i+1 < len(offs) {
				end = offs[i+1]
			}
			p = binary.LittleEndian.AppendUint32(p, uint32(o))
			p = binary.LittleEndian.AppendUint32(p, uint32(end-o))
			for pos := 32; pos+16 < end-o; pos += 160 {
				for k := range ks {
					data[o+pos+k] ^= ks[k]
				}
			}
		}
		p = append(p, data...)
	} else {
		p = append(bytes.Clone(nonce), chachaXOR(media, nonce, f.data)...)
	}
	h := make([]byte, 32)
	binary.LittleEndian.PutUint16(h, codec)
	binary.LittleEndian.PutUint16(h[2:], flags)
	ms := f.ts + 1_700_000_000_000
	binary.LittleEndian.PutUint32(h[8:], uint32(ms%1000))
	binary.LittleEndian.PutUint32(h[12:], uint32(ms/1000))
	binary.LittleEndian.PutUint32(h[28:], uint32(len(p)))
	return append(h, p...)
}

func (g *simG4) cloud() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		payload := string(body)
		if r.Method == "GET" {
			payload = r.URL.RawQuery
		}
		src := "Appid=" + r.Header.Get("Appid") + "&Nonce=" + r.Header.Get("Nonce") + "&Time=" + r.Header.Get("Time")
		if tok := r.Header.Get("Token"); tok != "" {
			src += "&Token=" + tok
		}
		reply := func(code int, res any) { _ = json.NewEncoder(w).Encode(map[string]any{"code": code, "result": res}) }
		if r.Header.Get("Sign") != md5hex(src+"&"+payload+"&"+keyIntl) {
			reply(106, nil)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/user/login") {
			g.logins.Add(1)
			g.expire.Store(false)
			reply(0, map[string]string{"userId": "u", "token": "T" + randomHex(4)})
			return
		}
		if r.Header.Get("Token") == "" || g.expire.Load() {
			reply(108, nil)
			return
		}
		g, key := g, simKey // the device this request is about
		if strings.Contains(payload, simDID2) {
			g, key = g.second, simKey2
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/home/list"):
			reply(0, map[string]any{"homes": []any{
				map[string]string{"homeId": "real1.own", "homeName": "Eigenes"},
				map[string]string{"homeId": "real1.shared", "homeName": "Geteilt"}}})
		case strings.HasSuffix(r.URL.Path, "/device/query") && r.URL.Query().Get("positionId") != "real1.shared":
			reply(0, map[string]any{"devices": []any{}}) // like a guest account
		case strings.HasSuffix(r.URL.Path, "/device/query"):
			reply(0, map[string]any{"devices": []any{
				map[string]string{"did": "x", "model": "lumi.plug", "deviceName": "Steckdose"},
				map[string]string{"did": simDID, "model": "lumi.camera.agl002", "deviceName": "Haustür"},
				map[string]string{"did": simDID2, "model": "lumi.camera.agl001", "deviceName": "Wohnzimmer"}}})
		case strings.HasSuffix(r.URL.Path, "/p2p/info"):
			reply(0, map[string]string{"initStringApp": "EBGJFNBB:x:" + key, "p2pId": g.p2p, "devP2pPublicKey": ""})
		case strings.HasSuffix(r.URL.Path, "/p2p/sign"):
			var q struct{ P2pAppPublicKey string }
			_ = json.Unmarshal(body, &q)
			g.mu.Lock()
			g.appPub, _ = hex.DecodeString(q.P2pAppPublicKey)
			g.mu.Unlock()
			reply(0, map[string]any{"sign": "SIG", "time": 1700000000123, "p2pDevPublicKey": hex.EncodeToString(g.priv.PublicKey().Bytes())})
		case strings.HasSuffix(r.URL.Path, "/trait/read") && g.did == simDID2:
			if g.noTraits.Load() {
				reply(302, nil)
				return
			}
			res := []any{map[string]any{"path": traitOccupancy, "value": g.occupied.Load()}}
			if at := g.humanAt.Load(); at > 0 {
				res = append(res, map[string]any{"path": traitHuman, "value": 1, "traitTime": at})
			}
			reply(0, []any{map[string]any{"traits": res}})
		case strings.HasSuffix(r.URL.Path, "/trait/read"):
			reply(0, []any{map[string]any{"traits": []any{
				map[string]any{"path": traitButton, "value": 1, "traitTime": g.ringTime.Load()},
				map[string]any{"path": traitLowBatt, "value": 0}, map[string]any{"path": traitWifiRSSI, "value": -58}}}})
		case strings.HasSuffix(r.URL.Path, "/resourceId"):
			if sw := g.motionSwitch.Load(); sw != nil && strings.Contains(string(body), resMotionOn) {
				reply(0, []any{map[string]any{"resourceId": resMotionOn, "value": sw}})
				return
			}
			res := []any{map[string]any{"resourceId": resPIR, "value": "1", "timeStamp": 1 + g.pirAt.Load()}}
			if at := g.faceAt.Load(); g.did == simDID { // the number is already replaced by 0
				face := map[string]any{"resourceId": resFace, "value": "0", "timeStamp": 1 + at}
				if at > 0 {
					face["oldValue"] = "912345678901234567"
				}
				res = append(res, face)
			}
			reply(0, res)
		default:
			reply(404, nil)
		}
	}))
}

func (g *simG4) serve(ctx context.Context) uint16 {
	search, err := net.ListenUDP("udp4", nil)
	if err != nil {
		g.t.Fatal(err)
	}
	context.AfterFunc(ctx, func() { search.Close() })
	go func() {
		buf := make([]byte, 2048)
		busy := map[string]bool{}
		for {
			n, from, err := search.ReadFromUDP(buf)
			if err != nil {
				return
			}
			for _, d := range []*simG4{g, g.second} {
				id := d.did + from.String()
				if typ, _, ok := parsePPPP(d.key.decrypt(buf[:n])); ok && typ == pktLanSearch && !busy[id] {
					busy[id] = true
					go d.client(ctx, from, search)
				}
			}
		}
	}()
	return uint16(search.LocalAddr().(*net.UDPAddr).Port)
}

func (g *simG4) client(ctx context.Context, peer *net.UDPAddr, search *net.UDPConn) {
	conn, _ := net.ListenUDP("udp4", nil)
	defer conn.Close()
	did, _ := encodeDID(g.p2p)
	var wm sync.Mutex
	raw := func(b []byte) { wm.Lock(); _, _ = conn.WriteToUDP(g.key.encrypt(b), peer); wm.Unlock() }
	if g.split.Load() {
		_, _ = search.WriteToUDP(g.key.encrypt(pppp(pktPunch, did)), peer)
		time.Sleep(100 * time.Millisecond)
		raw(pppp(pktReady, did))
	} else {
		raw(pppp(pktPunch, did))
	}
	lost := map[string]bool{}
	seq := map[byte]uint16{}
	var sm sync.Mutex
	data := func(ch byte, b []byte, lose bool) {
		sm.Lock()
		s := seq[ch]
		seq[ch]++
		g.sent.Add(1)
		sm.Unlock()
		if !lose {
			raw(dataPacket(ch, s, b))
		} else if g.repeat.Load() {
			pkt := dataPacket(ch, s, b)
			time.AfterFunc(700*time.Millisecond, func() { raw(pkt) })
		}
	}
	var qual atomic.Int32
	qual.Store(2)
	var wantKey atomic.Bool
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var media []byte
	started, authed := false, false
	buf := make([]byte, 4096)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
		n, err := conn.Read(buf)
		if err != nil {
			return
		}
		typ, p, ok := parsePPPP(g.key.decrypt(buf[:n]))
		if !ok {
			g.t.Error("undecodable packet from the bridge")
			continue
		}
		switch typ {
		case pktPunch:
			raw(pppp(pktReply, did))
			raw(pppp(pktConfirm, nil))
		case pktAlive:
			raw(pppp(pktAlive, nil))
		case pktDataAck:
			g.ackPkts.Add(1)
			if len(p) != 4+2*(int(p[2])<<8|int(p[3])) {
				g.t.Error("malformed acknowledgement")
			}
			for i := 4; i+1 < len(p); i += 2 {
				g.acked.Store([3]byte{p[1], p[i], p[i+1]}, true)
			}
		case pktClose:
			return
		case pktData:
			t, js, ok := parseLumi(p[4:])
			if !ok {
				continue
			}
			if id := string(p[:4]); g.lossy.Load() && !lost[id] {
				lost[id] = true
				continue
			}
			raw(dataAck(p[1], uint16(p[2])<<8|uint16(p[3])))
			switch t {
			case cmdAuth:
				var a map[string]string
				_ = json.Unmarshal(js, &a)
				g.mu.Lock()
				pub := g.appPub
				g.mu.Unlock()
				if g.badAuth.Load() || a["app_sign"] != "SIG" || a["timestamp"] != "1700000000123" || a["app_public_key"] != hex.EncodeToString(pub) {
					data(0, lumiCommand(cmdAuthResp, 1, map[string]int{"code": -1}), false)
					continue
				}
				k, _ := ecdh.X25519().NewPublicKey(pub)
				media, _ = deriveMediaKey(g.priv, k)
				authed = true
				data(0, lumiCommand(cmdAuthResp, 1, map[string]int{"code": 0}), false)
			case cmdSetQuality:
				var q struct{ Channel int32 }
				_ = json.Unmarshal(js, &q)
				qual.Store(q.Channel)
			case cmdKeyframe:
				wantKey.Store(true)
				g.frozen.CompareAndSwap(2, 0)
			case cmdSessionStart:
				if !authed || started {
					continue
				}
				started = true
				g.sessions.Add(1)
				g.active.Add(1)
				defer g.active.Add(-1)
				data(0, lumiCommand(cmdSessionResp, 1, map[string]int{"code": 0}), false)
				go g.play(ctx, media, &qual, &wantKey, data)
			case cmdSessionStop:
				g.stops.Add(1)
				return
			}
		}
	}
}

func (g *simG4) play(ctx context.Context, media []byte, qual *atomic.Int32, wantKey *atomic.Bool, data func(byte, []byte, bool)) {
	begin, count := time.Now(), 0
	cur := qual.Load()
	list := g.clips[int(cur)]
	for i, base := 0, uint64(0); ; i++ {
		if i >= len(list) {
			i, base = 0, uint64(time.Since(begin).Milliseconds())
		}
		if q := qual.Load(); wantKey.Swap(false) || q != cur { // restart at a key frame
			cur, list, i, base = q, g.clips[int(q)], 0, uint64(time.Since(begin).Milliseconds())
		}
		f := list[i]
		if !f.video && g.mute.Load() {
			continue
		}
		f.ts += base
		if d := time.Until(begin.Add(time.Duration(f.ts) * time.Millisecond)); d > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(d):
			}
		}
		if ctx.Err() != nil {
			return
		}
		if time.Since(begin) > 3*time.Second && g.stall.Swap(false) {
			for wantKey.Store(false); !wantKey.Load(); time.Sleep(10 * time.Millisecond) {
				if ctx.Err() != nil {
					return
				}
			}
			continue
		}
		if time.Since(begin) > 3*time.Second {
			g.frozen.CompareAndSwap(1, 2)
		}
		if f.video && g.frozen.Load() == 2 {
			continue
		}
		b, ch := g.avio(f, media), byte(1)
		if !f.video {
			ch = 2
		}
		for len(b) > 0 {
			n := min(1024, len(b))
			count++
			data(ch, b[:n], g.drop > 0 && f.video && count%g.drop == 0)
			b = b[n:]
			if count%16 == 0 {
				time.Sleep(200 * time.Microsecond)
			}
		}
	}
}

func startSim(t testing.TB, drop int) *simG4 {
	g := &simG4{t: t, did: simDID, p2p: simP2P, key: newCS2Key(simKey), drop: drop}
	g.second = &simG4{t: t, did: simDID2, p2p: simP2P2, key: newCS2Key(simKey2)}
	g.second.priv, _ = ecdh.X25519().GenerateKey(rand.Reader)
	g.priv, _ = ecdh.X25519().GenerateKey(rand.Reader)
	g.clips = map[int][]frame{0: clip(t, "1920x1080"), 2: clip(t, "640x360")}
	g.second.clips = g.clips
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lanPort = g.serve(ctx)
	srv := g.cloud()
	t.Cleanup(srv.Close)
	t.Setenv("G4_CLOUD_URL", srv.URL)
	return g
}
