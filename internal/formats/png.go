package formats

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"io"
	"strings"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
)

// pngKeep lists the ancillary chunks that change how an image is displayed.
var pngKeep = map[string]bool{
	"tRNS": true, "gAMA": true, "cHRM": true, "sRGB": true, "sBIT": true, "bKGD": true, "pHYs": true, "hIST": true, "sPLT": true,
	"cICP": true, "mDCV": true, "cLLI": true, "mDCv": true, "cLLi": true, "acTL": true, "fcTL": true, "fdAT": true, "sTER": true,
	"CgBI": true, "npTc": true, "npOl": true, "npLb": true, "oFFs": true, "gmAP": true,
}

func pngChunk(typ string, data []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	out = append(append(out, typ...), data...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[4:]))
}

func inflate(b []byte, limit int64) []byte {
	r, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	defer r.Close()
	out, _ := io.ReadAll(io.LimitReader(r, limit))
	return out
}

const maxText = 32 << 20

// pngText decodes tEXt, zTXt and iTXt chunks.
func pngText(typ string, d []byte) (key, val string) {
	k, rest, ok := bytes.Cut(d, []byte{0})
	key = meta.Latin(k)
	if !ok {
		return key, ""
	}
	switch typ {
	case "zTXt":
		if len(rest) > 1 {
			return key, meta.Latin(inflate(rest[1:], maxText))
		}
	case "iTXt":
		if len(rest) < 2 {
			return key, ""
		}
		packed := rest[0] == 1
		_, rest, _ = bytes.Cut(rest[2:], []byte{0})
		_, rest, _ = bytes.Cut(rest, []byte{0})
		if packed {
			rest = inflate(rest, maxText)
		}
		return key, meta.Latin(rest)
	default:
		return key, meta.Latin(rest)
	}
	return key, ""
}

// rawProfile decodes the hexadecimal profiles written by ImageMagick.
func rawProfile(v string) []byte {
	f := strings.Fields(v)
	if len(f) < 3 {
		return nil
	}
	b, _ := hex.DecodeString(strings.Join(f[2:], ""))
	return b
}

func processPNG(c *core.Ctx) (*core.Plan, error) {
	src := c.Src
	pngText := func(typ string, d []byte) (string, string) {
		k, v := pngText(typ, d)
		c.Spend(int64(len(d) + 4*len(v)))
		return k, v
	}
	p := core.NewPlan(src)
	p.Copy(0, 8)
	mark := c.Opt.Disclose != ""
	pos := int64(8)
	for {
		h := src.Upto(pos, 8)
		if len(h) < 8 {
			if len(h) > 0 || pos == src.Size() {
				c.Partial("the PNG ends early; the remaining bytes were kept as they are")
				p.Copy(pos, src.Size()-pos)
			}
			return p, nil
		}
		n, typ := int64(binary.BigEndian.Uint32(h)), string(h[4:8])
		total := n + 12
		if total > src.Size()-pos {
			c.Partial("PNG chunk %q is cut short; the rest was kept as it is", core.Printable(typ, 8))
			p.Copy(pos, src.Size()-pos)
			return p, nil
		}
		read := func() []byte { d, _ := src.Read(pos+8, n); return d }
		if typ == "IDAT" && mark {
			mark = false
			p.Put(pngChunk("iTXt", append([]byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00"), meta.DisclosureXMP(c.Opt.Disclose)...)))
		}
		keep := typ[0]&0x20 == 0 || pngKeep[typ]
		switch typ {
		case "iCCP":
			keep = c.Opt.Keeps("icc")
			icc(c, typ, keep)
		case "caBX":
			act := c2paAction(c)
			keep = act == core.Keep
			meta.Manifest(c, typ, read(), act)
		case "eXIf":
			d := read()
			if r := exif(c, typ, d); r != nil {
				if keep = bytes.Equal(r, d); !keep {
					p.Put(pngChunk(typ, r))
				}
			}
		case "tIME":
			c.Add(core.Finding{Rule: "privacy.date", Where: typ})
		case "tEXt", "zTXt", "iTXt":
			k, v := pngText(typ, read())
			low := strings.ToLower(k)
			switch {
			case low == "xml:com.adobe.xmp":
				if disclosed(c, []byte(v)) {
					keep, mark = true, false
					addDisclosed(c, typ)
				} else {
					meta.XMP(c, typ+" XMP", []byte(v))
				}
			case strings.HasPrefix(low, "raw profile type "):
				d := rawProfile(v)
				kind := low[len("raw profile type "):]
				switch {
				case bytes.HasPrefix(d, []byte("Exif\x00\x00")):
					meta.Exif(c, typ+" EXIF", d[6:])
				case kind == "xmp":
					meta.XMP(c, typ+" XMP", d)
				case kind == "iptc" || kind == "8bim":
					meta.Photoshop(c, typ+" IPTC", d)
				default:
					c.Add(core.Finding{Rule: "meta.unknown", Where: typ, Detail: k, Bytes: n})
				}
			default:
				meta.KV(c, typ, k, v)
			}
		default:
			if !keep {
				c.Add(core.Finding{Rule: "meta.unknown", Where: core.Printable(typ, 8), Bytes: n, Offset: pos})
			}
		}
		if keep {
			p.Copy(pos, total)
		}
		pos += total
		if typ == "IEND" {
			break
		}
	}
	if pos < src.Size() {
		trailer(c, pos)
	}
	if c.Opt.Deep {
		if b, err := src.All(); err == nil {
			pixels(c, b)
		}
	}
	return p, nil
}
