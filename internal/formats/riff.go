package formats

import (
	"bytes"
	"encoding/binary"
	"strings"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
)

var riffInfo = map[string]string{
	"IARL": "Location", "IART": "Artist", "ICMS": "Commissioned", "ICMT": "Comment", "ICOP": "Copyright", "ICRD": "Date",
	"IENG": "Engineer", "IGNR": "Genre", "IKEY": "Keywords", "IMED": "Medium", "INAM": "Title", "IPRD": "Album", "ISBJ": "Subject",
	"ISFT": "Software", "ISRC": "Source", "ISRF": "SourceForm", "ITCH": "Creator", "ITRK": "Track", "IDIT": "Date",
}

var riffKeep = map[string]map[string]bool{
	"WEBP": {"VP8 ": true, "VP8L": true, "VP8X": true, "ANIM": true, "ANMF": true, "ALPH": true},
	"WAVE": {"fmt ": true, "data": true, "fact": true, "cue ": true, "smpl": true, "inst": true, "PEAK": true, "ds64": true, "plst": true, "JUNK": true, "junk": true, "PAD ": true, "chna": true},
	"AVI ": {"idx1": true, "JUNK": true},
	"AVIX": {"idx1": true, "JUNK": true},
}

type chunk struct {
	id    string
	off   int64 // of the chunk header
	n     int64 // payload size
	total int64 // header, payload and padding
}

func riffChunks(c *core.Ctx, off, end int64) (out []chunk, rest int64) {
	for off+8 <= end {
		h := c.Src.Upto(off, 8)
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		k := chunk{string(h[:4]), off, n, 8 + n + n&1}
		if off+8+n > end || n == 0xFFFFFFFF { // streamed files leave the size open
			k.n = end - off - 8
			k.total = end - off
			if k.id != "data" {
				c.Partial("RIFF chunk %q is cut short; it was kept as it is", core.Printable(k.id, 8))
				k.id = "cut!"
			}
		}
		k.total = min(k.total, end-off)
		if out = append(out, k); len(out) > 1<<20 {
			panic(core.ErrTooComplex)
		}
		off += k.total
	}
	return out, off
}

func processRIFF(c *core.Ctx) (*core.Plan, error) {
	src := c.Src
	h, err := src.Read(0, 12)
	if err != nil {
		return nil, err
	}
	form := string(h[8:12])
	// AVI indexes hold absolute offsets and RF64 keeps its sizes elsewhere, so
	// there metadata is blanked in place instead of being cut out.
	blank := form == "AVI " || string(h[:4]) != "RIFF"
	p := core.NewPlan(src)
	pos := int64(0)
	for pos+12 <= src.Size() {
		h := src.Upto(pos, 12)
		if pos > 0 && string(h[:4]) != "RIFF" {
			break
		}
		end := src.Size()
		if n := int64(binary.LittleEndian.Uint32(h[4:])); n != 0xFFFFFFFF && n > 0 && pos+8+n < end {
			end = pos + 8 + n + n&1
		}
		end = min(end, src.Size())
		if err := riffForm(c, p, pos, end, string(h[8:12]), blank); err != nil {
			return nil, err
		}
		pos = end
		if form != "AVI " {
			break
		}
	}
	if pos < src.Size() {
		if form == "AVI " {
			p.Copy(pos, src.Size()-pos)
		} else {
			trailer(c, pos)
		}
	}
	if c.Opt.Deep && form == "WEBP" {
		c.Warn("pixel watermark detection supports PNG, JPEG and GIF only")
	}
	return p, nil
}

func riffForm(c *core.Ctx, p *core.Plan, pos, end int64, form string, blank bool) error {
	src := c.Src
	chunks, rest := riffChunks(c, pos+12, end)
	head := bytes.Clone(src.Upto(pos, 12))
	keepSet := riffKeep[form]
	body := core.NewPlan(src)
	var flags []byte // VP8X payload
	exifKept, xmpKept := false, false
	for _, k := range chunks {
		read := func() []byte { d, _ := src.Read(k.off+8, k.n); return d }
		keep := keepSet[k.id] || k.id == "cut!"
		var lit []byte
		switch k.id {
		case "VP8X":
			if d := read(); len(d) >= 10 {
				flags = bytes.Clone(d[:10])
				raw := append(bytes.Clone(src.Upto(k.off, 8)), flags...)
				flags = raw[8:]
				body.Put(raw)
				body.Copy(k.off+18, k.total-18)
				continue
			}
		case "ICCP":
			keep = c.Opt.Keeps("icc")
			icc(c, k.id, keep)
			if !keep && flags != nil {
				flags[0] &^= 0x20
			}
		case "EXIF":
			d := bytes.TrimPrefix(read(), []byte("Exif\x00\x00"))
			if r := exif(c, k.id, d); r != nil {
				exifKept = true
				if keep = bytes.Equal(r, read()); !keep {
					lit = riffChunk("EXIF", r)
				}
			}
		case "XMP ", "_PMX", "aXML", "axml", "iXML", "XMP_":
			if d := read(); disclosed(c, d) {
				keep, xmpKept = true, true
				addDisclosed(c, "XMP chunk")
			} else {
				meta.XMP(c, strings.TrimSpace(k.id)+" chunk", d)
			}
		case "C2PA":
			act := c2paAction(c)
			keep = act == core.Keep
			meta.Manifest(c, "C2PA chunk", read(), act)
		case "id3 ", "ID3 ":
			id3Report(c, "id3 chunk", read())
		case "bext":
			bext(c, read())
		case "IDIT":
			c.Add(core.Finding{Rule: "privacy.date", Where: "IDIT", Detail: meta.Latin(read())})
		case "LIST":
			switch t := string(src.Upto(k.off+8, 4)); t {
			case "INFO":
				if d := read(); len(d) > 4 {
					infoList(c, d[4:])
				}
			case "adtl", "movi", "rec ":
				keep = true
			case "hdrl":
				keep = true
				if d := riffDates(c, k); d != nil {
					body.Copy(k.off, d.off-k.off)
					body.Put(blankChunk(d))
					body.Copy(d.off+d.total, k.off+k.total-d.off-d.total)
					continue
				}
			default:
				keep = form != "WEBP"
			}
		case "JUNK", "junk", "PAD ":
			if !src.Zeroed(k.off+8, k.n) {
				keep = false
				s := meta.Latin(src.Upto(k.off+8, min(k.n, 1<<16)))
				if cl := meta.Classify("padding", s); cl.Rule != "meta.comment" {
					meta.KV(c, k.id, "padding", s)
				} else {
					c.Add(core.Finding{Rule: "meta.unknown", Where: k.id, Detail: "unused space holds data", Bytes: k.n, Offset: k.off})
				}
			}
		default:
			if !keep && form == "AVI " || form == "AVIX" {
				keep = true
			} else if !keep {
				c.Add(core.Finding{Rule: "meta.unknown", Where: core.Printable(k.id, 8), Bytes: k.n, Offset: k.off})
			}
		}
		switch {
		case keep:
			body.Copy(k.off, k.total)
		case lit != nil:
			body.Put(lit)
		case blank:
			body.Put(blankChunk(&k))
		}
	}
	body.Copy(rest, end-rest)
	if form == "WEBP" {
		if c.Opt.Disclose != "" && !xmpKept {
			if flags == nil {
				if x := webpExtended(c.Src, chunks); x != nil {
					nb := core.NewPlan(src)
					nb.Put(x)
					flags = x[8:]
					for _, k := range chunks {
						if keepSet[k.id] {
							nb.Copy(k.off, k.total)
						}
					}
					body = nb
				}
			}
			if flags != nil {
				body.Put(riffChunk("XMP ", meta.DisclosureXMP(c.Opt.Disclose)))
				xmpKept = true
			}
		}
		if flags != nil {
			old := flags[0]
			flags[0] &^= 0x0C
			if exifKept {
				flags[0] |= 0x08
			}
			if xmpKept {
				flags[0] |= 0x04
			}
			if old != flags[0] && old&^0x0C == flags[0]&^0x0C && !riffHas(chunks, "EXIF", "XMP ") && c.Opt.Disclose == "" {
				flags[0] = old // a stale flag alone is not worth rewriting the file for
			}
		}
	}
	if !blank && body.Size()+12 != end-pos {
		binary.LittleEndian.PutUint32(head[4:], uint32(body.Size()+4))
	}
	if bytes.Equal(head, src.Upto(pos, 12)) {
		p.Copy(pos, 12)
	} else {
		p.Put(head)
	}
	p.Append(body)
	return nil
}

func riffHas(cs []chunk, ids ...string) bool {
	for _, k := range cs {
		for _, id := range ids {
			if k.id == id {
				return true
			}
		}
	}
	return false
}

func riffChunk(id string, d []byte) []byte {
	out := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(d)))
	out = append(out, d...)
	if len(d)&1 == 1 {
		out = append(out, 0)
	}
	return out
}

func blankChunk(k *chunk) []byte {
	out := make([]byte, k.total)
	copy(out, "JUNK")
	binary.LittleEndian.PutUint32(out[4:], uint32(k.n))
	return out
}

// riffDates finds the capture date some cameras store in the AVI header list.
func riffDates(c *core.Ctx, k chunk) *chunk {
	sub, _ := riffChunks(c, k.off+12, k.off+8+k.n)
	for i := range sub {
		if sub[i].id == "IDIT" {
			d, _ := c.Src.Read(sub[i].off+8, sub[i].n)
			c.Add(core.Finding{Rule: "privacy.date", Where: "IDIT", Detail: meta.Latin(d)})
			return &sub[i]
		}
	}
	return nil
}

func infoList(c *core.Ctx, b []byte) {
	for len(b) >= 8 {
		n := int(binary.LittleEndian.Uint32(b[4:]))
		if n < 0 || n > len(b)-8 {
			return
		}
		id := string(b[:4])
		name := riffInfo[id]
		if name == "" {
			name = id
		}
		meta.KV(c, "INFO "+core.Printable(id, 8), name, meta.Latin(b[8:8+n]))
		b = b[min(len(b), 8+n+n&1):]
	}
}

func bext(c *core.Ctx, b []byte) {
	if len(b) < 602 {
		c.Add(core.Finding{Rule: "meta.unknown", Where: "bext"})
		return
	}
	c.Add(core.Finding{Rule: "meta.comment", Where: "bext", Detail: "broadcast extension " + meta.Latin(b[:256]), Bytes: int64(len(b))})
	for _, f := range []struct {
		k      string
		lo, hi int
	}{{"Originator tool", 256, 288}, {"Originator reference", 288, 320}, {"Origination date", 320, 338}} {
		if v := strings.Trim(meta.Latin(b[f.lo:f.hi]), "\x00 "); v != "" {
			meta.KVNotable(c, "bext", f.k, v)
		}
	}
	if h := meta.Latin(b[602:]); h != "" {
		meta.KVNotable(c, "bext", "Encoder", h)
	}
}

// webpExtended builds the VP8X chunk that a simple WebP needs before it can
// carry metadata.
func webpExtended(src *core.Source, cs []chunk) []byte {
	for _, k := range cs {
		d := src.Upto(k.off+8, 10)
		if len(d) < 10 {
			continue
		}
		var w, h uint32
		var alpha byte
		switch k.id {
		case "VP8 ":
			w, h = uint32(binary.LittleEndian.Uint16(d[6:]))&0x3FFF, uint32(binary.LittleEndian.Uint16(d[8:]))&0x3FFF
		case "VP8L":
			v := binary.LittleEndian.Uint32(d[1:])
			w, h = v&0x3FFF+1, v>>14&0x3FFF+1
			if v>>28&1 == 1 {
				alpha = 0x10
			}
		default:
			continue
		}
		w, h = w-1, h-1
		return riffChunk("VP8X", []byte{alpha, 0, 0, 0, byte(w), byte(w >> 8), byte(w >> 16), byte(h), byte(h >> 8), byte(h >> 16)})
	}
	return nil
}
