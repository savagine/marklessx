package formats

import (
	"bytes"
	"fmt"
	"path"
	"strings"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
)

// tiffDrop lists the tags that never affect how a TIFF is decoded.
var tiffDrop = map[uint16]bool{
	0x010E: true, 0x010F: true, 0x0110: true, 0x0131: true, 0x0132: true, 0x013B: true, 0x013C: true, 0x8298: true,
	0x02BC: true, 0x83BB: true, 0x8649: true, 0x8769: true, 0x8825: true, 0xCD41: true, 0x935C: true, 0x010D: true, 0x011D: true,
	0x4746: true, 0x4749: true, 0x9C9B: true, 0x9C9C: true, 0x9C9D: true, 0x9C9E: true, 0x9C9F: true, 0xC62F: true, 0xEA1C: true,
	0x9003: true, 0x9004: true, 0x9286: true, 0xA420: true, 0xA430: true, 0xA431: true, 0xA435: true, 0x9290: true, 0x9291: true, 0x9292: true,
}

// rawKeep lists tags that raw converters read to choose a camera profile.
var rawKeep = map[uint16]bool{0x010F: true, 0x0110: true, 0x8769: true}

// rawExts are camera files that do not always say so in their tags.
var rawExts = map[string]bool{".dng": true, ".cr2": true, ".nef": true, ".nrw": true, ".arw": true, ".sr2": true, ".orf": true, ".rw2": true, ".pef": true, ".srw": true, ".3fr": true, ".iiq": true, ".erf": true}

func processTIFF(c *core.Ctx) (*core.Plan, error) {
	h := c.Src.Upto(0, 10)
	raw := rawExts[strings.ToLower(path.Ext(c.Name))]
	if len(h) == 10 {
		switch string(h[2:4]) { // Panasonic and Olympus use their own signature
		case "U\x00", "RO", "RS", "OR", "\x00U":
			raw = true
		}
		raw = raw || string(h[8:10]) == "CR"
	}
	return cleanTIFF(c, raw)
}

// cleanTIFF edits a TIFF structure without changing its size.
func cleanTIFF(c *core.Ctx, raw bool) (*core.Plan, error) {
	src := c.Src
	t, err := meta.OpenTIFF(src)
	if err != nil {
		return nil, err
	}
	type dir struct {
		meta.IFD
		ptr int64 // where the offset of this directory is stored
	}
	var dirs []dir
	seen := map[int64]bool{}
	ptr := int64(4)
	if t.Big {
		ptr = 8
	}
	for off := t.First; off != 0 && !seen[off]; {
		seen[off] = true
		d, err := t.Dir(off)
		if err != nil {
			if len(dirs) == 0 {
				return nil, err
			}
			c.Partial("a TIFF directory is damaged; later pages were left as they are")
			break
		}
		dirs = append(dirs, dir{d, ptr})
		for _, e := range d.Entries {
			raw = raw || e.Tag == 0xC612 || e.Tag == 0xC640
			if v, ok := t.Uint(e); ok && e.Tag == 0x0106 {
				raw = raw || v == 32803 || v == 34892 // colour filter array, linear raw
			}
			if e.Tag == 0x8769 {
				if v, ok := t.Uint(e); ok {
					if x, err := t.Dir(v); err == nil {
						for _, f := range x.Entries {
							raw = raw || f.Tag == 0x927C
						}
					}
				}
			}
		}
		ptr, off = d.NextPos, d.Next
		if len(dirs) > 10000 {
			break
		}
	}
	if raw && c.Prefix == "" {
		c.Warn("raw photo: camera model and maker notes, which can include serial numbers, were kept because raw converters need them")
	}

	var pt core.Patches
	type rng struct{ off, n int64 }
	var kept []rng
	var blank []rng
	number := func(v int64, width int) []byte {
		b := make([]byte, width)
		switch width {
		case 8:
			t.Order.PutUint64(b, uint64(v))
		case 4:
			t.Order.PutUint32(b, uint32(v))
		default:
			t.Order.PutUint16(b, uint16(v))
		}
		return b
	}
	head, link := int64(2), 4
	if t.Big {
		head, link = 8, 8
	}

	// edit removes the entries that drop reports true for.
	edit := func(d meta.IFD, where string, drop func(meta.Entry) bool) (left int) {
		var keep []meta.Entry
		for _, e := range d.Entries {
			if drop(e) {
				if !e.Inline {
					blank = append(blank, rng{e.ValueOff, e.Size})
				}
			} else {
				keep = append(keep, e)
				if !e.Inline {
					kept = append(kept, rng{e.ValueOff, e.Size})
				}
			}
		}
		if len(keep) == len(d.Entries) || len(keep) == 0 {
			return len(keep)
		}
		var out []byte
		for _, e := range keep {
			b, _ := src.Read(e.Pos, t.EntrySize())
			out = append(out, b...)
		}
		out = append(out, number(d.Next, link)...)
		pt.Set(d.Off, number(int64(len(keep)), int(head)))
		pt.Zero(d.Off+head, d.NextPos+int64(link)-d.Off-head)
		pt.Set(d.Off+head, out)
		return len(keep)
	}
	var wipe func(off int64, depth int)
	wipe = func(off int64, depth int) { // blank a whole sub-directory
		if depth > 3 || seen[off] {
			return
		}
		seen[off] = true
		d, err := t.Dir(off)
		if err != nil {
			return
		}
		for _, e := range d.Entries {
			if !e.Inline {
				blank = append(blank, rng{e.ValueOff, e.Size})
			}
			if e.Tag == 0xA005 {
				if v, ok := t.Uint(e); ok {
					wipe(v, depth+1)
				}
			}
		}
		blank = append(blank, rng{off, d.NextPos + int64(link) - off})
	}

	describe := func(page int, e meta.Entry) {
		where := fmt.Sprintf("tag %d", e.Tag)
		if n := meta.TagNames[e.Tag]; n != "" {
			where = n
		}
		if page > 0 {
			where = fmt.Sprintf("page %d %s", page+1, where)
		}
		switch e.Tag {
		case 0xCD41:
			meta.Manifest(c, where, t.Value(e), c2paAction(c))
		case 0x02BC:
			meta.XMP(c, "XMP", t.Value(e))
		case 0x83BB:
			c.Add(core.Finding{Rule: "meta.iptc", Where: "IPTC", Bytes: e.Size})
			meta.IPTC(c, "IPTC", t.Value(e))
		case 0x8649:
			meta.Photoshop(c, "Photoshop", t.Value(e))
		case 0x8769:
			c.Add(core.Finding{Rule: "meta.exif", Where: "EXIF"})
			if v, ok := t.Uint(e); ok {
				if x, err := t.Dir(v); err == nil {
					for _, f := range x.Entries {
						if n := meta.TagNames[f.Tag]; n != "" && f.Tag != 0x927C {
							if s := t.Text(f); strings.TrimSpace(s) != "" {
								meta.KVNotable(c, "EXIF", n, s)
							}
						}
					}
				}
			}
		case 0x8825:
			d := "GPS directory"
			if v, ok := t.Uint(e); ok {
				if g, err := t.Dir(v); err == nil {
					d = t.GPS(g)
				}
			}
			c.Add(core.Finding{Rule: "privacy.location", Where: "GPS", Detail: d})
		default:
			if s := strings.TrimSpace(t.Text(e)); s != "" && meta.TagNames[e.Tag] != "" {
				meta.KV(c, where, meta.TagNames[e.Tag], s)
			} else {
				c.Add(core.Finding{Rule: "meta.unknown", Where: where, Bytes: e.Size})
			}
		}
	}

	for i, d := range dirs {
		left := edit(d.IFD, "", func(e meta.Entry) bool {
			c.Spend(64)
			if tiffDrop[e.Tag] {
				c.Spend(min(e.Size, src.Size()))
			}
			drop := tiffDrop[e.Tag]
			if e.Tag == 0x2E && raw { // Panasonic keeps its EXIF inside the preview
				if off, d := jpegExif(src, e.ValueOff, e.Size); d != nil {
					sub := *c
					sub.Src = core.FromBytes(d)
					sub.Prefix = c.Prefix + "preview › "
					if p, err := cleanTIFF(&sub, true); err == nil && p.Changed() {
						if b, err := p.Bytes(); err == nil && len(b) == len(d) {
							pt.Set(off, b)
						}
					}
				}
			}
			switch {
			case e.Tag == 0x8773:
				drop = !c.Opt.Keeps("icc")
				icc(c, "ICC profile", !drop)
				return drop
			case e.Tag == 0xCD41 && c.Opt.Keeps("c2pa"):
				drop = false
			case raw && rawKeep[e.Tag]:
				if e.Tag == 0x8769 { // clean the directory instead of removing it
					if v, ok := t.Uint(e); ok && !seen[v] {
						seen[v] = true
						if x, err := t.Dir(v); err == nil {
							edit(x, "EXIF", func(f meta.Entry) bool {
								if !tiffDrop[f.Tag] || len(bytes.Trim(t.Value(f), "\x00 ")) == 0 {
									return false
								}
								if s := t.Text(f); meta.TagNames[f.Tag] != "" {
									meta.KV(c, "EXIF", meta.TagNames[f.Tag], s)
								}
								return true
							})
						}
					}
				}
				return false
			}
			if tiffDrop[e.Tag] {
				describe(i, e)
			}
			if drop && (e.Tag == 0x8769 || e.Tag == 0x8825) {
				if v, ok := t.Uint(e); ok {
					wipe(v, 0)
				}
			}
			return drop
		})
		if left == 0 && i > 0 { // a page that held nothing else: unlink it
			pt.Set(d.ptr, number(d.Next, link))
			blank = append(blank, rng{d.Off, d.NextPos + int64(link) - d.Off})
			if i+1 < len(dirs) {
				dirs[i+1].ptr = d.ptr
			}
		}
	}
	// Blank the removed values, except where a kept tag shares the bytes.
	var erase core.Patches
next:
	for _, b := range blank {
		if b.n <= 0 || b.off <= 0 || b.off > src.Size() || b.n > src.Size()-b.off {
			continue
		}
		for _, k := range kept {
			if b.off < k.off+k.n && k.off < b.off+b.n {
				continue next
			}
		}
		erase.Zero(b.off, b.n)
	}
	erase.Join(&pt)
	return erase.Plan(src)
}

// jpegExif locates the EXIF payload of a JPEG stored inside another file.
func jpegExif(src *core.Source, off, n int64) (int64, []byte) {
	if n < 12 || off < 0 || n > src.Size()-off || string(src.Upto(off, 2)) != "\xff\xd8" {
		return 0, nil
	}
	for p, end := off+2, off+n; p+10 < end; {
		h := src.Upto(p, 10)
		if len(h) < 10 || h[0] != 0xFF || h[1] == 0xDA {
			return 0, nil
		}
		l := int64(be.Uint16(h[2:]))
		if l < 2 || l > end-p-2 {
			return 0, nil
		}
		if h[1] == 0xE1 && l > 8 && string(h[4:10]) == "Exif\x00\x00" {
			d, _ := src.Read(p+10, l-8)
			return p + 10, d
		}
		p += 2 + l
	}
	return 0, nil
}
