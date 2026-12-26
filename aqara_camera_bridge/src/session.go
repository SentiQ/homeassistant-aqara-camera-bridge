package main

// One live view session with a camera (for the G4: its chime) over the local network. To the
// doorbell this looks like a phone that opens the live view in Aqara Home. It
// does not touch HomeKit: no pairing, no HAP connection.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

type session struct {
	name string
	conn *net.UDPConn
	peer netip.AddrPort
	key  cs2Key
	id   uint32

	mu      sync.Mutex
	seq     map[byte]uint16
	unacked map[uint32]*sentData // commands the doorbell has not confirmed
	trace   map[string]int       // received packets by type and port, for errors

	acks acker // used by the reading goroutine only
}

// acker collects acknowledgements. One small packet per datagram floods the
// chime: it then misses many of them and repeats most of the video. Each
// number is sent twice, so that one lost packet does no harm.
type acker struct {
	fresh, sent map[byte][]uint16
	count       int
	since       time.Time
}

const (
	ackBatch = 16 // with the repeated ones at most 32 per packet, like the app
	ackDelay = 8 * time.Millisecond
)

func (a *acker) add(ch byte, seq uint16) {
	if a.fresh == nil {
		a.fresh, a.sent = map[byte][]uint16{}, map[byte][]uint16{}
	}
	if a.count == 0 {
		a.since = time.Now()
	}
	a.fresh[ch] = append(a.fresh[ch], seq)
	a.count++
}

func (s *session) flushAcks(force bool) {
	a := &s.acks
	if a.count == 0 || !force && a.count < ackBatch && time.Since(a.since) < ackDelay {
		return
	}
	for ch, seqs := range a.fresh {
		if len(seqs) == 0 {
			continue
		}
		pkt := dataAck(ch, append(slices.Clone(seqs), a.sent[ch]...)...)
		_, _ = s.conn.WriteToUDPAddrPort(s.key.encrypt(pkt), s.peer)
		a.sent[ch], a.fresh[ch] = seqs, nil
	}
	a.count = 0
}

type sentData struct {
	pkt   []byte
	last  time.Time
	tries int
}

func (s *session) send(typ byte, payload []byte) {
	wireLog("> %02x", typ)
	_, _ = s.conn.WriteToUDPAddrPort(s.key.encrypt(pppp(typ, payload)), s.peer)
}

// command sends a command. It is repeated until the doorbell confirms it.
func (s *session) command(channel byte, typ uint32, body any) {
	wireLog("> cmd ch=%d %#x", channel, typ)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.id++
	seq := s.seq[channel]
	s.seq[channel]++
	pkt := s.key.encrypt(dataPacket(channel, seq, lumiCommand(typ, s.id, body)))
	s.unacked[uint32(channel)<<16|uint32(seq)] = &sentData{pkt: pkt, last: time.Now()}
	_, _ = s.conn.WriteToUDPAddrPort(pkt, s.peer)
}

func (s *session) resend() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, d := range s.unacked {
		if time.Since(d.last) < 400*time.Millisecond {
			continue
		}
		if d.tries++; d.tries > 12 {
			delete(s.unacked, k)
			continue
		}
		d.last = time.Now()
		_, _ = s.conn.WriteToUDPAddrPort(d.pkt, s.peer)
	}
}

func (s *session) close() {
	s.command(0, cmdSessionStop, nil)
	s.send(pktClose, nil)
	s.conn.Close()
}

// read returns the next packet. ok is false on timeout or foreign traffic.
func (s *session) read(buf []byte, wait time.Duration) (typ byte, payload []byte, from netip.AddrPort, ok bool) {
	_ = s.conn.SetReadDeadline(time.Now().Add(wait))
	n, from, err := s.conn.ReadFromUDPAddrPort(buf)
	if err != nil {
		return 0, nil, from, false
	}
	from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
	typ, payload, ok = parsePPPP(s.key.decrypt(buf[:n]))
	return typ, payload, from, ok
}

func broadcastTargets() []netip.Addr {
	out := []netip.Addr{netip.MustParseAddr("255.255.255.255")}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.IsLoopback() || n.IP.To4() == nil || len(n.Mask) != 4 {
			continue
		}
		ip := n.IP.To4()
		var b [4]byte
		for i := range b {
			b[i] = ip[i] | ^n.Mask[i]
		}
		out = append(out, netip.AddrFrom4(b))
	}
	return out
}

var errNotFound = errors.New("the camera did not answer on the local network")

// connect finds the chime and opens a P2P session. hubIP may be empty.
func connect(ctx context.Context, cr *p2pCreds, hubIP string) (*session, error) {
	var want netip.Addr
	if hubIP != "" {
		var err error
		if want, err = netip.ParseAddr(hubIP); err != nil {
			return nil, fmt.Errorf("hub_ip is not an IP address: %q", hubIP)
		}
	}
	for {
		conn, err := net.ListenUDP("udp4", nil)
		if err != nil {
			return nil, err
		}
		_ = conn.SetReadBuffer(4 << 20)
		s := &session{conn: conn, key: cr.key, seq: map[byte]uint16{}, unacked: map[uint32]*sentData{}, trace: map[string]int{}}
		err = s.open(ctx, cr, want)
		if err == nil {
			return s, nil
		}
		if s.peer.IsValid() {
			s.send(pktClose, nil)
		}
		conn.Close()
		if ctx.Err() != nil || errors.Is(err, errRejected) {
			return nil, err
		}
		if debug {
			logf("%v, trying again", err)
		}
	}
}

var errRejected = errors.New("the camera rejected the login")

const attemptTime = 7 * time.Second

// open runs one connection attempt. The chime may answer the search, the
// handshake and the login from different ports, so its address stays open
// until the login succeeded.
func (s *session) open(ctx context.Context, cr *p2pCreds, want netip.Addr) error {
	targets := broadcastTargets()
	if want.IsValid() {
		targets = append(targets, want)
	}
	var (
		buf       = make([]byte, 65536)
		begin     = time.Now()
		next      time.Time
		endpoints = map[netip.AddrPort]bool{}
		hub       = want // address of the chime once known
		found     bool
		connected bool
		others    = map[netip.Addr]bool{}
	)
	sendTo := func(to netip.AddrPort, typ byte, p []byte) {
		_, _ = s.conn.WriteToUDPAddrPort(s.key.encrypt(pppp(typ, p)), to)
	}
	establish := func(from netip.AddrPort) {
		s.mu.Lock()
		s.peer = from
		s.mu.Unlock()
		sendTo(from, pktAlive, nil)
		if !connected {
			connected = true
			s.command(0, cmdAuth, map[string]string{
				"timestamp": cr.stamp, "app_sign": cr.sign, "app_public_key": cr.publicHex(),
			})
		}
	}
	for ctx.Err() == nil && time.Since(begin) < attemptTime {
		if now := time.Now(); now.After(next) {
			next = now.Add(300 * time.Millisecond)
			if !connected {
				if !found || now.Sub(begin) > 2*time.Second {
					for _, t := range targets {
						sendTo(netip.AddrPortFrom(t, lanPort), pktLanSearch, nil)
					}
				}
				for ep := range endpoints {
					sendTo(ep, pktPunch, cr.did)
				}
			}
		}
		if connected {
			s.resend()
		}
		typ, p, from, ok := s.read(buf, 100*time.Millisecond)
		if !ok {
			continue
		}
		if !found {
			switch {
			case len(p) >= 20 && string(p[:20]) == string(cr.did):
			case from.Addr() == want:
			default:
				others[from.Addr()] = true
				continue
			}
			found, hub = true, from.Addr()
		}
		if from.Addr() != hub {
			continue
		}
		s.trace[fmt.Sprintf("%02x@%d", typ, from.Port())]++
		switch typ {
		case pktPunch:
			endpoints[from] = true
			if !connected {
				sendTo(from, pktPunch, cr.did)
				sendTo(from, pktReady, cr.did)
			}
		case pktReady:
			sendTo(from, pktReply, nil)
			if !connected {
				establish(from)
			}
		case pktReply, pktConfirm:
			if !connected {
				establish(from)
			}
		case pktAlive:
			sendTo(from, pktAliveAck, nil)
			if !connected {
				establish(from)
			}
		case pktData, pktDataAck:
			if from != s.peer {
				establish(from)
			}
			_, body := s.handle(typ, p)
			s.flushAcks(true)
			t, js, ok := parseLumi(body)
			if !ok || t != cmdAuthResp {
				continue
			}
			var r struct{ Code *int }
			if json.Unmarshal(js, &r) != nil || r.Code == nil || *r.Code != 0 {
				return fmt.Errorf("%w: %.100s", errRejected, js)
			}
			return nil
		}
	}
	switch {
	case !found && len(others) > 0:
		return fmt.Errorf("%w (%d other Aqara cameras did)", errNotFound, len(others))
	case !found:
		return errNotFound
	case !connected:
		return fmt.Errorf("the camera at %s did not complete the handshake %s", hub, s.traceText())
	}
	return fmt.Errorf("the camera at %s did not answer the login %s", hub, s.traceText())
}

func (s *session) traceText() string {
	var out []string
	for k, n := range s.trace {
		out = append(out, fmt.Sprintf("%s x%d", k, n))
	}
	slices.Sort(out)
	return "[received: " + strings.Join(out, ", ") + "]"
}

// handle acknowledges a packet and returns channel and body of data packets.
func (s *session) handle(typ byte, p []byte) (byte, []byte) {
	logPacket(typ, p)
	switch typ {
	case pktAlive:
		s.send(pktAliveAck, nil)
	case pktDataAck: // d1 channel count[2] seq[2]...
		s.mu.Lock()
		for i := 4; len(p) >= 4 && i+1 < len(p); i += 2 {
			delete(s.unacked, uint32(p[1])<<16|uint32(p[i])<<8|uint32(p[i+1]))
		}
		s.mu.Unlock()
	case pktData:
		if len(p) >= 4 && p[0] == 0xd1 {
			s.acks.add(p[1], uint16(p[2])<<8|uint16(p[3]))
			return p[1], p[4:]
		}
	}
	return 0xff, nil
}

type quality struct {
	channel int
	height  int
}

var qualities = map[string]quality{"1080p": {0, 1080}, "720p": {1, 720}, "360p": {2, 360}}

const (
	firstFrameTimeout = 25 * time.Second
	stallTimeout      = 10 * time.Second
	pauseLimit        = 400 * time.Millisecond
	videoPause        = 2 * time.Second // while sound still arrives
	qualityWait       = 4 * time.Second
)

// stream runs until ctx ends or the connection breaks and hands complete
// frames to emit, starting with a key frame.
func (s *session) stream(ctx context.Context, mediaKey []byte, q quality, emit func(frame)) error {
	type packet struct {
		channel byte
		seq     uint16
		body    []byte
	}
	packets := make(chan packet, 8192)
	done := make(chan struct{})
	readerGone := make(chan struct{})
	defer func() { close(done); <-readerGone }()
	closed := make(chan struct{}, 1)
	go func() { // own goroutine, so that the socket never overflows
		defer close(readerGone)
		buf := make([]byte, 65536)
		for {
			select {
			case <-done:
				return
			default:
			}
			wait := 200 * time.Millisecond
			if s.acks.count > 0 {
				wait = ackDelay
			}
			typ, p, from, ok := s.read(buf, wait)
			s.flushAcks(!ok)
			if !ok || from != s.peer {
				continue
			}
			if typ == pktClose {
				select {
				case closed <- struct{}{}:
				default:
				}
			}
			if ch, body := s.handle(typ, p); body != nil {
				select {
				case packets <- packet{ch, uint16(p[2])<<8 | uint16(p[3]), body}:
				default:
				}
			}
		}
	}()

	s.command(3, cmdStreamStart, nil)
	s.command(0, cmdSessionStart, nil)

	var (
		start      = time.Now()
		last       = start
		lastVideo  = start // sound can go on while the picture stands still
		running    bool    // session accepted
		synced     bool    // a key frame of the wanted size was seen
		live       bool
		firstVideo time.Time
		nextRetry  = start.Add(2 * time.Second)
		nextKey    time.Time
		reorders   = map[byte]*reorder{}
		splitters  = map[byte]*splitter{}
	)
	var frames int
	var lastFrame time.Time
	var longest time.Duration
	defer func() {
		if !live {
			return
		}
		total, dups, gaps := 0, 0, 0
		for _, r := range reorders {
			total, dups, gaps = total+r.total, dups+r.dups, gaps+r.gaps
		}
		logf("%s: live view: %d pictures, longest pause %.1f s, %d of %d packets repeated, %d gaps",
			s.name, frames, longest.Seconds(), dups, total, gaps)
	}()
	askKey := func() {
		if time.Now().After(nextKey) {
			s.command(0, cmdKeyframe, nil)
			nextKey = time.Now().Add(1500 * time.Millisecond)
		}
	}
	process := func(ch byte, payloads [][]byte) error {
		sp := splitters[ch]
		if sp == nil {
			sp = &splitter{key: mediaKey}
			splitters[ch] = sp
		}
		for _, f := range sp.feed(payloads) {
			if !f.video {
				wireLog("= audio ts=%d len=%d adts=%x", f.ts, len(f.data), f.data[:7])
				if live {
					emit(f)
				}
				continue
			}
			wireLog("= video ts=%d len=%d key=%v synced=%v", f.ts, len(f.data), spsOf(f.data) != nil, synced)
			if f.hevc {
				return errors.New("the camera sent H.265, which is not supported")
			}
			if sps := spsOf(f.data); sps != nil {
				_, h := spsSize(sps)
				if firstVideo.IsZero() {
					firstVideo = time.Now()
				}
				// The camera starts small and switches up. Hide that switch from
				// players, but take what it offers after a short wait.
				synced = live || h >= q.height || time.Since(firstVideo) > qualityWait
				if !synced {
					s.command(0, cmdSetQuality, map[string]int{"channel": q.channel})
					nextKey = time.Time{}
					askKey()
				}
			}
			if synced {
				live = true
				if frames++; frames > 1 {
					longest = max(longest, time.Since(lastFrame))
				}
				lastFrame = time.Now()
				emit(f)
			}
		}
		return nil
	}

	keepalive := time.NewTicker(time.Second)
	defer keepalive.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for n := 0; ; {
		select {
		case <-ctx.Done():
			return nil
		case <-closed:
			return errors.New("the camera closed the live view")
		case <-keepalive.C:
			s.send(pktLanSearch, nil)
			if n++; n%2 == 0 {
				s.send(pktAlive, nil)
			}
		case now := <-tick.C:
			s.resend()
			if !live && now.Sub(start) > firstFrameTimeout {
				return errors.New("the camera accepted the login but sent no video")
			}
			if live && now.Sub(lastVideo) > stallTimeout {
				return errors.New("the video stream of the camera stalled")
			}
			if !running && now.After(nextRetry) {
				s.command(0, cmdSessionStart, nil)
				nextRetry = now.Add(2 * time.Second)
			}
			// After a hiccup the chime sends nothing until the next key frame,
			// which is up to 4 s away. Asking for one shortens the pause.
			if running && (!synced || live && (now.Sub(last) > pauseLimit || now.Sub(lastVideo) > videoPause)) {
				askKey()
			}
			for ch, r := range reorders {
				missing, waiting := r.expected, len(r.buf)
				p := r.flushStale()
				if p == nil {
					continue
				}
				wireLog("! ch=%d gave up on seq %d with %d waiting", ch, missing, waiting)
				if sp := splitters[ch]; sp != nil {
					sp.reset()
				}
				if ch != 2 { // video lost: wait for a clean key frame
					synced = false
					askKey()
				}
				if err := process(ch, p); err != nil {
					return err
				}
			}
		case p := <-packets:
			last = time.Now()
			if t, _, ok := parseLumi(p.body); ok {
				if t == cmdSessionResp && !running {
					running = true
					s.command(0, cmdSetQuality, map[string]int{"channel": q.channel})
					askKey()
				}
				continue
			}
			if p.channel != 1 && p.channel != 2 && p.channel != 4 && p.channel != 5 {
				continue
			}
			if p.channel != 2 {
				lastVideo = last
			}
			r := reorders[p.channel]
			if r == nil {
				r = &reorder{}
				reorders[p.channel] = r
			}
			if err := process(p.channel, r.push(p.seq, p.body)); err != nil {
				return err
			}
		}
	}
}

// wireLog writes the protocol log of the self-test. It holds packet types,
// numbers and sizes, no keys and no content.
var wireLog = func(string, ...any) {}

func logPacket(typ byte, p []byte) {
	if typ != pktData || len(p) < 4 {
		wireLog("< %02x len=%d", typ, len(p))
		return
	}
	b, note := p[4:], ""
	if t, _, ok := parseLumi(b); ok {
		note = fmt.Sprintf(" cmd=%#x", t)
	} else if isVideoHeader(b) || isAudioHeader(b) || p[1] != 1 && len(b) >= 32 {
		note = fmt.Sprintf(" head=%x", b[:32])
	}
	wireLog("< data ch=%d seq=%d len=%d%s", p[1], uint16(p[2])<<8|uint16(p[3]), len(b), note)
}
