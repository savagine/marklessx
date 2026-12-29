package formats

import (
	"bytes"
	"strings"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
)

func processGIF(c *core.Ctx) (*core.Plan, error) {
	b, err := c.Src.All()
	if err != nil {
		return nil, err
	}
	if len(b) < 13 {
		return nil, core.Malformed("GIF header is truncated")
	}
	p := core.NewPlan(c.Src)
	table := func(flags byte) int {
		if flags&0x80 == 0 {
			return 0
		}
		return 3 << (flags&7 + 1)
	}
	pos := 13 + table(b[10])
	// sub-blocks: returns the position after the terminator and the payload
	blocks := func(at int) (int, []byte, bool) {
		var data []byte
		for at < len(b) {
			n := int(b[at])
			if n == 0 {
				return at + 1, data, true
			}
			if at+1+n > len(b) {
				break
			}
			data = append(data, b[at+1:at+1+n]...)
			at += 1 + n
		}
		return len(b), data, false
	}
	cut := func() (*core.Plan, error) {
		c.Partial("the GIF ends early; the remaining bytes were kept as they are")
		p.Copy(int64(pos), int64(len(b)-pos))
		return p, nil
	}
	if pos > len(b) {
		return nil, core.Malformed("GIF colour table is truncated")
	}
	p.Copy(0, int64(pos))
	for pos < len(b) {
		switch b[pos] {
		case 0x3B:
			p.Copy(int64(pos), 1)
			if pos++; pos < len(b) {
				trailer(c, int64(pos))
			}
			return p, nil
		case 0x2C:
			if pos+11 > len(b) {
				return cut()
			}
			at := pos + 10 + table(b[pos+9]) + 1
			if at > len(b) {
				return cut()
			}
			for at < len(b) && b[at] != 0 {
				at += 1 + int(b[at])
			}
			if at >= len(b) {
				return cut()
			}
			p.Copy(int64(pos), int64(at+1-pos))
			pos = at + 1
		case 0x21:
			if pos+2 > len(b) {
				return cut()
			}
			end, data, ok := blocks(pos + 2)
			if !ok {
				return cut()
			}
			keep := true
			switch b[pos+1] {
			case 0xFE:
				keep = false
				meta.KV(c, "comment extension", "Comment", meta.Latin(data))
			case 0xFF:
				keep = gifApp(c, data, b[pos:end])
			}
			if keep {
				p.Copy(int64(pos), int64(end-pos))
			}
			pos = end
		default:
			return cut()
		}
	}
	return cut()
}

func gifApp(c *core.Ctx, data, raw []byte) (keep bool) {
	id := string(data[:min(11, len(data))])
	switch {
	case id == "NETSCAPE2.0", id == "ANIMEXTS1.0":
		return true
	case strings.HasPrefix(id, "ICCRGBG1"):
		keep = c.Opt.Keeps("icc")
		icc(c, "ICC extension", keep)
		return keep
	case strings.HasPrefix(id, "C2PA_GIF"):
		act := c2paAction(c)
		meta.Manifest(c, "C2PA_GIF extension", data[11:], act)
		return act == core.Keep
	case id == "XMP DataXMP":
		// The packet is stored raw, followed by a 256-byte "magic trailer".
		x := raw[min(14, len(raw)):]
		if i := bytes.LastIndex(x, []byte("?>")); i >= 0 {
			x = x[:i+2]
		}
		meta.XMP(c, "XMP extension", x)
		return false
	}
	c.Add(core.Finding{Rule: "meta.unknown", Where: "application extension", Detail: id, Bytes: int64(len(data))})
	return false
}
