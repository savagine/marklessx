package formats

import (
	"bytes"
	"encoding/binary"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
)

var oggCRC = func() (t [256]uint32) {
	for i := range t {
		r := uint32(i) << 24
		for range 8 {
			if r&(1<<31) != 0 {
				r = r<<1 ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return
}()

type oggPage struct {
	off, body int64
	serial    uint32
	flags     byte
	segs      []byte
	n         int64 // body size
}

func readOggPage(src *core.Source, off int64) (oggPage, bool) {
	h := src.Upto(off, 27+255)
	if len(h) < 27 || string(h[:4]) != "OggS" || len(h) < 27+int(h[26]) {
		return oggPage{}, false
	}
	p := oggPage{off: off, serial: binary.LittleEndian.Uint32(h[14:]), flags: h[5], segs: h[27 : 27+int(h[26])]}
	p.body = off + 27 + int64(len(p.segs))
	for _, s := range p.segs {
		p.n += int64(s)
	}
	return p, p.body+p.n <= src.Size()
}

// oggStream collects the first two packets of a logical stream.
type oggStream struct {
	c2pa    bool
	done    bool
	packet  int
	data    []byte
	pieces  []oggPiece
	comment []oggPiece
	kind    string
	drop    bool
}

type oggPiece struct{ page, off, n int64 }

const maxComment = 64 << 20

// processOGG blanks comment headers in place, keeping every page the same size,
// so stream positions and sequence numbers stay valid.
func processOGG(c *core.Ctx) (*core.Plan, error) {
	src := c.Src
	streams := map[uint32]*oggStream{}
	var patches core.Patches
	var dropped []oggPage
	pages := map[int64]oggPage{}
	pos := int64(0)
	for pos < src.Size() {
		pg, ok := readOggPage(src, pos)
		if !ok {
			c.Partial("the Ogg stream has a damaged or cut page; the rest was kept as it is")
			break
		}
		pos = pg.body + pg.n
		st := streams[pg.serial]
		if st == nil || pg.flags&2 != 0 {
			st = &oggStream{}
			streams[pg.serial] = st
			if string(src.Upto(pg.body, 5)) == "\x00c2pa" {
				st.c2pa = true
			}
		}
		if st.c2pa {
			b, err := src.Read(pg.body, pg.n)
			if err != nil {
				return nil, err
			}
			if len(st.data) < maxComment {
				st.data = append(st.data, b...)
			}
			dropped = append(dropped, pg)
			continue
		}
		if st.done {
			continue
		}
		at, run := pg.body, int64(0)
		flush := func() error {
			if run > 0 {
				b, err := src.Read(at, run)
				if err != nil {
					return err
				}
				if len(st.data)+len(b) > maxComment {
					return core.ErrTooLarge
				}
				st.data = append(st.data, b...)
				st.pieces = append(st.pieces, oggPiece{pg.off, at, run})
				at += run
				run = 0
			}
			return nil
		}
		for _, s := range pg.segs {
			run += int64(s)
			if s == 255 {
				continue
			}
			if err := flush(); err != nil {
				return nil, err
			}
			if st.packet == 1 {
				if r := oggComment(c, st.kind, st.data); r != nil {
					k := int64(0)
					for _, q := range st.pieces {
						patches.Set(q.off, r[k:k+q.n])
						k += q.n
						if _, seen := pages[q.page]; !seen {
							x, _ := readOggPage(src, q.page)
							pages[q.page] = x
						}
					}
				}
				st.done = true
				st.data, st.pieces = nil, nil
				break
			}
			st.kind = oggKind(st.data)
			st.packet++
			st.data, st.pieces = nil, nil
			if st.kind == "" {
				st.done = true
				break
			}
		}
		if !st.done {
			if err := flush(); err != nil {
				return nil, err
			}
		}
	}
	for _, st := range streams {
		if st.c2pa && len(st.data) > 5 {
			meta.Manifest(c, "C2PA stream", st.data[5:], c2paAction(c))
		}
	}
	// Recompute the checksum of every page that changed.
	if patches.Len() > 0 {
		tmp, err := patches.Plan(src)
		if err != nil {
			return nil, err
		}
		view := tmp.ReaderAt()
		for _, pg := range pages {
			b := make([]byte, pg.body+pg.n-pg.off)
			if _, err := view.ReadAt(b, pg.off); err != nil {
				return nil, err
			}
			copy(b[22:26], []byte{0, 0, 0, 0})
			crc := uint32(0)
			for _, x := range b {
				crc = crc<<8 ^ oggCRC[byte(crc>>24)^x]
			}
			patches.Set(pg.off+22, binary.LittleEndian.AppendUint32(nil, crc))
		}
	}
	plan, err := patches.Plan(src)
	if err != nil || len(dropped) == 0 || c.Opt.Keeps("c2pa") {
		return plan, err
	}
	return plan.Without(func(yield func(off, n int64)) {
		for _, pg := range dropped {
			yield(pg.off, pg.body+pg.n-pg.off)
		}
	}), nil
}

func oggKind(b []byte) string {
	for _, k := range []string{"\x01vorbis", "OpusHead", "\x80theora", "Speex   ", "\x7fFLAC"} {
		if bytes.HasPrefix(b, []byte(k)) {
			return k
		}
	}
	return ""
}

// oggComment returns a comment packet of the same length without its contents,
// or nil when there is nothing to remove.
func oggComment(c *core.Ctx, kind string, b []byte) []byte {
	prefix, framing := 0, false
	switch kind {
	case "\x01vorbis":
		prefix, framing = 7, true
	case "OpusHead":
		prefix = 8
	case "\x80theora":
		prefix = 7
	case "\x7fFLAC":
		prefix = 4
	}
	if len(b) < prefix+8 {
		return nil
	}
	if kind == "\x7fFLAC" && b[0]&0x7F != 4 {
		return nil
	}
	before := len(c.Rep.Findings)
	r := vorbisComments(c, "comment header", b[prefix:])
	if len(c.Rep.Findings) == before {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b[:prefix])
	n := copy(out[prefix:], r)
	if framing && prefix+n < len(out) {
		out[prefix+n] = 1
	}
	if bytes.Equal(out, b) {
		return nil
	}
	return out
}
