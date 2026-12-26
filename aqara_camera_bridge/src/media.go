package main

// Media path: datagram reordering, AVIO frame splitting and decryption.
// Logic ported from ahegaocore/aqara-g4-for-windows (MIT).

import (
	"bytes"
	"encoding/binary"
	"time"

	"golang.org/x/crypto/chacha20"
)

const (
	codecH264 = 0x4e
	codecHEVC = 0x4f
	codecAAC  = 0x88

	// The chime repeats lost datagrams. A 1080p key frame alone has more than
	// 200 of them, so the limits leave room for a repeat behind it.
	reorderTimeout = 1200 * time.Millisecond
	reorderMax     = 4096
)

type reorder struct {
	started  bool
	expected uint16
	buf      map[uint16][]byte
	gapSince time.Time
	gaps     int
	total    int
	dups     int
}

func (r *reorder) push(seq uint16, p []byte) [][]byte {
	if !r.started {
		r.started, r.expected, r.buf = true, seq, map[uint16][]byte{}
	}
	r.total++
	if int16(seq-r.expected) < 0 {
		r.dups++
		return nil // duplicate
	}
	r.buf[seq] = p
	return r.drain()
}

func (r *reorder) drain() (out [][]byte) {
	for {
		p, ok := r.buf[r.expected]
		if !ok {
			break
		}
		delete(r.buf, r.expected)
		out = append(out, p)
		r.expected++
	}
	if len(r.buf) == 0 {
		r.gapSince = time.Time{}
	} else if r.gapSince.IsZero() {
		r.gapSince = time.Now()
	}
	return out
}

// flushStale gives up on a missing datagram and continues behind the gap.
func (r *reorder) flushStale() [][]byte {
	if len(r.buf) == 0 || (time.Since(r.gapSince) < reorderTimeout && len(r.buf) <= reorderMax) {
		return nil
	}
	r.gaps++
	best, first := uint16(0), true
	for s := range r.buf {
		if d := s - r.expected; first || d < best {
			best, first = d, false
		}
	}
	r.expected += best
	r.gapSince = time.Time{}
	return r.drain()
}

type frame struct {
	video bool
	hevc  bool
	ts    uint64 // camera clock in ms, 0 if absent
	data  []byte // Annex-B access unit or one ADTS frame
}

type splitter struct {
	key       []byte
	buf       []byte // video byte stream
	probe     []byte // possible start of a split audio header
	audio     []byte // incomplete audio frame
	audioNeed int
}

func (s *splitter) reset() {
	s.buf, s.probe, s.audio, s.audioNeed = nil, nil, nil, 0
}

func isAudioHeader(b []byte) bool {
	if len(b) < 32 || b[0] != codecAAC || b[1] != 0 || b[2] != 0x0e || b[3] != 0 {
		return false
	}
	n := binary.LittleEndian.Uint32(b[28:])
	return n > 8 && n <= 4096
}

func isVideoHeader(b []byte) bool {
	if len(b) < 32 || b[1] != 0 || b[0] < codecH264 || b[0] > 0x50 {
		return false
	}
	n := binary.LittleEndian.Uint32(b[28:])
	return n >= 16 && n <= 2_000_000
}

func headerTime(b []byte) uint64 {
	return uint64(binary.LittleEndian.Uint32(b[12:]))*1000 + uint64(binary.LittleEndian.Uint32(b[8:]))
}

var audioPrefix = []byte{codecAAC, 0, 0x0e, 0}

func (s *splitter) emitAudio(f []byte, out []frame) []frame {
	n := int(binary.LittleEndian.Uint32(f[28:]))
	adts := chachaXOR(s.key, f[32:40], f[40:32+n])
	if len(adts) > 7 && adts[0] == 0xff && adts[1]&0xf0 == 0xf0 {
		out = append(out, frame{ts: headerTime(f), data: adts})
	}
	return out
}

// takeAudio removes audio frames (the camera interleaves them even in the
// middle of a video frame) and appends the rest to the video byte stream.
func (s *splitter) takeAudio(p []byte, out []frame) []frame {
	data := append(s.probe, p...)
	s.probe = nil
	if s.audioNeed > 0 {
		n := min(s.audioNeed-len(s.audio), len(data))
		s.audio = append(s.audio, data[:n]...)
		data = data[n:]
		if len(s.audio) < s.audioNeed {
			return out
		}
		out = s.emitAudio(s.audio, out)
		s.audio, s.audioNeed = nil, 0
	}
	for len(data) > 0 {
		off := -1
		for i := 0; ; {
			j := bytes.Index(data[i:], audioPrefix)
			if j < 0 {
				break
			}
			i += j
			if isAudioHeader(data[i:]) {
				off = i
				break
			}
			i++
		}
		if off < 0 {
			keep := 0
			for i := max(0, len(data)-31); i < len(data); i++ {
				tail := data[i:]
				if bytes.HasPrefix(audioPrefix, tail[:min(4, len(tail))]) {
					keep = len(tail)
					break
				}
			}
			s.buf = append(s.buf, data[:len(data)-keep]...)
			s.probe = bytes.Clone(data[len(data)-keep:])
			return out
		}
		s.buf = append(s.buf, data[:off]...)
		data = data[off:]
		n := 32 + int(binary.LittleEndian.Uint32(data[28:]))
		if n > len(data) {
			s.audio, s.audioNeed = bytes.Clone(data), n
			return out
		}
		out = s.emitAudio(data[:n], out)
		data = data[n:]
	}
	return out
}

func (s *splitter) feed(payloads [][]byte) (out []frame) {
	for _, p := range payloads {
		out = s.takeAudio(p, out)
	}
	for len(s.buf) >= 32 {
		if !isVideoHeader(s.buf) {
			next := -1
			for i := 1; i < len(s.buf)-31; i++ {
				if isVideoHeader(s.buf[i:]) {
					next = i
					break
				}
			}
			if next < 0 {
				s.buf = bytes.Clone(s.buf[len(s.buf)-31:])
				break
			}
			s.buf = s.buf[next:]
			continue
		}
		n := 32 + int(binary.LittleEndian.Uint32(s.buf[28:]))
		if len(s.buf) < n {
			break
		}
		if data := decryptVideo(s.key, s.buf[32:n]); len(data) > 0 {
			out = append(out, frame{video: true, hevc: s.buf[0] == codecHEVC, ts: headerTime(s.buf), data: data})
		}
		s.buf = s.buf[n:]
	}
	if cap(s.buf) > 4*len(s.buf)+65536 {
		s.buf = bytes.Clone(s.buf)
	}
	return out
}

// chachaXOR is ChaCha20 with an 8 byte nonce and a 64 bit counter from 0,
// which equals the IETF variant with a zero padded nonce.
func chachaXOR(key, nonce, in []byte) []byte {
	n := make([]byte, 12)
	copy(n[4:], nonce)
	c, err := chacha20.NewUnauthenticatedCipher(key, n)
	if err != nil {
		return nil
	}
	out := make([]byte, len(in))
	c.XORKeyStream(out, in)
	return out
}

// decryptVideo: nonce[8] | count[1] | count*(offset,length u32le) | Annex-B.
// Only 16 bytes at 32, 192, 352, ... inside each NAL are encrypted, always
// with the first 16 key stream bytes.
func decryptVideo(key, p []byte) []byte {
	if len(p) < 10 {
		return nil
	}
	count := int(p[8])
	table := 9 + count*8
	if count == 0 || count > 32 || table >= len(p) {
		return bytes.Clone(p[9:])
	}
	ks := chachaXOR(key, p[:8], make([]byte, 16))
	out := bytes.Clone(p[table:])
	for i := range count {
		off := uint64(binary.LittleEndian.Uint32(p[9+i*8:]))
		size := uint64(binary.LittleEndian.Uint32(p[13+i*8:]))
		for pos := uint64(32); pos+16 < size && off+pos+16 <= uint64(len(out)); pos += 160 {
			for k, b := range ks {
				out[off+pos+uint64(k)] ^= b
			}
		}
	}
	return out
}

// nalUnits lists the NAL units of an Annex-B access unit.
func nalUnits(b []byte) (out [][]byte) {
	start := -1
	for i := 0; i+3 <= len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 || b[i+2] != 1 {
			continue
		}
		if start >= 0 {
			out = append(out, bytes.TrimRight(b[start:i], "\x00"))
		}
		start = i + 3
		i += 2
	}
	if start >= 0 && start < len(b) {
		out = append(out, b[start:])
	}
	return out
}

// spsOf returns the SPS of a key frame, nil for other frames.
func spsOf(au []byte) []byte {
	for _, n := range nalUnits(au) {
		if len(n) > 4 && n[0]&0x1f == 7 {
			return n
		}
	}
	return nil
}

type bitReader struct {
	b   []byte
	pos int
}

func (r *bitReader) bit() int {
	if r.pos >= len(r.b)*8 {
		return 0
	}
	v := r.b[r.pos/8] >> (7 - r.pos%8) & 1
	r.pos++
	return int(v)
}

func (r *bitReader) bits(n int) (v int) {
	for range n {
		v = v<<1 | r.bit()
	}
	return v
}

func (r *bitReader) ue() int {
	z := 0
	for r.bit() == 0 {
		if z++; z > 31 {
			return 0
		}
	}
	return 1<<z - 1 + r.bits(z)
}

func (r *bitReader) se() int {
	v := r.ue()
	if v&1 == 1 {
		return (v + 1) / 2
	}
	return -v / 2
}

// spsSize reads the picture size from an H.264 SPS.
func spsSize(sps []byte) (w, h int) {
	r := &bitReader{b: bytes.ReplaceAll(sps[1:], []byte{0, 0, 3}, []byte{0, 0})}
	profile := r.bits(8)
	r.bits(16)
	r.ue()
	chroma := 1
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128:
		if chroma = r.ue(); chroma == 3 {
			r.bit()
		}
		r.ue()
		r.ue()
		r.bit()
		if r.bit() == 1 {
			lists := 8
			if chroma == 3 {
				lists = 12
			}
			for i := range lists {
				if r.bit() == 0 {
					continue
				}
				size := 16
				if i >= 6 {
					size = 64
				}
				last, next := 8, 8
				for range size {
					if next != 0 {
						next = (last + r.se() + 256) % 256
					}
					if next != 0 {
						last = next
					}
				}
			}
		}
	}
	r.ue()
	switch r.ue() {
	case 0:
		r.ue()
	case 1:
		r.bit()
		r.se()
		r.se()
		for range min(r.ue(), 255) {
			r.se()
		}
	}
	r.ue()
	r.bit()
	w = (r.ue() + 1) * 16
	h = (r.ue() + 1) * 16
	frameOnly := r.bit()
	h *= 2 - frameOnly
	if frameOnly == 0 {
		r.bit()
	}
	r.bit()
	if r.bit() == 1 {
		cx, cy := 2, 2*(2-frameOnly)
		if chroma == 3 {
			cx = 1
		}
		if chroma != 1 {
			cy = 2 - frameOnly
		}
		l, rr, t, b := r.ue(), r.ue(), r.ue(), r.ue()
		w -= (l + rr) * cx
		h -= (t + b) * cy
	}
	return w, h
}
