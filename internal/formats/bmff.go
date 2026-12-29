package formats

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
)

var be = binary.BigEndian

const (
	uuidC2PA = "\xd8\xfe\xc3\xd6\x1b\x0e\x48\x3c\x92\x97\x58\x28\x87\x7e\xc4\x81"
	uuidXMP  = "\xbe\x7a\xcf\xcb\x97\xa9\x42\xe8\x9c\x71\x99\x94\x91\xe3\xaf\xac"
)

// Boxes that streaming players and DRM systems need.
var uuidKeep = map[string]bool{
	"\xa2\x39\x4f\x52\x5a\x9b\x4f\x14\xa2\x44\x6c\x42\x7c\x64\x8d\xf4": true,
	"\x89\x74\xdb\xce\x7b\xe7\x4c\x51\x84\xf9\x71\x48\xf9\x88\x25\x54": true,
	"\xd0\x8a\x4f\x18\x10\xf3\x4a\x82\xb6\xc8\x32\xd8\xab\xa1\x83\xd3": true,
	"\x6d\x1d\x9b\x05\x42\xd5\x44\xe6\x80\xe2\x14\x1d\xaf\xf7\x57\xb2": true,
	"\xd4\x80\x7e\xf2\xca\x39\x46\x95\x8e\x54\x26\xcb\x9e\x46\xa7\x9f": true,
}

func bmffKind(h []byte) *Format {
	n := min(int(be.Uint32(h)), len(h))
	if n >= 12 {
		for i := 8; i+4 <= n; i += 4 {
			if i == 12 {
				continue
			}
			switch string(h[i : i+4]) {
			case "heic", "heix", "heim", "heis", "hevc", "hevx", "mif1", "msf1", "avif", "avis", "mif2":
				return fHEIF
			case "jxl ":
				return fJXL
			}
		}
	}
	return fMP4
}

type bmffBox struct {
	typ      string
	off, n   int64
	hdr      int64
	usertype string
	cut      bool
}

// fileBoxes lists the top-level boxes. Bytes that do not form a box are
// returned as rest.
func fileBoxes(src *core.Source) (out []bmffBox, rest int64) {
	off := int64(0)
	for off+8 <= src.Size() {
		h := src.Upto(off, 32)
		b := bmffBox{typ: string(h[4:8]), off: off, n: int64(be.Uint32(h)), hdr: 8}
		for _, x := range h[4:8] {
			if x < 0x20 || x > 0x7E && x != 0xA9 {
				return out, off
			}
		}
		switch b.n {
		case 0:
			b.n = src.Size() - off
		case 1:
			if len(h) < 16 {
				return out, off
			}
			b.n, b.hdr = int64(be.Uint64(h[8:])), 16
		}
		if b.n < b.hdr {
			return out, off
		}
		if b.typ == "uuid" && int64(len(h)) >= b.hdr+16 {
			b.usertype = string(h[b.hdr : b.hdr+16])
		}
		if b.n > src.Size()-off {
			b.n, b.cut = src.Size()-off, true
		}
		if out = append(out, b); len(out) > 1<<20 {
			panic(core.ErrTooComplex)
		}
		off += b.n
	}
	return out, off
}

// memBoxes iterates over child boxes held in memory.
func memBoxes(b []byte, fn func(typ string, whole, body []byte)) (rest []byte) {
	for len(b) >= 8 {
		n, h := uint64(be.Uint32(b)), uint64(8)
		if n == 1 && len(b) >= 16 {
			n, h = be.Uint64(b[8:]), 16
		} else if n == 0 {
			n = uint64(len(b))
		}
		if n < h || n > uint64(len(b)) {
			break
		}
		fn(string(b[4:8]), b[:n], b[h:n])
		b = b[n:]
	}
	return b
}

func makeBox(typ string, body []byte) []byte {
	out := be.AppendUint32(make([]byte, 0, 8+len(body)), uint32(8+len(body)))
	return append(append(out, typ...), body...)
}

func freeBox(n int) []byte {
	b := make([]byte, n)
	be.PutUint32(b, uint32(n))
	copy(b[4:], "free")
	return b
}

type bmff struct {
	c     *core.Ctx
	src   *core.Source
	blank bool // replace dropped boxes with free space instead of cutting them
	dates bool
	quick bool
	// overwrites inside mdat, in source offsets
	media core.Patches
	sei   seiScan
	frag  map[uint32]fragTrack
}

// topKeep lists the boxes players use at the top level of a file.
var topKeep = map[string]bool{"ftyp": true, "styp": true, "mdat": true, "imda": true, "wide": true, "sidx": true, "ssix": true, "mfra": true, "emsg": true, "prft": true, "pdin": true, "meco": true}

var errRetryBlank = errors.New("offsets cannot be rewritten")

func processBMFF(c *core.Ctx) (*core.Plan, error) {
	before := len(c.Rep.Findings)
	warns := len(c.Rep.Warnings)
	p, err := (&bmff{c: c, src: c.Src}).run()
	if errors.Is(err, errRetryBlank) {
		c.Rep.Findings, c.Rep.C2PA = c.Rep.Findings[:before], nil
		c.Rep.Warnings = c.Rep.Warnings[:warns]
		p, err = (&bmff{c: c, src: c.Src, blank: true}).run()
	}
	return p, err
}

func (w *bmff) run() (*core.Plan, error) {
	c, src := w.c, w.src
	w.sei = seiScan{c: c, src: src, media: &w.media}
	boxes, rest := fileBoxes(src)
	if len(boxes) == 0 {
		return nil, core.Malformed("no ISO media boxes")
	}
	for _, b := range boxes {
		switch b.typ {
		case "moof", "sidx", "mfra", "ssix":
			w.blank = true // fragmented files are full of relative offsets
		case "ftyp":
			w.quick = string(src.Upto(b.off+b.hdr, 4)) == "qt  "
		}
	}
	type out struct {
		b    bmffBox
		lit  []byte // replacement
		drop bool
	}
	var outs []out
	for _, b := range boxes {
		o := out{b: b}
		if b.cut {
			c.Partial("box %q is cut short: the file looks incomplete", b.typ)
			outs = append(outs, o)
			continue
		}
		read := func() ([]byte, error) { return src.Read(b.off+b.hdr, b.n-b.hdr) }
		switch b.typ {
		case "uuid":
			switch {
			case b.usertype == uuidC2PA:
				o.drop = w.c2paBox(b)
			case b.usertype == uuidXMP:
				o.drop = true
				d, err := read()
				if err != nil {
					return nil, err
				}
				meta.XMP(c, "XMP box", d[16:])
			case uuidKeep[b.usertype]:
			default:
				o.drop = true
				d := src.Upto(b.off+b.hdr+16, min(b.n-b.hdr-16, 4096))
				c.Add(core.Finding{Rule: "meta.unknown", Where: "uuid box", Detail: fmt.Sprintf("%x", b.usertype), Tool: meta.Tool(meta.Latin(d), false), Bytes: b.n, Offset: b.off})
			}
		case "jumb", "c2pa":
			d, err := read()
			if err != nil {
				return nil, err
			}
			if b.typ == "jumb" {
				d, _ = src.Read(b.off, b.n)
			}
			act := c2paAction(c)
			o.drop = act == core.Remove
			meta.Manifest(c, b.typ+" box", d, act)
		case "free", "skip":
			if !src.Zeroed(b.off+b.hdr, b.n-b.hdr) {
				d := src.Upto(b.off+b.hdr, min(b.n-b.hdr, 1<<16))
				o.drop = true
				c.Add(core.Finding{Rule: "meta.unknown", Where: b.typ + " box", Detail: "unused space holds data", Tool: meta.Tool(meta.Latin(d), false), Bytes: b.n, Offset: b.off})
			}
		case "udta":
			d, err := read()
			if err != nil {
				return nil, err
			}
			w.udta("udta", d)
			o.drop = true
		case "moov", "moof":
			d, err := src.Read(b.off, b.n)
			if err != nil {
				return nil, err
			}
			if b.typ == "moov" {
				w.frag = fragTracks(d)
			} else {
				w.sei.fragment(d, b.off, w.frag)
			}
			n := w.container(d, b.typ, 0)
			if !bytes.Equal(n, d) {
				o.lit = n
			}
		case "meta":
			d, err := src.Read(b.off, b.n)
			if err != nil {
				return nil, err
			}
			n, err := w.metaBox(d, true, "")
			if err != nil {
				return nil, err
			}
			if n == nil {
				o.drop = true
			} else if !bytes.Equal(n, d) {
				o.lit = n
			}
		default:
			if !topKeep[b.typ] {
				o.drop = true
				d := src.Upto(b.off+b.hdr, min(b.n-b.hdr, 4096))
				c.Add(core.Finding{Rule: "meta.unknown", Where: core.Printable(b.typ, 8) + " box", Detail: meta.Latin(d[:min(len(d), 80)]), Tool: meta.Tool(meta.Latin(d), false), Bytes: b.n, Offset: b.off})
			}
		}
		outs = append(outs, o)
	}

	// Work out how far each source box moves.
	type move struct{ from, to, delta int64 }
	var moves []move
	pos := int64(0)
	for _, o := range outs {
		size := o.b.n
		switch {
		case o.drop && !w.blank:
			size = 0
		case o.lit != nil:
			size = int64(len(o.lit))
		}
		moves = append(moves, move{o.b.off, o.b.off + o.b.n, pos - o.b.off})
		pos += size
	}
	delta := func(off int64) int64 {
		i := sort.Search(len(moves), func(i int) bool { return moves[i].to > off })
		if i < len(moves) && off >= moves[i].from {
			return moves[i].delta
		}
		return 0
	}
	shifted := false
	for _, m := range moves {
		shifted = shifted || m.delta != 0
	}

	media, err := w.media.Plan(src)
	if err != nil {
		return nil, err
	}
	p := core.NewPlan(src)
	for _, o := range outs {
		if shifted && (o.b.typ == "moov" || o.b.typ == "meta") && !o.drop {
			if o.lit == nil {
				d, err := src.Read(o.b.off, o.b.n)
				if err != nil {
					return nil, err
				}
				o.lit = bytes.Clone(d)
			}
			if !shiftOffsets(o.lit, delta) {
				if w.blank {
					return nil, core.Malformed("media offsets are inconsistent")
				}
				return nil, errRetryBlank
			}
		}
		switch {
		case o.drop && w.blank:
			p.Put(freeBox(int(min(o.b.n, 1<<30))))
		case o.drop:
		case o.lit != nil:
			p.Put(o.lit)
		default:
			p.Append(media.Range(o.b.off, o.b.n))
		}
	}
	p.Copy(rest, src.Size()-rest)
	if rest < src.Size() {
		c.Partial("%d bytes after the last box were kept as they are", src.Size()-rest)
	}
	w.sei.report()
	return p, nil
}

func (w *bmff) c2paBox(b bmffBox) bool {
	d, err := w.src.Read(b.off+b.hdr+16, b.n-b.hdr-16)
	if err != nil || len(d) < 5 {
		return true
	}
	act := c2paAction(w.c)
	purpose, data, _ := bytes.Cut(d[4:], []byte{0})
	switch string(purpose) {
	case "manifest", "original":
		if len(data) > 8 {
			data = data[8:]
		}
		fallthrough
	case "update":
		meta.Manifest(w.c, "C2PA uuid box", data, act)
	default:
		w.c.Add(core.Finding{Rule: "c2pa.manifest", Severity: core.Medium, Action: act, Where: "C2PA uuid box", Detail: string(purpose) + " data", Bytes: b.n})
	}
	return act == core.Remove
}

var bmffContainers = map[string]bool{"moov": true, "trak": true, "mdia": true, "minf": true, "stbl": true, "moof": true, "traf": true}

// container rebuilds a box tree held in memory, box header included.
func (w *bmff) container(b []byte, path string, depth int) []byte {
	if depth > 16 {
		panic(core.ErrTooComplex)
	}
	hdr := 8
	if be.Uint32(b) == 1 {
		hdr = 16
	}
	out := bytes.Clone(b[:hdr])
	drop := func(whole []byte) {
		if w.blank {
			out = append(out, freeBox(len(whole))...)
		}
	}
	tail := memBoxes(b[hdr:], func(typ string, whole, body []byte) {
		at := path + "/" + strings.ReplaceAll(typ, "\xa9", "©")
		switch {
		case typ == "trak":
			if kind := telemetry(whole); kind != "" {
				w.c.Add(core.Finding{Rule: "privacy.location", Severity: core.Medium, Where: "track", Detail: "timed metadata track (" + kind + "): may hold location or motion data", Bytes: w.blankTrack(whole)})
				drop(whole)
				return
			}
			s := readSamples(whole)
			s.each(func(off, n int64) bool {
				w.sei.sample(s.codec(), off, n)
				return true
			})
			out = append(out, w.container(whole, at, depth+1)...)
		case bmffContainers[typ]:
			out = append(out, w.container(whole, at, depth+1)...)
		case typ == "udta":
			if keep := w.udta(at, body); keep != nil && !w.blank {
				out = append(out, makeBox("udta", keep)...)
			} else if keep != nil && bytes.Equal(keep, body) {
				out = append(out, whole...)
			} else {
				drop(whole)
			}
		case typ == "meta":
			if n, _ := w.metaBox(whole, false, at); n == nil {
				drop(whole)
			} else {
				out = append(out, whole...)
			}
		case typ == "uuid" && len(body) >= 16 && !uuidKeep[string(body[:16])]:
			if string(body[:16]) == uuidXMP {
				meta.XMP(w.c, at, body[16:])
			} else {
				w.c.Add(core.Finding{Rule: "meta.unknown", Where: at, Bytes: int64(len(whole))})
			}
			drop(whole)
		case (typ == "mvhd" || typ == "tkhd" || typ == "mdhd") && len(body) >= 20:
			n := bytes.Clone(whole)
			d := n[len(whole)-len(body):]
			size := 4
			if d[0] == 1 {
				size = 8
			}
			stamp := d[4 : 4+2*size]
			if len(bytes.Trim(stamp, "\x00")) > 0 {
				if !w.dates {
					w.dates = true
					v := uint64(be.Uint32(stamp))
					if size == 8 {
						v = be.Uint64(stamp)
					}
					s := ""
					if v > 2082844800 && v < 1<<33 { // seconds since 1904
						s = time.Unix(int64(v)-2082844800, 0).UTC().Format(time.RFC3339)
					}
					w.c.Add(core.Finding{Rule: "privacy.date", Where: at, Detail: s})
				}
				clear(stamp)
			}
			out = append(out, n...)
		case typ == "hdlr" && len(body) > 24:
			n := bytes.Clone(whole)
			name := n[len(whole)-len(body)+24:]
			if s := strings.TrimFunc(meta.Latin(name), func(r rune) bool { return r < 0x20 }); meta.Tool(s, true) != "" {
				meta.KV(w.c, at, "handler_name", s)
				clear(name)
			}
			out = append(out, n...)
		case typ == "gps ":
			w.dashcam(body)
			w.c.Add(core.Finding{Rule: "privacy.location", Where: at, Detail: "route recorded by a dash camera", Bytes: int64(len(whole))})
			drop(whole)
		case typ == "stsd":
			out = append(out, w.stsd(whole, at)...)
		default:
			out = append(out, whole...)
		}
	})
	out = append(out, tail...)
	if hdr == 16 {
		be.PutUint64(out[8:], uint64(len(out)))
	} else {
		be.PutUint32(out, uint32(len(out)))
	}
	return out
}

// dashcam blanks the position records that a dash camera index points to.
func (w *bmff) dashcam(index []byte) {
	for i := 8; i+8 <= len(index); i += 8 {
		w.c.Spend(64)
		off, n := int64(be.Uint32(index[i:])), int64(be.Uint32(index[i+4:]))
		if n > 16 && n <= w.src.Size()-off && string(w.src.Upto(off+4, 8)) == "freeGPS " {
			w.media.Zero(off+8, n-8)
		}
	}
}

// stsd blanks the compressor name that encoders leave in video sample entries.
func (w *bmff) stsd(whole []byte, at string) []byte {
	n := bytes.Clone(whole)
	if len(n) < 16 {
		return n
	}
	memBoxes(n[16:], func(typ string, e, body []byte) {
		if len(body) < 78 || !videoEntry[typ] {
			return
		}
		memBoxes(body[78:], func(k string, _, v []byte) {
			if k == "hvcC" {
				w.sei.config(v)
			}
		})
		name := body[42:74]
		l := int(name[0])
		if l == 0 || l > 31 {
			return
		}
		if s := strings.TrimSpace(meta.Latin(name[1 : 1+l])); s != "" {
			meta.KV(w.c, at, "Encoder", s)
			clear(name)
		}
	})
	return n
}

var videoEntry = map[string]bool{"avc1": true, "avc3": true, "hvc1": true, "hev1": true, "vp08": true, "vp09": true, "av01": true, "mp4v": true, "dvh1": true, "dvhe": true, "s263": true}

var ilstKeep = map[string]bool{"\xa9nam": true, "\xa9ART": true, "aART": true, "\xa9alb": true, "\xa9gen": true, "gnre": true, "trkn": true, "disk": true, "covr": true, "\xa9day": true, "cpil": true, "pgap": true}

var ilstNames = map[string]string{
	"\xa9nam": "Title", "\xa9ART": "Artist", "aART": "Album artist", "\xa9alb": "Album", "\xa9gen": "Genre", "gnre": "Genre", "\xa9day": "Date",
	"\xa9too": "Encoder", "\xa9swr": "Software", "\xa9cmt": "Comment", "\xa9des": "Description", "desc": "Description", "\xa9xyz": "Location",
	"\xa9mak": "Make", "\xa9mod": "Model", "\xa9cpy": "Copyright", "cprt": "Copyright", "\xa9enc": "Encoded by", "\xa9aut": "Author",
	"covr": "Cover", "trkn": "Track", "disk": "Disk", "\xa9wrt": "Composer", "\xa9lyr": "Lyrics", "loci": "Location", "\xa9inf": "Information",
	"auth": "Author", "titl": "Title", "dscp": "Description", "\xa9gen ": "Genre", "ownr": "Owner", "apID": "Account", "purd": "Date",
}

// udta reports user data. It returns the part to keep, or nil.
func (w *bmff) udta(at string, body []byte) (keep []byte) {
	n := 0
	memBoxes(body, func(typ string, whole, d []byte) {
		n++
		where := at + "/" + strings.ReplaceAll(typ, "\xa9", "©")
		switch {
		case typ == "meta":
			if w.c.Opt.Keeps("tags") {
				if k := w.keepTags(d); k != nil {
					keep = append(keep, k...)
				}
			}
			w.metaBox(whole, false, where)
		case typ == "XMP_":
			meta.XMP(w.c, where, d)
		case typ == "name" || strings.TrimLeft(string(d), "\x00") == "":
			// QuickTime track names and empty atoms: dropped with the rest
			if s := meta.Latin(d); s != "" {
				meta.KV(w.c, where, "Title", s)
			}
		default:
			name := ilstNames[typ]
			if name == "" {
				name = strings.ReplaceAll(typ, "\xa9", "©")
			}
			meta.KV(w.c, where, name, udtaText(typ, d))
		}
	})
	if n == 0 && len(bytes.Trim(body, "\x00")) > 0 {
		w.c.Add(core.Finding{Rule: "meta.unknown", Where: at, Bytes: int64(len(body))})
	}
	if n == 0 && keep == nil {
		return body // an empty udta reveals nothing
	}
	return keep
}

func udtaText(typ string, d []byte) string {
	if typ[0] == 0xA9 && len(d) >= 4 { // QuickTime: length, language, text
		if n := int(be.Uint16(d)); n <= len(d)-4 {
			return meta.Latin(d[4 : 4+n])
		}
	}
	if len(d) > 4 && be.Uint32(d) == 0 { // 3GPP full box
		d = d[4:]
		if len(d) > 2 {
			d = d[2:]
		}
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 {
			return ' '
		}
		return r
	}, meta.Latin(d[:min(len(d), 4096)]))
}

func metaChildren(body []byte) []byte {
	if len(body) >= 12 && string(body[8:12]) == "hdlr" {
		return body[4:] // ISO full box; QuickTime has no version field
	}
	return body
}

// keepTags rebuilds an iTunes tag list with the descriptive entries only.
func (w *bmff) keepTags(body []byte) []byte {
	var hdlr, list []byte
	memBoxes(metaChildren(body), func(typ string, whole, d []byte) {
		switch typ {
		case "hdlr":
			hdlr = whole
		case "ilst":
			memBoxes(d, func(t string, item, v []byte) {
				if ilstKeep[t] && !strings.HasPrefix(meta.Classify("text", ilstValue(v)).Rule, "ai.") {
					list = append(list, item...)
				}
			})
		}
	})
	if hdlr == nil || list == nil {
		return nil
	}
	return makeBox("meta", append(append([]byte{0, 0, 0, 0}, hdlr...), makeBox("ilst", list)...))
}

func ilstValue(d []byte) (v string) {
	memBoxes(d, func(t string, _, x []byte) {
		if t == "data" && len(x) >= 8 {
			switch be.Uint32(x) {
			case 13, 14, 27:
				v = "picture"
			case 0, 21, 22:
				v = fmt.Sprintf("%x", x[8:min(len(x), 24)])
				if s := meta.Latin(x[8:]); be.Uint32(x) == 0 && len(s) > 8 {
					v = s
				}
			default:
				v = meta.Latin(x[8:])
			}
		}
	})
	return v
}

// metaBox handles a meta box, header included. It returns nil when the box
// should be dropped, or its replacement.
func (w *bmff) metaBox(b []byte, top bool, at string) ([]byte, error) {
	hdr := 8
	if be.Uint32(b) == 1 {
		hdr = 16
	}
	body := metaChildren(b[hdr:])
	handler := ""
	var keys []string
	items := false
	memBoxes(body, func(typ string, _, d []byte) {
		switch typ {
		case "hdlr":
			if len(d) >= 12 {
				handler = string(d[8:12])
			}
		case "iloc", "iinf", "pitm":
			items = true
		case "keys":
			if len(d) < 8 {
				return
			}
			memBoxes(d[8:], func(_ string, _, k []byte) { keys = append(keys, string(k)) })
		}
	})
	if items && (handler == "pict" || handler == "") {
		if !top {
			return b, nil
		}
		return w.itemMeta(b, hdr)
	}
	if at == "" {
		at = "meta"
	}
	n := 0
	memBoxes(body, func(typ string, _, d []byte) {
		switch typ {
		case "ilst":
			memBoxes(d, func(t string, item, v []byte) {
				n++
				name := ilstNames[t]
				if i := int(be.Uint32(item[4:])); i >= 1 && i <= len(keys) {
					name = keys[i-1]
				}
				val := ilstValue(v)
				if t == "----" {
					memBoxes(v, func(t string, _, x []byte) {
						if t == "name" && len(x) > 4 {
							name = string(x[4:])
						}
					})
				}
				if name == "" {
					name = strings.ReplaceAll(core.Printable(meta.Latin([]byte(t)), 12), "\xa9", "©")
				}
				if ilstKeep[t] && w.c.Opt.Keeps("tags") && !w.blank && !strings.HasPrefix(meta.Classify("text", val).Rule, "ai.") {
					w.c.With(core.Keep, func() { meta.KV(w.c, at, name, val) })
				} else {
					meta.KV(w.c, at, name, val)
				}
			})
		case "ID32":
			n++
			if len(d) > 6 {
				id3Report(w.c, at+"/ID32", d[6:])
			}
		case "xml ", "bxml":
			n++
			meta.XMP(w.c, at+"/xml", d[min(4, len(d)):])
		}
	})
	if n == 0 && top {
		w.c.Add(core.Finding{Rule: "meta.unknown", Where: at, Detail: handler, Bytes: int64(len(b))})
	}
	return nil, nil
}

type iloc struct {
	id     uint32
	method byte
	base   int64
	baseAt int // position of the base offset in the box, for patching
	baseN  int
	ext    []ilocExt
	raw    []byte
}

type ilocExt struct {
	off, n int64
	at     int
}

type ilocBox struct {
	ver               byte
	offN, lenN, baseN int
	idxN              int
	items             []iloc
	countAt, itemsAt  int
}

func varint(b []byte, n int) int64 {
	var v uint64
	for _, x := range b[:n] {
		v = v<<8 | uint64(x)
	}
	return int64(v)
}

// parseIloc reads an item location box body.
func parseIloc(d []byte) (l ilocBox, ok bool) {
	defer func() { // every index below is attacker controlled
		if recover() != nil {
			ok = false
		}
	}()
	l.ver = d[0]
	l.offN, l.lenN, l.baseN = int(d[4]>>4), int(d[4]&15), int(d[5]>>4)
	if l.ver > 0 {
		l.idxN = int(d[5] & 15)
	}
	for _, n := range []int{l.offN, l.lenN, l.baseN, l.idxN} {
		if n != 0 && n != 4 && n != 8 {
			return l, false
		}
	}
	if l.offN+l.lenN+l.idxN == 0 {
		return l, false // extents without size or place could repeat for free
	}
	p := 6
	l.countAt = p
	idn := 2
	if l.ver == 2 {
		idn = 4
	}
	count := varint(d[p:], idn)
	p += idn
	l.itemsAt = p
	for i := int64(0); i < count; i++ {
		start := p
		it := iloc{id: uint32(varint(d[p:], idn))}
		p += idn
		if l.ver > 0 {
			it.method = d[p+1] & 15
			p += 2
		}
		p += 2 // data reference index
		it.base, it.baseAt, it.baseN = varint(d[p:], l.baseN), p, l.baseN
		p += l.baseN
		n := int(be.Uint16(d[p:]))
		p += 2
		for range n {
			p += l.idxN
			e := ilocExt{off: varint(d[p:], l.offN), at: p}
			p += l.offN
			e.n = varint(d[p:], l.lenN)
			p += l.lenN
			it.ext = append(it.ext, e)
		}
		it.raw = d[start:p]
		l.items = append(l.items, it)
	}
	return l, true
}

// itemMeta removes EXIF and XMP items from a HEIF or AVIF item list.
func (w *bmff) itemMeta(b []byte, hdr int) ([]byte, error) {
	c := w.c
	skip := len(b) - hdr - len(metaChildren(b[hdr:]))
	body := b[hdr+skip:]
	drop := map[uint32]string{}
	var loc ilocBox
	locOK := false
	var idat []byte
	memBoxes(body, func(typ string, whole, d []byte) {
		switch typ {
		case "iinf":
			if len(d) < 6 {
				return
			}
			at := 6
			if d[0] != 0 {
				at = 8
			}
			memBoxes(d[min(at, len(d)):], func(t string, _, e []byte) {
				if t != "infe" || len(e) < 12 || e[0] < 2 {
					return
				}
				id, p := uint32(be.Uint16(e[4:])), 8
				if e[0] == 3 {
					id, p = be.Uint32(e[4:]), 10
				}
				if len(e) < p+4 {
					return
				}
				kind := string(e[p : p+4])
				_, rest, _ := bytes.Cut(e[p+4:], []byte{0})
				ct, _, _ := bytes.Cut(rest, []byte{0})
				switch {
				case kind == "Exif":
					drop[id] = "exif"
				case kind == "mime" && strings.Contains(string(ct), "rdf+xml"):
					drop[id] = "xmp"
				case kind == "mime":
					drop[id] = "mime " + string(ct)
				case kind == "jumb":
					drop[id] = "jumb"
				}
			})
		case "iloc":
			loc, locOK = parseIloc(d)
		case "idat":
			idat = d
		}
	})
	if !locOK {
		return b, nil
	}
	for _, it := range loc.items {
		kind := drop[it.id]
		if kind == "" {
			continue
		}
		var data []byte
		for _, e := range it.ext {
			switch it.method {
			case 0:
				d, err := w.src.Read(it.base+e.off, e.n)
				if err != nil {
					return nil, err
				}
				data = append(data, d...)
				w.media.Zero(it.base+e.off, e.n)
			case 1:
				if o := it.base + e.off; o >= 0 && e.n >= 0 && o+e.n <= int64(len(idat)) {
					data = append(data, idat[o:o+e.n]...)
				}
			}
		}
		c.Spend(int64(len(data)))
		if len(bytes.Trim(data, "\x00")) == 0 {
			continue // blanked by an earlier cleaning
		}
		switch {
		case kind == "exif":
			if len(data) > 4 {
				if o := int64(be.Uint32(data)) + 4; o < int64(len(data)) {
					data = data[o:]
				}
			}
			meta.Exif(c, "EXIF item", bytes.TrimPrefix(data, []byte("Exif\x00\x00")))
		case kind == "xmp":
			meta.XMP(c, "XMP item", data)
		case kind == "jumb":
			meta.Manifest(c, "JUMBF item", data, noKeep(c))
		default:
			c.Add(core.Finding{Rule: "meta.unknown", Where: "item", Detail: kind, Bytes: int64(len(data))})
		}
	}
	if len(drop) == 0 {
		return b, nil
	}
	if w.blank {
		// Same-size rewrite is not possible for item tables; the item bytes are
		// zeroed, which removes the information itself.
		return b, nil
	}
	out := bytes.Clone(b[:hdr+skip])
	memBoxes(body, func(typ string, whole, d []byte) {
		switch typ {
		case "iinf":
			at := 6
			if d[0] != 0 {
				at = 8
			}
			n := bytes.Clone(d[:at])
			count := 0
			memBoxes(d[at:], func(t string, inf, e []byte) {
				id := uint32(be.Uint16(e[4:]))
				if e[0] == 3 {
					id = be.Uint32(e[4:])
				}
				if drop[id] == "" || e[0] < 2 {
					n = append(n, inf...)
					count++
				}
			})
			if at == 6 {
				be.PutUint16(n[4:], uint16(count))
			} else {
				be.PutUint32(n[4:], uint32(count))
			}
			out = append(out, makeBox(typ, n)...)
		case "iloc":
			n := bytes.Clone(d[:loc.itemsAt])
			count := 0
			for _, it := range loc.items {
				if drop[it.id] == "" {
					n = append(n, it.raw...)
					count++
				}
			}
			if loc.ver == 2 {
				be.PutUint32(n[loc.countAt:], uint32(count))
			} else {
				be.PutUint16(n[loc.countAt:], uint16(count))
			}
			out = append(out, makeBox(typ, n)...)
		case "iref":
			n := bytes.Clone(d[:4])
			memBoxes(d[4:], func(_ string, ref, r []byte) {
				idn := 2
				if d[0] == 1 {
					idn = 4
				}
				if len(r) < 2*idn+2 {
					return
				}
				gone := drop[uint32(varint(r, idn))] != ""
				for p := idn + 2; p+idn <= len(r); p += idn {
					gone = gone || drop[uint32(varint(r[p:], idn))] != ""
				}
				if !gone {
					n = append(n, ref...)
				}
			})
			if len(n) > 4 {
				out = append(out, makeBox(typ, n)...)
			}
		case "idat":
			n := bytes.Clone(whole)
			for _, it := range loc.items {
				if drop[it.id] != "" && it.method == 1 {
					for _, e := range it.ext {
						if o := it.base + e.off; o >= 0 && e.n >= 0 && o+e.n <= int64(len(d)) {
							clear(n[int64(len(whole)-len(d))+o:][:e.n])
						}
					}
				}
			}
			out = append(out, n...)
		default:
			out = append(out, whole...)
		}
	})
	if hdr == 16 {
		be.PutUint64(out[8:], uint64(len(out)))
	} else {
		be.PutUint32(out, uint32(len(out)))
	}
	return out, nil
}

// shiftOffsets rewrites the absolute file offsets of a moov or meta box after
// other boxes moved.
func shiftOffsets(b []byte, delta func(int64) int64) bool {
	ok := true
	var walk func(b []byte, depth int)
	walk = func(b []byte, depth int) {
		if depth > 20 {
			ok = false
			return
		}
		memBoxes(b, func(typ string, _, d []byte) {
			switch {
			case bmffContainers[typ]:
				walk(d, depth+1)
			case typ == "meta":
				walk(metaChildren(d), depth+1)
			case typ == "stco" && len(d) >= 8:
				for i, n := 0, int(be.Uint32(d[4:])); i < n && 12+4*i <= len(d); i++ {
					o := int64(be.Uint32(d[8+4*i:]))
					be.PutUint32(d[8+4*i:], uint32(o+delta(o)))
				}
			case typ == "co64" && len(d) >= 8:
				for i, n := 0, int(be.Uint32(d[4:])); i < n && 16+8*i <= len(d); i++ {
					o := int64(be.Uint64(d[8+8*i:]))
					be.PutUint64(d[8+8*i:], uint64(o+delta(o)))
				}
			case typ == "iloc":
				l, good := parseIloc(d)
				if !good {
					ok = false
					return
				}
				put := func(at, n int, v int64) {
					if v < 0 {
						ok = false
						return
					}
					if n == 4 {
						be.PutUint32(d[at:], uint32(v))
					} else {
						be.PutUint64(d[at:], uint64(v))
					}
				}
				for _, it := range l.items {
					if it.method != 0 || len(it.ext) == 0 {
						continue
					}
					first := delta(it.base + it.ext[0].off)
					same := true
					for _, e := range it.ext {
						same = same && delta(it.base+e.off) == first
					}
					switch {
					case first == 0 && same:
					case same && it.baseN > 0 && it.base+first >= 0 && it.base > 0:
						put(it.baseAt, it.baseN, it.base+first)
					case l.offN > 0:
						for _, e := range it.ext {
							put(e.at, l.offN, e.off+delta(it.base+e.off))
						}
					default:
						ok = false
					}
				}
			}
		})
	}
	walk(b, 0)
	return ok
}

func processJXL(c *core.Ctx) (*core.Plan, error) {
	src := c.Src
	if string(src.Upto(0, 2)) == "\xff\x0a" {
		return core.Identity(src), nil // bare codestream: no room for metadata
	}
	boxes, rest := fileBoxes(src)
	p := core.NewPlan(src)
	described := false
	for _, x := range boxes {
		described = described || x.typ == "Exif" || x.typ == "xml " || x.typ == "brob"
	}
	for _, b := range boxes {
		read := func() []byte { d, _ := src.Read(b.off+b.hdr, b.n-b.hdr); return d }
		keep := false
		switch b.typ {
		case "JXL ", "ftyp", "jxlc", "jxlp", "jxll", "jxli", "jhgm":
			keep = true
		case "jbrd":
			keep = !described
			if !keep {
				c.Add(core.Finding{Rule: "meta.unknown", Where: "jbrd box", Detail: "data to rebuild the original JPEG, metadata included", Bytes: b.n})
			}
		case "Exif":
			if d := read(); len(d) > 4 {
				meta.Exif(c, "Exif box", d[min(int64(len(d)), 4+int64(be.Uint32(d))):])
			}
		case "xml ":
			meta.XMP(c, "xml box", read())
		case "jumb":
			act := c2paAction(c)
			keep = act == core.Keep
			d, _ := src.Read(b.off, b.n)
			meta.Manifest(c, "jumb box", d, act)
		case "brob":
			rule := map[string]string{"Exif": "meta.exif", "xml ": "meta.xmp", "jumb": "c2pa.manifest"}[string(src.Upto(b.off+b.hdr, 4))]
			if rule == "" {
				rule = "meta.unknown"
			}
			c.Add(core.Finding{Rule: rule, Where: "brob box", Detail: "Brotli-compressed", Bytes: b.n})
		default:
			c.Add(core.Finding{Rule: "meta.unknown", Where: core.Printable(b.typ, 8) + " box", Bytes: b.n})
		}
		if keep || b.cut {
			p.Copy(b.off, b.n)
		}
	}
	p.Copy(rest, src.Size()-rest)
	if rest < src.Size() {
		c.Partial("%d bytes after the last box were kept as they are", src.Size()-rest)
	}
	return p, nil
}
