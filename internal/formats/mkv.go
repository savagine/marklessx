package formats

import (
	"bytes"
	"encoding/binary"
	"strings"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
)

type ebml struct {
	id          uint32
	off         int64 // of the element
	data        int64 // of the payload
	n           int64 // payload size
	openEnded   bool
	declaredEnd int64
}

func readEBML(src *core.Source, off, end int64) (ebml, bool) {
	h := src.Upto(off, 12)
	if len(h) < 2 || h[0] == 0 {
		return ebml{}, false
	}
	il := 1
	for m := byte(0x80); h[0]&m == 0; m >>= 1 {
		il++
	}
	if il > 4 || len(h) < il+1 {
		return ebml{}, false
	}
	e := ebml{off: off}
	for _, x := range h[:il] {
		e.id = e.id<<8 | uint32(x)
	}
	s := h[il:]
	if s[0] == 0 {
		return ebml{}, false
	}
	sl, m := 1, byte(0x80)
	for ; s[0]&m == 0; m >>= 1 {
		sl++
	}
	if len(s) < sl {
		return ebml{}, false
	}
	v, ones := int64(s[0]&(m-1)), s[0]&(m-1) == m-1
	for _, x := range s[1:sl] {
		v = v<<8 | int64(x)
		ones = ones && x == 0xFF
	}
	e.data = off + int64(il+sl)
	if ones {
		e.openEnded = true
		e.n = end - e.data
		return e, true
	}
	e.n = v
	return e, v <= end-e.data
}

const (
	mkSegment = 0x18538067
	mkInfo    = 0x1549A966
	mkTags    = 0x1254C367
	mkAttach  = 0x1941A469
	mkSeek    = 0x114D9B74
	mkCluster = 0x1F43B675
	mkTracks  = 0x1654AE6B
	mkVoid    = 0xEC
	mkCRC     = 0xBF
)

// voidElement fills n bytes with an EBML Void element.
func voidElement(n int64) []byte {
	b := make([]byte, n)
	if n < 2 {
		return b
	}
	b[0] = mkVoid
	if n-2 < 127 {
		b[1] = 0x80 | byte(n-2)
		return b
	}
	b[1] = 1
	for i, v := 0, n-9; i < 7; i++ {
		b[8-i] = byte(v)
		v >>= 8
	}
	return b
}

// processMKV replaces metadata elements with Void elements of the same size, so
// the seek index stays valid.
func processMKV(c *core.Ctx) (*core.Plan, error) {
	src := c.Src
	var pt core.Patches
	void := func(e ebml) { pt.Set(e.off, voidElement(e.data+e.n-e.off)) }
	each := func(p ebml, fn func(ebml)) {
		for off, end := p.data, p.data+p.n; off < end; {
			e, ok := readEBML(src, off, end)
			if !ok {
				return
			}
			fn(e)
			off = e.data + e.n
		}
	}
	text := func(e ebml) string { return strings.TrimSpace(meta.Latin(src.Upto(e.data, min(e.n, 1<<20)))) }
	gone := map[string]bool{}
	sei := seiScan{c: c, src: src, media: &pt}
	tracks := map[int64]codec{}
	block := func(e ebml) {
		h := src.Upto(e.data, min(e.n, 8))
		if len(h) < 8 || len(tracks) == 0 {
			return
		}
		l, m := 1, byte(0x80) // the track number is a variable-length integer
		for ; m > 0 && h[0]&m == 0; m >>= 1 {
			l++
		}
		if l > 4 {
			return
		}
		id := int64(h[0] & (m - 1))
		for _, x := range h[1:l] {
			id = id<<8 | int64(x)
		}
		if h[l+2]&6 == 0 { // laced blocks are only used for audio
			sei.sample(tracks[id], e.data+int64(l)+3, e.n-int64(l)-3)
		}
	}
	cluster := func(k ebml) {
		switch k.id {
		case 0xA3:
			block(k)
		case 0xA0:
			each(k, func(b ebml) {
				if b.id == 0xA1 {
					block(b)
				}
			})
		}
	}

	head, ok := readEBML(src, 0, src.Size())
	if !ok {
		return nil, core.Malformed("bad EBML header")
	}
	seg, ok := readEBML(src, head.data+head.n, src.Size())
	if seg.id != mkSegment {
		return nil, core.Malformed("no Matroska segment")
	}
	if !ok {
		c.Partial("the file ends before its declared size")
		seg.n = src.Size() - seg.data
	}
	var seeks []ebml
	end := seg.data + seg.n
	for off := seg.data; off < end; {
		e, ok := readEBML(src, off, end)
		if !ok {
			c.Partial("part of the Matroska file could not be read and was kept as it is")
			break
		}
		if e.openEnded && e.id == mkCluster { // live recording: walk the children
			off = e.data
			for off < end {
				k, ok := readEBML(src, off, end)
				if !ok || k.id == mkCluster || k.id>>24 != 0 {
					break
				}
				cluster(k)
				off = k.data + k.n
			}
			continue
		}
		off = e.data + e.n
		switch e.id {
		case mkSeek:
			seeks = append(seeks, e)
		case mkCluster:
			if len(tracks) > 0 {
				each(e, cluster)
			}
		case mkTracks:
			var crc *ebml
			touched := false
			each(e, func(t ebml) {
				if t.id == mkCRC {
					crc = &t
				}
				if t.id != 0xAE {
					return
				}
				var number int64
				var kind string
				var private ebml
				packed := false
				each(t, func(f ebml) {
					switch f.id {
					case 0xD7:
						if b := src.Upto(f.data, min(f.n, 8)); len(b) > 0 {
							number = varint(b, len(b))
						}
					case 0x86:
						kind = strings.TrimRight(text(f), "\x00")
					case 0x63A2:
						private = f
					case 0x6D80:
						packed = true // samples are compressed or encrypted
					}
				})
				conf, err := src.Read(private.data, min(private.n, 1<<20))
				if err != nil || packed || len(conf) == 0 {
					return
				}
				conf = bytes.Clone(conf)
				changed := false
				switch kind {
				case "V_MPEG4/ISO/AVC":
					tracks[number] = avcCodec(conf)
				case "V_MPEGH/ISO/HEVC":
					tracks[number] = hevcCodec(conf)
					changed = sei.config(conf)
				case "A_VORBIS":
					changed = vorbisPrivate(c, conf)
				}
				if changed {
					pt.Set(private.data, conf)
					touched = true
				}
			})
			if crc != nil && touched {
				void(*crc)
			}
		case mkTags:
			n := len(c.Rep.Findings)
			each(e, func(tag ebml) {
				var simple func(ebml, int)
				simple = func(s ebml, depth int) {
					if depth > 16 {
						return // the whole block goes away regardless
					}
					var k, v string
					each(s, func(f ebml) {
						switch f.id {
						case 0x45A3:
							k = text(f)
						case 0x4487:
							v = text(f)
						case 0x4485:
							v = "binary data"
						case 0x67C8:
							simple(f, depth+1)
						}
					})
					if up := strings.ToUpper(k); k != "" && up != "DURATION" && !strings.HasPrefix(up, "NUMBER_OF_") && !strings.HasPrefix(up, "_STATISTICS") && up != "BPS" {
						meta.KV(c, "Tags", k, v)
					}
				}
				each(tag, func(s ebml) {
					if s.id == 0x67C8 {
						simple(s, 0)
					}
				})
			})
			if len(c.Rep.Findings) > n {
				void(e)
				gone["\x12\x54\xc3\x67"] = true
			}
		case mkInfo:
			var crc *ebml
			touched := false
			each(e, func(f ebml) {
				zero := func() { pt.Zero(f.data, f.n); touched = true }
				switch f.id {
				case mkCRC:
					crc = &f
				case 0x4D80, 0x5741: // mandatory: blanked, not removed
					if s := text(f); s != "" {
						meta.KV(c, "Info", map[uint32]string{0x4D80: "MuxingApp", 0x5741: "WritingApp"}[f.id], s)
						zero()
					}
				case 0x7BA9:
					if s := text(f); s != "" {
						meta.KV(c, "Info", "Title", s)
						void(f)
						touched = true
					}
				case 0x4461:
					c.Add(core.Finding{Rule: "privacy.date", Where: "Info"})
					void(f)
					touched = true
				case 0x7384:
					c.Add(core.Finding{Rule: "privacy.id", Where: "Info", Detail: "file name: " + text(f)})
					void(f)
					touched = true
				case 0x73A4:
					if len(bytes.Trim(src.Upto(f.data, f.n), "\x00")) > 0 {
						c.Add(core.Finding{Rule: "privacy.id", Where: "Info", Detail: "segment identifier"})
						void(f)
						touched = true
					}
				}
			})
			if crc != nil && touched {
				void(*crc)
			}
		case mkAttach:
			fonts, others := 0, 0
			var drop []ebml
			var crc *ebml
			each(e, func(a ebml) {
				if a.id == mkCRC {
					crc = &a
				}
				if a.id != 0x61A7 {
					return
				}
				var name, mime string
				var data ebml
				each(a, func(f ebml) {
					switch f.id {
					case 0x466E:
						name = text(f)
					case 0x4660:
						mime = text(f)
					case 0x465C:
						data = f
					}
				})
				if strings.Contains(mime, "font") || strings.HasSuffix(strings.ToLower(name), "tf") {
					fonts++ // subtitles need them
					return
				}
				others++
				if strings.Contains(mime, "c2pa") {
					if d, err := src.Read(data.data, data.n); err == nil {
						meta.Manifest(c, "attachment", d, noKeep(c))
					}
				} else {
					c.Add(core.Finding{Rule: "meta.tags", Where: "attachment", Detail: name + " " + mime, Bytes: a.n})
				}
				drop = append(drop, a)
			})
			if fonts == 0 && others > 0 {
				void(e)
				gone["\x19\x41\xa4\x69"] = true
			} else {
				for _, a := range drop {
					void(a)
				}
				if crc != nil && len(drop) > 0 {
					void(*crc)
				}
			}
		}
	}
	for _, s := range seeks { // drop index entries that point to removed parts
		var crc *ebml
		hit := false
		each(s, func(k ebml) {
			if k.id == mkCRC {
				crc = &k
			}
			if k.id != 0x4DBB {
				return
			}
			each(k, func(f ebml) {
				if f.id == 0x53AB && gone[string(src.Upto(f.data, min(f.n, 8)))] {
					void(k)
					hit = true
				}
			})
		})
		if hit && crc != nil {
			void(*crc)
		}
	}
	sei.report()
	return pt.Plan(src)
}

// vorbisPrivate blanks the comment header inside Vorbis setup data without
// changing its size: the empty vendor string takes up the slack.
func vorbisPrivate(c *core.Ctx, b []byte) bool {
	if len(b) < 3 || b[0] != 2 {
		return false
	}
	var size [2]int
	p := 1
	for i := range size {
		for p < len(b) {
			x := int(b[p])
			p++
			size[i] += x
			if x != 255 {
				break
			}
		}
	}
	p += size[0]
	if p > len(b) || size[1] > len(b)-p || size[1] < 16 {
		return false
	}
	h := b[p : p+size[1]]
	if string(h[:7]) != "\x03vorbis" {
		return false
	}
	n := len(c.Rep.Findings)
	vorbisComments(c, "Vorbis header", h[7:len(h)-1])
	if len(c.Rep.Findings) == n {
		return false
	}
	clear(h[7 : len(h)-1])
	binary.LittleEndian.PutUint32(h[7:], uint32(len(h)-7-1-8))
	return true
}
