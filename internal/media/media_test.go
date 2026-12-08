package media

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// firstVideoChunk returns 32 bytes of the video track's first chunk, found
// through the file's own index: the same bytes before and after stripping
// mean the offsets still point at the picture.
func firstVideoChunk(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	top, err := readBoxes(bytes.NewReader(b), 0, int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	mb, _ := find(top, "moov")
	m := memBoxes(b[mb.start : mb.start+mb.size])
	kids, _ := m.children(box{headerSize: mb.headerSize, size: mb.size})
	for _, k := range kids {
		if h, _ := m.track(k); k.typ == "trak" && h == "vide" {
			stco, ok := m.path(k, "mdia", "minf", "stbl", "stco")
			if !ok {
				t.Fatal("no stco")
			}
			off := binary.BigEndian.Uint32(m[stco.start+stco.headerSize+8:])
			return b[off : off+32]
		}
	}
	t.Fatal("no video track")
	return nil
}

func TestStripAudio(t *testing.T) {
	for _, name := range []string{"sound-faststart.mp4", "sound-end.mov"} {
		src := filepath.Join("testdata", name)
		info, err := Probe(src)
		if err != nil || !info.Sound || info.Codec != "avc1" || info.HEVC() {
			t.Fatalf("%s: %+v %v", name, info, err)
		}
		dst := filepath.Join(t.TempDir(), name)
		changed, err := StripAudio(src, dst)
		if err != nil || !changed {
			t.Fatalf("%s: strip %v %v", name, changed, err)
		}
		after, err := Probe(dst)
		if err != nil || after.Sound || after.Codec != "avc1" {
			t.Errorf("%s after: %+v %v", name, after, err)
		}
		if !bytes.Equal(firstVideoChunk(t, src), firstVideoChunk(t, dst)) {
			t.Errorf("%s: video offsets point at the wrong bytes", name)
		}
		// nothing left to strip: dst not written
		again := filepath.Join(t.TempDir(), "again")
		if changed, err := StripAudio(dst, again); changed || err != nil {
			t.Errorf("%s: stripped twice: %v %v", name, changed, err)
		}
		if _, err := os.Stat(again); err == nil {
			t.Error("file written without changes")
		}
	}
}

func TestProbeRejectsOtherFiles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.webm")
	_ = os.WriteFile(p, []byte("\x1a\x45\xdf\xa3 not mp4"), 0o644)
	if _, err := Probe(p); err == nil {
		t.Error("probed a non-MP4 file")
	}
}
