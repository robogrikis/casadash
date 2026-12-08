// Package media reads and tidies uploaded video wallpapers (MP4 and
// QuickTime .mov, which share the same box/atom format).
//
// A wallpaper plays muted, but browsers still treat a video with a sound
// track as media: macOS, for example, shows it under Now Playing and on the
// media keys. StripAudio removes the sound tracks without re-encoding, so
// the picture is untouched. The sound samples stay in the file as unused
// bytes; only the track that points at them is removed.
package media

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// Info describes a video file.
type Info struct {
	Codec string `json:"codec,omitempty"` // video codec fourcc: avc1, hvc1, hev1, vp09, av01, ...
	Sound bool   `json:"sound"`           // has a sound track
	// Fragmented files (rare for wallpapers) are left as they are.
	Fragmented bool `json:"fragmented,omitempty"`
}

// HEVC reports whether the video is H.265, which many browsers outside
// Safari (Firefox, Chrome on Linux and some phones) can't play.
func (i Info) HEVC() bool { return i.Codec == "hvc1" || i.Codec == "hev1" }

const maxMoov = 64 << 20 // the index of a 300 MB wallpaper is a few MB

type box struct {
	typ        string
	start      int64 // offset of the header
	headerSize int64
	size       int64 // whole box, header included
}

// readBoxes lists the boxes in r between start and end.
func readBoxes(r io.ReaderAt, start, end int64) ([]box, error) {
	var out []box
	for off := start; off < end; {
		var h [16]byte
		if end-off < 8 {
			break
		}
		if _, err := r.ReadAt(h[:8], off); err != nil {
			return nil, err
		}
		b := box{typ: string(h[4:8]), start: off, headerSize: 8, size: int64(binary.BigEndian.Uint32(h[:4]))}
		switch b.size {
		case 0:
			b.size = end - off
		case 1:
			if _, err := r.ReadAt(h[8:16], off+8); err != nil {
				return nil, err
			}
			b.size, b.headerSize = int64(binary.BigEndian.Uint64(h[8:16])), 16
		}
		if b.size < b.headerSize || off+b.size > end {
			return nil, fmt.Errorf("broken %q box at %d", b.typ, off)
		}
		out = append(out, b)
		off += b.size
	}
	return out, nil
}

func find(bs []box, typ string) (box, bool) {
	for _, b := range bs {
		if b.typ == typ {
			return b, true
		}
	}
	return box{}, false
}

// Probe reads a file's codec and whether it has sound. It returns an error
// for files that aren't MP4/QuickTime (e.g. WebM).
func Probe(path string) (Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Info{}, err
	}
	top, err := readBoxes(f, 0, st.Size())
	if err != nil {
		return Info{}, err
	}
	moovBox, ok := find(top, "moov")
	if !ok {
		return Info{}, errors.New("not an MP4 or QuickTime file")
	}
	if moovBox.size > maxMoov {
		return Info{}, errors.New("video index too large")
	}
	moov := make([]byte, moovBox.size)
	if _, err := f.ReadAt(moov, moovBox.start); err != nil {
		return Info{}, err
	}
	m := memBoxes(moov)
	kids, err := m.children(box{start: 0, headerSize: moovBox.headerSize, size: moovBox.size})
	if err != nil {
		return Info{}, err
	}
	var info Info
	_, info.Fragmented = find(top, "moof")
	if _, ok := find(kids, "mvex"); ok {
		info.Fragmented = true
	}
	for _, t := range kids {
		if t.typ != "trak" {
			continue
		}
		handler, codec := m.track(t)
		switch handler {
		case "soun":
			info.Sound = true
		case "vide":
			if info.Codec == "" {
				info.Codec = codec
			}
		}
	}
	return info, nil
}

// memBoxes parses boxes inside a buffer (the moov box).
type memBoxes []byte

func (m memBoxes) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > int64(len(m)) {
		return 0, io.ErrUnexpectedEOF
	}
	return copy(p, m[off:]), nil
}

func (m memBoxes) children(b box) ([]box, error) {
	return readBoxes(m, b.start+b.headerSize, b.start+b.size)
}

// path walks down a chain of container boxes.
func (m memBoxes) path(b box, types ...string) (box, bool) {
	for _, t := range types {
		kids, err := m.children(b)
		if err != nil {
			return box{}, false
		}
		k, ok := find(kids, t)
		if !ok {
			return box{}, false
		}
		b = k
	}
	return b, true
}

// track returns a trak's handler type (vide, soun, ...) and first sample
// entry type (the codec).
func (m memBoxes) track(t box) (handler, codec string) {
	if h, ok := m.path(t, "mdia", "hdlr"); ok && h.size >= h.headerSize+12 {
		p := h.start + h.headerSize
		handler = string(m[p+8 : p+12]) // version/flags, pre_defined, handler_type
	}
	if s, ok := m.path(t, "mdia", "minf", "stbl", "stsd"); ok && s.size >= s.headerSize+16 {
		p := s.start + s.headerSize
		codec = string(m[p+12 : p+16]) // version/flags, entry_count, first entry's size, type
	}
	return handler, codec
}

// StripAudio writes src without its sound tracks to dst and reports whether
// anything was removed. When it returns false, dst is not written.
func StripAudio(src, dst string) (bool, error) {
	info, err := Probe(src)
	if err != nil || !info.Sound || info.Fragmented {
		return false, err
	}
	f, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	top, err := readBoxes(f, 0, st.Size())
	if err != nil {
		return false, err
	}
	moovBox, _ := find(top, "moov")
	moov := make([]byte, moovBox.size)
	if _, err := f.ReadAt(moov, moovBox.start); err != nil {
		return false, err
	}
	m := memBoxes(moov)
	kids, err := m.children(box{start: 0, headerSize: moovBox.headerSize, size: moovBox.size})
	if err != nil {
		return false, err
	}
	var keep [][]byte
	var keptTraks []box
	var body int64
	for _, k := range kids {
		if k.typ == "trak" {
			if h, _ := m.track(k); h == "soun" {
				continue
			}
			keptTraks = append(keptTraks, k)
		}
		keep = append(keep, append([]byte(nil), moov[k.start:k.start+k.size]...))
		body += k.size
	}
	newMoov := make([]byte, 0, 8+body)
	newMoov = binary.BigEndian.AppendUint32(newMoov, uint32(8+body))
	newMoov = append(newMoov, "moov"...)
	for _, k := range keep {
		newMoov = append(newMoov, k...)
	}

	// Sample offsets are absolute. If the index comes before the media data,
	// everything after it moves up by the bytes removed.
	delta := moovBox.size - int64(len(newMoov))
	mdatAfter := false
	for _, b := range top {
		if b.typ == "mdat" && b.start > moovBox.start {
			mdatAfter = true
		}
	}
	if mdatAfter && delta != 0 {
		nm := memBoxes(newMoov)
		nk, err := nm.children(box{start: 0, headerSize: 8, size: int64(len(newMoov))})
		if err != nil {
			return false, err
		}
		for _, t := range nk {
			if t.typ != "trak" {
				continue
			}
			if err := nm.shiftOffsets(t, delta); err != nil {
				return false, err
			}
		}
	}

	out, err := os.Create(dst)
	if err != nil {
		return false, err
	}
	werr := func() error {
		for _, b := range top {
			if b.typ == "moov" {
				if _, err := out.Write(newMoov); err != nil {
					return err
				}
				continue
			}
			if _, err := io.Copy(out, io.NewSectionReader(f, b.start, b.size)); err != nil {
				return err
			}
		}
		return out.Sync()
	}()
	if cerr := out.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(dst)
		return false, werr
	}
	return true, nil
}

// shiftOffsets lowers a track's chunk offsets (stco or co64) by delta.
func (m memBoxes) shiftOffsets(t box, delta int64) error {
	stbl, ok := m.path(t, "mdia", "minf", "stbl")
	if !ok {
		return nil
	}
	kids, err := m.children(stbl)
	if err != nil {
		return err
	}
	for _, k := range kids {
		p := k.start + k.headerSize
		if k.typ != "stco" && k.typ != "co64" || k.size < k.headerSize+8 {
			continue
		}
		n := int64(binary.BigEndian.Uint32(m[p+4 : p+8]))
		w := int64(4)
		if k.typ == "co64" {
			w = 8
		}
		if p+8+n*w > k.start+k.size {
			return fmt.Errorf("broken %s box", k.typ)
		}
		for i := range n {
			e := p + 8 + i*w
			if w == 4 {
				v := int64(binary.BigEndian.Uint32(m[e:])) - delta
				if v < 0 {
					return errors.New("bad chunk offset")
				}
				binary.BigEndian.PutUint32(m[e:], uint32(v))
			} else {
				v := int64(binary.BigEndian.Uint64(m[e:])) - delta
				if v < 0 {
					return errors.New("bad chunk offset")
				}
				binary.BigEndian.PutUint64(m[e:], uint64(v))
			}
		}
	}
	return nil
}
