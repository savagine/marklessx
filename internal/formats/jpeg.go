package formats

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
)

func jpegSegment(marker byte, parts ...[]byte) []byte {
	n := 2
	for _, p := range parts {
		n += len(p)
	}
	out := []byte{0xFF, marker, byte(n >> 8), byte(n)}
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func processJPEG(c *core.Ctx) (*core.Plan, error) {
	b, err := c.Src.All()
	if err != nil {
		return nil, err
	}
	p := core.NewPlan(c.Src)
	p.Copy(0, 2)
	pos := 2
	var insert [][]byte // goes after the JFIF header
	inserted := false
	put := func() {
		if !inserted {
			inserted = true
			for _, s := range insert {
				p.Put(s)
			}
		}
	}
	// The orientation sits in an EXIF segment further on, so look ahead before
	// the first copied segment is written.
	type jumbf struct{ data []byte }
	manifests := map[uint16]*jumbf{}
	var order []uint16
	type seg struct {
		from, to int
		keep     bool
		lit      []byte
	}
	var segs []seg
	mpf := false
	hasMark := false

scan:
	for {
		if pos+2 > len(b) {
			c.Partial("the JPEG ends early; the remaining bytes were kept as they are")
			segs = append(segs, seg{from: pos, to: len(b), keep: true})
			pos = len(b)
			break
		}
		if b[pos] != 0xFF {
			c.Partial("unexpected bytes between JPEG segments; the rest was kept as it is")
			segs = append(segs, seg{from: pos, to: len(b), keep: true})
			pos = len(b)
			break
		}
		if len(segs) > 1<<20 {
			return nil, core.ErrTooComplex
		}
		start := pos
		for pos < len(b) && b[pos] == 0xFF { // fill bytes
			pos++
		}
		if pos == len(b) {
			segs = append(segs, seg{from: start, to: len(b), keep: true})
			break
		}
		m := b[pos]
		pos++
		if m == 0xD9 {
			segs = append(segs, seg{from: start, to: pos, keep: true})
			break
		}
		if m == 0x01 || m >= 0xD0 && m <= 0xD8 {
			segs = append(segs, seg{from: start, to: pos, keep: true})
			continue
		}
		if pos+2 > len(b) {
			segs = append(segs, seg{from: start, to: len(b), keep: true})
			break
		}
		n := int(binary.BigEndian.Uint16(b[pos:]))
		if n < 2 || pos+n > len(b) {
			c.Partial("a JPEG segment is cut short; the rest was kept as it is")
			segs = append(segs, seg{from: start, to: len(b), keep: true})
			pos = len(b)
			break
		}
		d := b[pos+2 : pos+n]
		pos += n
		s := seg{from: start, to: pos, keep: true}
		switch {
		case m == 0xDA: // entropy-coded data runs to the next real marker
			for {
				i := bytes.IndexByte(b[pos:], 0xFF)
				if i < 0 || pos+i+1 >= len(b) {
					pos = len(b)
					break
				}
				pos += i
				if x := b[pos+1]; x != 0 && x != 0xFF && !(x >= 0xD0 && x <= 0xD7) {
					break
				}
				pos++
				if b[pos] != 0xFF {
					pos++
				}
			}
			s.to = pos
			segs = append(segs, s)
			if pos == len(b) {
				c.Warn("the JPEG has no end marker")
				break scan
			}
			continue
		case m == 0xFE:
			s.keep = false
			meta.KV(c, "COM", "Comment", meta.Latin(d))
		case m == 0xE0 && bytes.HasPrefix(d, []byte("JFIF\x00")):
			if len(d) > 14 {
				c.Add(core.Finding{Rule: "privacy.thumbnail", Where: "JFIF", Bytes: int64(len(d) - 14)})
				h := bytes.Clone(d[:14])
				h[12], h[13] = 0, 0
				s.keep, s.lit = false, jpegSegment(0xE0, h)
			}
		case m == 0xE0 && bytes.HasPrefix(d, []byte("JFXX\x00")):
			s.keep = false
			c.Add(core.Finding{Rule: "privacy.thumbnail", Where: "JFXX", Bytes: int64(len(d))})
		case m == 0xE1 && bytes.HasPrefix(d, []byte("Exif\x00")) && len(d) > 6:
			s.keep = false
			if r := exif(c, "APP1 EXIF", d[6:]); r != nil {
				if bytes.Equal(r, d[6:]) {
					s.keep = true
				} else {
					insert = append(insert, jpegSegment(0xE1, []byte("Exif\x00\x00"), r))
				}
			}
		case m == 0xE1 && bytes.HasPrefix(d, []byte("http://ns.adobe.com/xap/1.0/\x00")):
			if x := d[29:]; disclosed(c, x) {
				hasMark = true
				addDisclosed(c, "APP1 XMP")
			} else {
				s.keep = false
				meta.XMP(c, "APP1 XMP", x)
			}
		case m == 0xE1 && bytes.HasPrefix(d, []byte("http://ns.adobe.com/xmp/extension/\x00")):
			s.keep = false
			c.Add(core.Finding{Rule: "meta.xmp", Where: "APP1 extended XMP", Bytes: int64(len(d))})
		case m == 0xE2 && bytes.HasPrefix(d, []byte("ICC_PROFILE\x00")):
			s.keep = c.Opt.Keeps("icc")
			if len(d) > 12 && d[12] == 1 {
				icc(c, "APP2 ICC", s.keep)
			}
		case m == 0xE2 && bytes.HasPrefix(d, []byte("MPF\x00")):
			s.keep, mpf = false, true
			c.Add(core.Finding{Rule: "meta.unknown", Where: "APP2 MPF", Detail: "index of additional images", Bytes: int64(len(d))})
		case m == 0xEB && bytes.HasPrefix(d, []byte("JP")) && len(d) > 16:
			id := binary.BigEndian.Uint16(d[2:])
			j := manifests[id]
			if j == nil {
				j = &jumbf{}
				manifests[id] = j
				order = append(order, id)
				j.data = append(j.data, d[8:]...)
			} else {
				skip := 16
				if binary.BigEndian.Uint32(d[8:]) == 1 {
					skip = 24
				}
				j.data = append(j.data, d[min(skip, len(d)):]...)
			}
			s.keep = c.Opt.Keeps("c2pa")
		case m == 0xED:
			s.keep = false
			if x, ok := bytes.CutPrefix(d, []byte("Photoshop 3.0\x00")); ok {
				meta.Photoshop(c, "APP13 Photoshop", x)
			} else {
				c.Add(core.Finding{Rule: "meta.unknown", Where: "APP13", Bytes: int64(len(d))})
			}
		case m == 0xEE && bytes.HasPrefix(d, []byte("Adobe")): // needed to decode colours
		case m >= 0xE0 && m <= 0xEF:
			s.keep = false
			id, _, _ := bytes.Cut(d[:min(len(d), 40)], []byte{0})
			c.Add(core.Finding{Rule: "meta.unknown", Where: fmt.Sprintf("APP%d", m-0xE0), Detail: meta.Latin(id), Tool: meta.Tool(meta.Latin(d), false), Bytes: int64(len(d))})
		}
		segs = append(segs, s)
	}
	for _, id := range order {
		d := manifests[id].data
		if bytes.Contains(d[:min(len(d), 128)], []byte("c2pa")) {
			meta.Manifest(c, "APP11 JUMBF", d, c2paAction(c))
		} else {
			c.Add(core.Finding{Rule: "meta.unknown", Where: "APP11 JUMBF", Bytes: int64(len(d))})
		}
	}
	if c.Opt.Disclose != "" && !hasMark {
		insert = append(insert, jpegSegment(0xE1, []byte("http://ns.adobe.com/xap/1.0/\x00"), meta.DisclosureXMP(c.Opt.Disclose)))
	}
	for _, s := range segs {
		if s.from+1 < len(b) && b[s.from+1] != 0xE0 {
			put()
		}
		if s.keep {
			p.Copy(int64(s.from), int64(s.to-s.from))
		} else {
			p.Put(s.lit)
		}
	}
	if pos < len(b) {
		trailer(c, int64(pos))
		if mpf {
			c.Warn("secondary images were removed; on phones this can disable the HDR look of the photo")
		}
	}
	pixels(c, b)
	return p, nil
}

func icc(c *core.Ctx, where string, keep bool) {
	act := core.Remove
	if keep {
		act = core.Keep
	}
	c.Add(core.Finding{Rule: "meta.icc", Action: act, Where: where})
}
