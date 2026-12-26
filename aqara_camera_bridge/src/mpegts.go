package main

import "encoding/binary"

// tsMuxer writes H.264 and AAC into an MPEG transport stream.
type tsMuxer struct {
	audio bool
	cc    map[uint16]byte
}

const (
	pidPMT   = 0x1000
	pidVideo = 0x100
	pidAudio = 0x101
)

func crc32mpeg(b []byte) uint32 {
	crc := uint32(0xffffffff)
	for _, v := range b {
		crc ^= uint32(v) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func (m *tsMuxer) next(pid uint16) byte {
	if m.cc == nil {
		m.cc = map[uint16]byte{}
	}
	c := m.cc[pid]
	m.cc[pid] = (c + 1) & 15
	return c
}

func (m *tsMuxer) section(pid uint16, tableID byte, id uint16, body []byte) []byte {
	n := 5 + len(body) + 4
	s := []byte{tableID, 0xb0 | byte(n>>8), byte(n), byte(id >> 8), byte(id), 0xc1, 0, 0}
	s = append(s, body...)
	s = binary.BigEndian.AppendUint32(s, crc32mpeg(s))
	p := []byte{0x47, 0x40 | byte(pid>>8), byte(pid), 0x10 | m.next(pid), 0}
	p = append(p, s...)
	for len(p) < 188 {
		p = append(p, 0xff)
	}
	return p
}

func (m *tsMuxer) tables() []byte {
	out := m.section(0, 0, 1, []byte{0, 1, 0xe0 | pidPMT>>8, pidPMT & 0xff})
	body := []byte{0xe0 | pidVideo>>8, pidVideo & 0xff, 0xf0, 0, 0x1b, 0xe0 | pidVideo>>8, pidVideo & 0xff, 0xf0, 0}
	if m.audio {
		body = append(body, 0x0f, 0xe0|pidAudio>>8, pidAudio&0xff, 0xf0, 0)
	}
	return append(out, m.section(pidPMT, 2, 1, body)...)
}

// write packs one frame. pts is in 90 kHz units.
func (m *tsMuxer) write(f frame, pts uint64, key bool) []byte {
	pid, sid := uint16(pidAudio), byte(0xc0)
	if f.video {
		pid, sid = pidVideo, 0xe0
	}
	pes := []byte{0, 0, 1, sid, 0, 0, 0x80, 0x80, 5,
		0x21 | byte(pts>>29)&0x0e, byte(pts >> 22), 1 | byte(pts>>14), byte(pts >> 7), 1 | byte(pts<<1)}
	if n := 8 + len(f.data); !f.video && n < 65536 {
		binary.BigEndian.PutUint16(pes[4:], uint16(n))
	}
	if f.video {
		pes = append(pes, 0, 0, 0, 1, 9, 0xf0) // access unit delimiter
	}
	pes = append(pes, f.data...)

	var out []byte
	for first := true; len(pes) > 0; first = false {
		p := []byte{0x47, byte(pid >> 8), byte(pid), 0x10 | m.next(pid)}
		var af []byte // adaptation field without its length byte
		if first {
			p[1] |= 0x40
			if f.video {
				flags := byte(0x10)
				if key {
					flags |= 0x40
				}
				pcr := pts
				af = []byte{flags, byte(pcr >> 25), byte(pcr >> 17), byte(pcr >> 9), byte(pcr >> 1), byte(pcr<<7) | 0x7e, 0}
			}
		}
		room := 184
		if af != nil {
			room -= 1 + len(af)
		}
		if len(pes) < room { // stuffing
			stuff := room - len(pes)
			if af == nil {
				stuff-- // length byte
				af = []byte{}
				if stuff > 0 {
					af = append(af, 0)
					stuff--
				}
			}
			for range stuff {
				af = append(af, 0xff)
			}
			room = len(pes)
		}
		if af != nil {
			p[3] |= 0x20
			p = append(append(p, byte(len(af))), af...)
		}
		out = append(append(out, p...), pes[:room]...)
		pes = pes[room:]
	}
	return out
}
