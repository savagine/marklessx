package formats

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"strings"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
)

func synchsafe(b []byte) int64 {
	return int64(b[0]&0x7F)<<21 | int64(b[1]&0x7F)<<14 | int64(b[2]&0x7F)<<7 | int64(b[3]&0x7F)
}

// id3Len returns the size of an ID3v2 tag at the start of h, or 0.
func id3Len(h []byte) int64 {
	if len(h) < 10 || string(h[:3]) != "ID3" || h[3] == 0xFF || (h[6]|h[7]|h[8]|h[9])&0x80 != 0 {
		return 0
	}
	n := 10 + synchsafe(h[6:])
	if h[5]&0x10 != 0 {
		n += 10
	}
	return n
}

type id3Frame struct {
	id   string
	data []byte
	raw  []byte
}

func id3Frames(b []byte) (ver byte, frames []id3Frame) {
	if id3Len(b) == 0 {
		return 0, nil
	}
	ver = b[3]
	body := b[10:min(int64(len(b)), 10+synchsafe(b[6:]))]
	if b[5]&0x80 != 0 && ver < 4 {
		body = bytes.ReplaceAll(body, []byte{0xFF, 0}, []byte{0xFF})
	}
	if b[5]&0x40 != 0 && ver >= 3 && len(body) >= 4 { // extended header
		n := int64(binary.BigEndian.Uint32(body)) + 4
		if ver == 4 {
			n = synchsafe(body)
		}
		if n <= int64(len(body)) {
			body = body[n:]
		}
	}
	hl, il := 10, 4
	if ver == 2 {
		hl, il = 6, 3
	}
	for len(body) >= hl && body[0] != 0 {
		var n int64
		switch ver {
		case 2:
			n = int64(body[3])<<16 | int64(body[4])<<8 | int64(body[5])
		case 3:
			n = int64(binary.BigEndian.Uint32(body[4:]))
		default:
			n = synchsafe(body[4:])
			// iTunes wrote plain sizes in v2.4 tags; accept them when they fit.
			if p := int64(binary.BigEndian.Uint32(body[4:])); p != n && p <= int64(len(body)-hl) {
				if int(p)+hl == len(body) || int(p)+hl < len(body) && (body[int(p)+hl] == 0 || isID(body[int(p)+hl:])) && !(n <= int64(len(body)-hl) && int(n)+hl < len(body) && (body[int(n)+hl] == 0 || isID(body[int(n)+hl:]))) {
					n = p
				}
			}
		}
		if n < 0 || n > int64(len(body)-hl) {
			break
		}
		f := id3Frame{id: string(body[:il]), data: body[hl : int64(hl)+n], raw: body[:int64(hl)+n]}
		if ver == 4 && len(f.data) > 4 && body[9]&1 != 0 {
			f.data = f.data[4:]
		}
		if ver == 4 && body[9]&2 != 0 {
			f.data = bytes.ReplaceAll(f.data, []byte{0xFF, 0}, []byte{0xFF})
		}
		frames = append(frames, f)
		body = body[int64(hl)+n:]
	}
	return ver, frames
}

func isID(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	for _, x := range b[:4] {
		if !(x >= 'A' && x <= 'Z' || x >= '0' && x <= '9') {
			return false
		}
	}
	return true
}

func id3Text(b []byte) (parts []string) {
	if len(b) == 0 {
		return nil
	}
	enc, b := b[0], b[1:]
	if enc == 1 || enc == 2 {
		o := binary.ByteOrder(binary.BigEndian)
		if enc == 1 {
			o = binary.LittleEndian
		}
		return strings.Split(meta.UTF16(b, o), "\x00")
	}
	return strings.Split(meta.Latin(b), "\x00")
}

var id3Names = map[string]string{
	"TIT2": "Title", "TT2": "Title", "TPE1": "Artist", "TP1": "Artist", "TPE2": "Album artist", "TALB": "Album", "TAL": "Album",
	"TRCK": "Track", "TRK": "Track", "TCON": "Genre", "TCO": "Genre", "TYER": "Year", "TYE": "Year", "TDRC": "Date", "TSSE": "Encoder",
	"TSS": "Encoder", "TENC": "Encoded by", "TEN": "Encoded by", "TCOM": "Composer", "TCOP": "Copyright", "TPUB": "Publisher", "TDTG": "Date tagged",
}

// id3Report describes the frames of a tag.
func id3Report(c *core.Ctx, where string, b []byte) {
	_, frames := id3Frames(b)
	for _, f := range frames {
		w := where + " " + core.Printable(f.id, 8)
		switch {
		case f.id == "GEOB" || f.id == "GEO":
			if len(f.data) < 2 {
				continue
			}
			mime, rest, _ := bytes.Cut(f.data[1:], []byte{0})
			if strings.Contains(string(mime), "c2pa") || strings.Contains(string(mime), "jumbf") {
				if i := bytes.Index(rest, []byte("jumb")); i >= 4 {
					meta.Manifest(c, w, rest[i-4:], noKeep(c))
					continue
				}
			}
			c.Add(core.Finding{Rule: "meta.unknown", Where: w, Detail: string(mime), Bytes: int64(len(f.data))})
		case f.id == "APIC" || f.id == "PIC":
			c.Add(core.Finding{Rule: "meta.tags", Where: w, Detail: "cover picture", Bytes: int64(len(f.data))})
		case f.id == "TXXX" || f.id == "TXX" || f.id == "WXXX" || f.id == "WXX":
			t := append(id3Text(f.data), "", "")
			meta.KV(c, w, t[0], strings.Trim(t[1], "\ufeff"))
		case f.id == "COMM" || f.id == "COM" || f.id == "USLT" || f.id == "ULT":
			if len(f.data) > 4 {
				t := id3Text(append([]byte{f.data[0]}, f.data[4:]...))
				meta.KV(c, w, "Comment", strings.Trim(strings.Join(t, " "), "\ufeff "))
			}
		case f.id == "PRIV" || f.id == "UFID" || f.id == "UFI":
			owner, _, _ := bytes.Cut(f.data, []byte{0})
			c.Add(core.Finding{Rule: "privacy.id", Where: w, Detail: meta.Latin(owner), Tool: meta.Tool(meta.Latin(owner), true), Bytes: int64(len(f.data))})
		case f.id[0] == 'T':
			n := id3Names[f.id]
			if n == "" {
				n = f.id
			}
			meta.KV(c, w, n, strings.Join(id3Text(f.data), " "))
		case f.id[0] == 'W':
			meta.KV(c, w, "URL", meta.Latin(f.data))
		default:
			c.Add(core.Finding{Rule: "meta.unknown", Where: w, Bytes: int64(len(f.data))})
		}
	}
	if len(frames) == 0 {
		c.Add(core.Finding{Rule: "meta.unknown", Where: where, Detail: "empty ID3 tag", Bytes: int64(len(b))})
	}
}

var id3Descriptive = map[string]bool{"TIT2": true, "TPE1": true, "TPE2": true, "TALB": true, "TRCK": true, "TPOS": true, "TCON": true, "TYER": true, "TDRC": true, "APIC": true}

// id3Tag reports a tag and returns its replacement: nothing, or the
// descriptive frames when the tags option is on.
func id3Tag(c *core.Ctx, b []byte) []byte {
	ver, frames := id3Frames(b)
	if c.Opt.Keeps("tags") && ver >= 3 && b[5] == 0 {
		var keep []byte
		all := true
		for _, f := range frames {
			ok := id3Descriptive[f.id]
			if ok && f.id != "APIC" {
				ok = meta.Classify("text", strings.Join(id3Text(f.data), " ")).Rule == "meta.comment"
			}
			if ok {
				keep = append(keep, f.raw...)
			}
			all = all && ok
		}
		if len(keep) > 0 {
			if all && int64(10+len(keep)) == id3Len(b) {
				c.Add(core.Finding{Rule: "meta.tags", Action: core.Keep, Where: "ID3v2"})
				return b
			}
			id3Report(c, "ID3v2", b)
			for i := range c.Rep.Findings {
				if f := &c.Rep.Findings[i]; id3Descriptive[strings.TrimPrefix(f.Where, "ID3v2 ")] && !strings.HasPrefix(f.Rule, "ai.") {
					f.Action = core.Keep
				}
			}
			n := len(keep)
			return append([]byte{'I', 'D', '3', ver, 0, 0, byte(n >> 21 & 127), byte(n >> 14 & 127), byte(n >> 7 & 127), byte(n & 127)}, keep...)
		}
	}
	id3Report(c, "ID3v2", b)
	return nil
}

func processMP3(c *core.Ctx) (*core.Plan, error) {
	src := c.Src
	p := core.NewPlan(src)
	pos, end := int64(0), src.Size()
	for {
		n := id3Len(src.Upto(pos, 10))
		if n == 0 {
			break
		}
		n = min(n, end-pos)
		b, err := src.Read(pos, n)
		if err != nil {
			return nil, err
		}
		if r := id3Tag(c, b); r != nil {
			if bytes.Equal(r, b) {
				p.Copy(pos, n)
			} else {
				p.Put(r)
			}
		}
		pos += n
	}
	end = tailTags(c, pos)
	p.Copy(pos, end-pos)
	return p, nil
}

// tailTags reports the tags stacked at the end of an audio file and returns
// where the audio stops.
func tailTags(c *core.Ctx, pos int64) int64 {
	src, end := c.Src, c.Src.Size()
	for end > pos { // tags can be stacked at the end
		if t := src.Upto(end-128, 128); end-pos >= 128 && len(t) == 128 && string(t[:3]) == "TAG" {
			for _, f := range []struct {
				k      string
				lo, hi int
			}{{"Title", 3, 33}, {"Artist", 33, 63}, {"Album", 63, 93}, {"Year", 93, 97}, {"Comment", 97, 125}} {
				v, _, _ := bytes.Cut(t[f.lo:f.hi], []byte{0})
				if s := strings.TrimSpace(meta.Latin(v)); s != "" {
					meta.KV(c, "ID3v1", f.k, s)
				}
			}
			if len(bytes.Trim(t[3:127], "\x00 ")) == 0 {
				c.Add(core.Finding{Rule: "meta.tags", Where: "ID3v1", Detail: "empty tag"})
			}
			end -= 128
			continue
		}
		if f := src.Upto(end-32, 32); end-pos >= 32 && len(f) == 32 && string(f[:8]) == "APETAGEX" {
			n := int64(binary.LittleEndian.Uint32(f[12:]))
			if binary.LittleEndian.Uint32(f[20:])&(1<<31) != 0 {
				n += 32
			}
			if n >= 32 && n <= end-pos {
				b, _ := src.Read(end-n, n)
				apeReport(c, b)
				end -= n
				continue
			}
		}
		if f := src.Upto(end-15, 15); end-pos >= 26 && len(f) == 15 && string(f[6:]) == "LYRICS200" {
			if n, err := strconv.ParseInt(string(f[:6]), 10, 64); err == nil && n >= 11 && n+15 <= end-pos {
				b, _ := src.Read(end-15-n, n)
				if bytes.HasPrefix(b, []byte("LYRICSBEGIN")) {
					meta.KV(c, "Lyrics3", "Lyrics", meta.Latin(b[11:]))
					end -= n + 15
					continue
				}
			}
		}
		break
	}
	return end
}

func apeReport(c *core.Ctx, b []byte) {
	if len(b) >= 32 && string(b[:8]) == "APETAGEX" {
		b = b[32:]
	}
	for len(b) > 40 {
		n := int(binary.LittleEndian.Uint32(b))
		k, v, ok := bytes.Cut(b[8:], []byte{0})
		if !ok || n < 0 || n > len(v) || len(k) > 255 {
			return
		}
		if b[4]>>1&3 == 1 {
			meta.KV(c, "APE", string(k), "binary data")
		} else {
			meta.KV(c, "APE", string(k), meta.Latin(v[:n]))
		}
		b = v[n:]
	}
}

var commentKeep = map[string]bool{"title": true, "artist": true, "album": true, "albumartist": true, "tracknumber": true, "discnumber": true, "genre": true, "date": true, "metadata_block_picture": true}

// vorbisComments reports a comment block and returns its replacement body,
// without the codec prefix or framing bit.
func vorbisComments(c *core.Ctx, where string, b []byte) []byte {
	empty := make([]byte, 8)
	str := func() (string, bool) {
		if len(b) < 4 {
			return "", false
		}
		n := int64(binary.LittleEndian.Uint32(b))
		if n > int64(len(b)-4) {
			return "", false
		}
		s := string(b[4 : 4+n])
		b = b[4+n:]
		return s, true
	}
	vendor, ok := str()
	if !ok {
		return empty
	}
	if strings.Trim(vendor, "\x00") != "" {
		meta.KV(c, where, "encoder", vendor)
	}
	if len(b) < 4 {
		return empty
	}
	n := binary.LittleEndian.Uint32(b)
	b = b[4:]
	var kept []byte
	var count uint32
	for i := uint32(0); i < n; i++ {
		s, ok := str()
		if !ok {
			break
		}
		k, v, _ := strings.Cut(s, "=")
		if c.Opt.Keeps("tags") && commentKeep[strings.ToLower(k)] && !strings.HasPrefix(meta.Classify(k, v).Rule, "ai.") {
			kept = append(binary.LittleEndian.AppendUint32(kept, uint32(len(s))), s...)
			count++
			c.With(core.Keep, func() { meta.KV(c, where, k, v) })
			continue
		}
		if strings.EqualFold(k, "metadata_block_picture") {
			v = "cover picture"
		}
		meta.KV(c, where, k, v)
	}
	return append(binary.LittleEndian.AppendUint32(make([]byte, 4), count), kept...)
}

func processFLAC(c *core.Ctx) (*core.Plan, error) {
	src := c.Src
	p := core.NewPlan(src)
	pos := int64(0)
	if n := id3Len(src.Upto(0, 10)); n > 0 {
		b, err := src.Read(0, n)
		if err != nil {
			return nil, err
		}
		id3Report(c, "ID3v2", b)
		pos = n
	}
	magic := pos
	p.Copy(pos, 4)
	pos += 4
	type block struct {
		head []byte
		put  func()
	}
	var out []block
	changed := false
	for last := false; !last; {
		h, err := src.Read(pos, 4)
		if err != nil {
			return nil, err
		}
		last = h[0]&0x80 != 0
		typ, n, at := h[0]&0x7F, int64(h[1])<<16|int64(h[2])<<8|int64(h[3]), pos+4
		if at+n > src.Size() || typ == 127 {
			return nil, core.Malformed("bad FLAC metadata block")
		}
		pos = at + n
		b := block{head: bytes.Clone(h), put: func() { p.Copy(at, n) }}
		keep := false
		switch typ {
		case 0, 1, 3, 5:
			keep = true
			if typ == 1 { // padding must be empty
				if !src.Zeroed(at, n) {
					keep = false
					c.Add(core.Finding{Rule: "meta.unknown", Where: "PADDING", Detail: meta.Latin(src.Upto(at, min(n, 1<<16))), Bytes: n})
				}
			}
		case 2:
			d, _ := src.Read(at, n)
			c.Add(core.Finding{Rule: "meta.unknown", Where: "APPLICATION", Detail: meta.Latin(d[:min(4, len(d))]), Bytes: n})
		case 4:
			d, err := src.Read(at, n)
			if err != nil {
				return nil, err
			}
			before := len(c.Rep.Findings)
			r := vorbisComments(c, "VORBIS_COMMENT", d)
			if len(c.Rep.Findings) == before || bytes.Equal(r, d) {
				keep = true
			} else if len(r) > 8 {
				changed = true
				b.head[1], b.head[2], b.head[3] = byte(len(r)>>16), byte(len(r)>>8), byte(len(r))
				b.put = func() { p.Put(r) }
				out = append(out, b)
				continue
			}
		case 6:
			keep = c.Opt.Keeps("tags")
			act := core.Remove
			if keep {
				act = core.Keep
			}
			c.Add(core.Finding{Rule: "meta.tags", Action: act, Where: "PICTURE", Detail: "cover picture", Bytes: n})
		default:
			c.Add(core.Finding{Rule: "meta.unknown", Where: "block " + strconv.Itoa(int(typ)), Bytes: n})
		}
		if keep {
			out = append(out, b)
		} else {
			changed = true
		}
	}
	end := max(pos, tailTags(c, pos))
	if !changed {
		q := core.NewPlan(src)
		q.Copy(magic, end-magic)
		return q, nil
	}
	for i, b := range out {
		b.head[0] &= 0x7F
		if i == len(out)-1 {
			b.head[0] |= 0x80
		}
		p.Put(b.head)
		b.put()
	}
	p.Copy(pos, end-pos)
	return p, nil
}
