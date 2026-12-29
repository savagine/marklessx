package meta

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/savagine/marklessx/internal/core"
)

// Entry is one TIFF directory entry with its value location resolved.
type Entry struct {
	Tag, Type uint16
	Count     uint64
	Pos       int64 // offset of the entry itself
	ValueOff  int64 // offset of the value, inline or not
	Size      int64
	Inline    bool
}

// IFD is a TIFF directory.
type IFD struct {
	Off     int64
	Entries []Entry
	NextPos int64 // where the pointer to the next directory is stored
	Next    int64
}

// TIFF is the header of a classic or BigTIFF file.
type TIFF struct {
	Order binary.ByteOrder
	Big   bool
	First int64
	Src   *core.Source
}

var typeSize = [...]int64{0, 1, 1, 2, 4, 8, 1, 1, 2, 4, 8, 4, 8, 4, 0, 0, 8, 8, 8}

// OpenTIFF reads the header.
func OpenTIFF(src *core.Source) (*TIFF, error) {
	h := src.Upto(0, 16)
	if len(h) < 8 {
		return nil, core.Malformed("TIFF header is truncated")
	}
	t := &TIFF{Src: src}
	switch string(h[:2]) {
	case "II":
		t.Order = binary.LittleEndian
	case "MM":
		t.Order = binary.BigEndian
	default:
		return nil, core.Malformed("not a TIFF header")
	}
	switch t.Order.Uint16(h[2:]) {
	case 42, 0x4F52, 0x5352, 0x55: // TIFF, Olympus, Panasonic
		t.First = int64(t.Order.Uint32(h[4:]))
	case 43:
		if len(h) < 16 {
			return nil, core.Malformed("BigTIFF header is truncated")
		}
		t.Big = true
		t.First = int64(t.Order.Uint64(h[8:]))
	default:
		return nil, core.Malformed("not a TIFF header")
	}
	return t, nil
}

// EntrySize is the byte length of one directory entry.
func (t *TIFF) EntrySize() int64 {
	if t.Big {
		return 20
	}
	return 12
}

// Dir reads the directory at off.
func (t *TIFF) Dir(off int64) (IFD, error) {
	d := IFD{Off: off}
	head := int64(2)
	if t.Big {
		head = 8
	}
	b, err := t.Src.Read(off, head)
	if err != nil {
		return d, err
	}
	n := int64(0)
	if t.Big {
		n = int64(t.Order.Uint64(b))
	} else {
		n = int64(t.Order.Uint16(b))
	}
	if n < 0 || n > 1<<16 {
		return d, core.Malformed("TIFF directory is implausibly large")
	}
	es := t.EntrySize()
	b, err = t.Src.Read(off+head, n*es)
	if err != nil {
		return d, err
	}
	for i := int64(0); i < n; i++ {
		e := b[i*es:]
		x := Entry{Tag: t.Order.Uint16(e), Type: t.Order.Uint16(e[2:]), Pos: off + head + i*es}
		unit, inline, at := int64(1), int64(4), int64(8)
		if int(x.Type) < len(typeSize) {
			unit = typeSize[x.Type]
		}
		if t.Big {
			x.Count, inline, at = t.Order.Uint64(e[4:]), 8, 12
		} else {
			x.Count = uint64(t.Order.Uint32(e[4:]))
		}
		if x.Count > math.MaxInt32*8 {
			x.Count = 0
		}
		x.Size = int64(x.Count) * unit
		if x.Size <= inline {
			x.Inline, x.ValueOff = true, x.Pos+at
		} else if t.Big {
			x.ValueOff = int64(t.Order.Uint64(e[12:]))
		} else {
			x.ValueOff = int64(t.Order.Uint32(e[8:]))
		}
		d.Entries = append(d.Entries, x)
	}
	d.NextPos = off + head + n*es
	if t.Big {
		if b := t.Src.Upto(d.NextPos, 8); len(b) == 8 {
			d.Next = int64(t.Order.Uint64(b))
		}
	} else if b := t.Src.Upto(d.NextPos, 4); len(b) == 4 {
		d.Next = int64(t.Order.Uint32(b))
	}
	return d, nil
}

// Value returns the raw bytes of an entry.
func (t *TIFF) Value(e Entry) []byte {
	b, err := t.Src.Read(e.ValueOff, e.Size)
	if err != nil {
		return nil
	}
	return b
}

// Uint returns the first integer of an entry.
func (t *TIFF) Uint(e Entry) (int64, bool) {
	b := t.Value(e)
	switch {
	case e.Type == 1 && len(b) >= 1:
		return int64(b[0]), true
	case e.Type == 3 && len(b) >= 2:
		return int64(t.Order.Uint16(b)), true
	case (e.Type == 4 || e.Type == 13) && len(b) >= 4:
		return int64(t.Order.Uint32(b)), true
	case (e.Type == 16 || e.Type == 18) && len(b) >= 8:
		return int64(t.Order.Uint64(b)), true
	}
	return 0, false
}

// TagNames covers the fields worth naming in a report.
var TagNames = map[uint16]string{
	0x010E: "ImageDescription", 0x010F: "Make", 0x0110: "Model", 0x0131: "Software", 0x0132: "DateTime",
	0x013B: "Artist", 0x013C: "HostComputer", 0x8298: "Copyright", 0x9003: "DateTimeOriginal", 0x9004: "DateTimeDigitized",
	0x9286: "UserComment", 0x927C: "MakerNote", 0xA420: "ImageUniqueID", 0xA430: "CameraOwnerName",
	0xA431: "BodySerialNumber", 0xA433: "LensMake", 0xA434: "LensModel", 0xA435: "LensSerialNumber",
	0x9C9B: "XPTitle", 0x9C9C: "XPComment", 0x9C9D: "XPAuthor", 0x9C9E: "XPKeywords", 0x9C9F: "XPSubject",
	0xC62F: "CameraSerialNumber", 0xC614: "UniqueCameraModel", 0xA436: "ImageTitle", 0xA437: "Photographer",
}

// Text decodes a textual entry value.
func (t *TIFF) Text(e Entry) string {
	b := t.Value(e)
	switch {
	case e.Tag >= 0x9C9B && e.Tag <= 0x9C9F:
		return UTF16(b, binary.LittleEndian)
	case e.Tag == 0x9286 && len(b) >= 8:
		id, rest := b[:8], b[8:]
		if bytes.HasPrefix(id, []byte("UNICODE")) {
			o := t.Order
			if len(rest) >= 2 { // some writers ignore the file's byte order
				switch {
				case rest[0] == 0 && rest[1] != 0:
					o = binary.BigEndian
				case rest[1] == 0 && rest[0] != 0:
					o = binary.LittleEndian
				}
			}
			return UTF16(rest, o)
		}
		if bytes.HasPrefix(id, []byte("ASCII")) || bytes.Equal(id, make([]byte, 8)) {
			return Latin(rest)
		}
		return Latin(b)
	}
	return Latin(b)
}

// Latin decodes bytes as UTF-8, or as Latin-1 when they are not valid UTF-8.
func Latin(b []byte) string {
	b = bytes.TrimRight(b, "\x00 ")
	if utf8.Valid(b) {
		return strings.Trim(string(b), "\x00")
	}
	r := make([]rune, len(b))
	for i, x := range b {
		r[i] = rune(x)
	}
	return string(r)
}

// UTF16 decodes UTF-16 text, honouring a byte-order mark.
func UTF16(b []byte, o binary.ByteOrder) string {
	if len(b) >= 2 {
		if b[0] == 0xFF && b[1] == 0xFE {
			o, b = binary.LittleEndian, b[2:]
		} else if b[0] == 0xFE && b[1] == 0xFF {
			o, b = binary.BigEndian, b[2:]
		}
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = o.Uint16(b[2*i:])
	}
	return strings.TrimRight(string(utf16.Decode(u)), "\x00")
}

// GPS formats the coordinates of a GPS directory.
func (t *TIFF) GPS(d IFD) string {
	ref := map[uint16]string{}
	deg := map[uint16]float64{}
	for _, e := range d.Entries {
		b := t.Value(e)
		switch e.Tag {
		case 1, 3:
			ref[e.Tag] = Latin(b)
		case 2, 4:
			if e.Type != 5 || len(b) < 24 {
				continue
			}
			v, scale := 0.0, 1.0
			for i := 0; i < 3; i++ {
				if q := t.Order.Uint32(b[i*8+4:]); q != 0 {
					v += float64(t.Order.Uint32(b[i*8:])) / float64(q) / scale
				}
				scale *= 60
			}
			deg[e.Tag] = v
		}
	}
	if len(deg) == 2 {
		return fmt.Sprintf("%.5f%s, %.5f%s", deg[2], ref[1], deg[4], ref[3])
	}
	return "GPS fields without coordinates"
}

// Exif reports what an EXIF block reveals and returns the orientation (0 when
// unset). b starts at the TIFF header.
func Exif(c *core.Ctx, where string, b []byte) (orientation int) {
	t, err := OpenTIFF(core.FromBytes(b))
	if err != nil {
		c.Add(core.Finding{Rule: "meta.exif", Where: where, Detail: "unreadable", Bytes: int64(len(b))})
		return 0
	}
	c.Add(core.Finding{Rule: "meta.exif", Where: where, Bytes: int64(len(b))})
	seen := map[int64]bool{}
	var walk func(off int64, depth int, main int)
	walk = func(off int64, depth, main int) {
		if off == 0 || depth > 4 || seen[off] {
			return
		}
		seen[off] = true
		d, err := t.Dir(off)
		if err != nil {
			return
		}
		thumb := false
		for _, e := range d.Entries {
			c.Spend(64 + min(e.Size, int64(len(b))))
			switch e.Tag {
			case 0x0112:
				if v, ok := t.Uint(e); ok && main == 0 && v >= 1 && v <= 8 {
					orientation = int(v)
				}
			case 0x8769:
				if v, ok := t.Uint(e); ok {
					walk(v, depth+1, 2)
				}
			case 0x8825:
				if v, ok := t.Uint(e); ok && !seen[v] {
					seen[v] = true
					if g, err := t.Dir(v); err == nil && len(g.Entries) > 0 {
						c.Add(core.Finding{Rule: "privacy.location", Where: where, Detail: t.GPS(g)})
					}
				}
			case 0x927C:
				c.Add(core.Finding{Rule: "privacy.serial", Severity: core.Medium, Where: where, Detail: "MakerNote (manufacturer data)", Bytes: e.Size})
			case 0x0201:
				thumb = main == 1
			default:
				if n := TagNames[e.Tag]; n != "" {
					if v := t.Text(e); strings.TrimSpace(v) != "" {
						KV(c, where, n, v)
					}
				}
			}
		}
		if thumb {
			c.Add(core.Finding{Rule: "privacy.thumbnail", Where: where})
		}
		if main == 0 {
			walk(d.Next, depth+1, 1)
		}
	}
	walk(t.First, 0, 0)
	return orientation
}

// OrientationExif builds the smallest EXIF block that carries an orientation.
func OrientationExif(v int) []byte {
	b := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00")
	b[19] = byte(v)
	return b
}
