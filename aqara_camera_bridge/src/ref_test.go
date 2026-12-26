package main

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"os"
	"os/exec"
	"testing"
)

// TestReference compares the decoder with the Rust client that is proven on a
// real G4. Set G4_REF to a program that reads encrypted datagrams from stdin.
func TestReference(t *testing.T) {
	ref := os.Getenv("G4_REF")
	if ref == "" {
		t.Skip("G4_REF not set")
	}
	g := &simG4{t: t, key: newCS2Key(simKey)}
	mk := make([]byte, 32)
	_, _ = rand.Read(mk)
	var in, wantV, wantA, gotV, gotA bytes.Buffer
	var seqs [3]uint16
	sp := map[byte]*splitter{1: {key: mk}, 2: {key: mk}}
	send := func(ch byte, b []byte) {
		for len(b) > 0 {
			n := min(1021, len(b))
			d := g.key.encrypt(dataPacket(ch, seqs[ch], b[:n]))
			seqs[ch]++
			_ = binary.Write(&in, binary.LittleEndian, uint32(len(d)))
			in.Write(d)
			_, p, _ := parsePPPP(g.key.decrypt(d))
			for _, f := range sp[ch].feed([][]byte{p[4:]}) {
				if f.video {
					gotV.Write(f.data)
				} else {
					gotA.Write(f.data)
				}
			}
			b = b[n:]
		}
	}
	var held []byte
	for i, f := range clip(t, "1280x720")[:500] {
		b := g.avio(f, mk)
		if f.video {
			wantV.Write(f.data)
			if held != nil && len(b) > 4000 { // audio in the middle of a picture
				b = append(append(append([]byte{}, b[:3000]...), held...), b[3000:]...)
				held = nil
			}
			send(1, b)
		} else {
			if i%5 == 0 && held == nil {
				held = b
				wantA.Write(f.data)
			}
		}
	}
	dir := t.TempDir()
	cmd := exec.Command(ref, simKey, hex.EncodeToString(mk), dir+"/v", dir+"/a")
	cmd.Stdin = &in
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	rv, _ := os.ReadFile(dir + "/v")
	ra, _ := os.ReadFile(dir + "/a")
	t.Logf("video %d bytes, audio %d bytes", len(rv), len(ra))
	if !bytes.Equal(rv, gotV.Bytes()) || !bytes.Equal(rv, wantV.Bytes()) {
		t.Error("video differs")
	}
	n := min(len(ra), wantA.Len())
	if n == 0 || !bytes.Equal(ra, gotA.Bytes()) || !bytes.Equal(ra, wantA.Bytes()[:n]) {
		t.Error("audio differs", len(ra), gotA.Len(), wantA.Len())
	}
}
