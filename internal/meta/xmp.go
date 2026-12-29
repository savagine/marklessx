package meta

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"strings"

	"github.com/savagine/marklessx/internal/c2pa"
	"github.com/savagine/marklessx/internal/core"
)

// XMP reports what an XMP packet reveals.
func XMP(c *core.Ctx, where string, b []byte) {
	c.Add(core.Finding{Rule: "meta.xmp", Where: where, Bytes: int64(len(b))})
	d := xml.NewDecoder(bytes.NewReader(bytes.Trim(b, "\x00")))
	d.Strict = false
	d.CharsetReader = nil
	var stack []string
	seen := map[string]bool{}
	emit := func(key, val string) {
		val = strings.TrimSpace(val)
		if val == "" || seen[key+val] || len(seen) > 100_000 {
			return
		}
		seen[key+val] = true
		if strings.EqualFold(key, "provenance") && strings.Contains(val, "://") {
			c.Add(core.Finding{Rule: "c2pa.reference", Where: where, Detail: val})
			return
		}
		KVNotable(c, where, key, val)
	}
	for {
		tok, err := d.RawToken()
		if err != nil {
			return
		}
		switch t := tok.(type) {
		case xml.StartElement:
			stack = append(stack, t.Name.Local)
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
					continue
				}
				if a.Name.Local == "resource" && len(stack) > 0 {
					emit(property(stack), a.Value)
					continue
				}
				emit(a.Name.Local, a.Value)
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				emit(property(stack), string(t))
			}
		}
	}
}

// property skips the RDF containers between a property and its text.
func property(stack []string) string {
	for i := len(stack) - 1; i >= max(0, len(stack)-32); i-- {
		switch stack[i] {
		case "li", "Bag", "Seq", "Alt", "Description", "value":
			continue
		}
		return stack[i]
	}
	return "xmp"
}

var iptcNames = map[byte]string{
	5: "ObjectName", 25: "Keywords", 55: "DateCreated", 60: "TimeCreated", 62: "DigitalCreationDate", 65: "OriginatingProgram",
	80: "By-line", 85: "By-lineTitle", 90: "City", 92: "Sub-location", 95: "Province-State", 101: "Country",
	105: "Headline", 110: "Credit", 115: "Source", 116: "CopyrightNotice", 118: "Contact", 120: "Caption", 122: "CaptionWriter",
}

// Photoshop reports the contents of a Photoshop image resource block, which is
// where legacy IPTC data lives.
func Photoshop(c *core.Ctx, where string, b []byte) {
	c.Add(core.Finding{Rule: "meta.iptc", Where: where, Bytes: int64(len(b))})
	for len(b) >= 12 && string(b[:4]) == "8BIM" {
		id := binary.BigEndian.Uint16(b[4:])
		p := 6 + (int(b[6])+2)&^1
		if len(b) < p+4 {
			return
		}
		n := int(binary.BigEndian.Uint32(b[p:]))
		p += 4
		if n < 0 || n > len(b)-p {
			return
		}
		data := b[p : p+n]
		switch id {
		case 0x0404:
			IPTC(c, where, data)
		case 0x0409, 0x040C:
			c.Add(core.Finding{Rule: "privacy.thumbnail", Where: where})
		}
		b = b[min(len(b), p+(n+1)&^1):]
	}
}

// IPTC reports IIM records.
func IPTC(c *core.Ctx, where string, b []byte) {
	for len(b) >= 5 && b[0] == 0x1C {
		n := int(binary.BigEndian.Uint16(b[3:]))
		if n >= 0x8000 || n > len(b)-5 {
			return
		}
		if name := iptcNames[b[2]]; b[1] == 2 && name != "" {
			KVNotable(c, where, name, Latin(b[5:5+n]))
		}
		b = b[5+n:]
	}
}

// DisclosureXMP is the packet written by the disclose option: only the IPTC
// digital source type.
func DisclosureXMP(kind string) []byte {
	t := "trainedAlgorithmicMedia"
	if kind == "composite" {
		t = "compositeWithTrainedAlgorithmicMedia"
	}
	return []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
		`<rdf:Description rdf:about="" xmlns:Iptc4xmpExt="http://iptc.org/std/Iptc4xmpExt/2008-02-29/" ` +
		`Iptc4xmpExt:DigitalSourceType="http://cv.iptc.org/newscodes/digitalsourcetype/` + t + `"/></rdf:RDF></x:xmpmeta>`)
}

// Manifest parses, verifies and reports a C2PA manifest store found at where.
func Manifest(c *core.Ctx, where string, data []byte, act core.Action) {
	if len(c.Rep.C2PA) >= 8 { // checking each one can mean hashing the whole file
		c.Add(core.Finding{Rule: "c2pa.manifest", Action: act, Where: where, Detail: "not analysed: the file holds too many manifests", Bytes: int64(len(data))})
		return
	}
	s, err := c2pa.Parse(data)
	if err != nil {
		c.Add(core.Finding{Rule: "c2pa.manifest", Action: act, Where: where, Detail: "unreadable: " + err.Error(), Bytes: int64(len(data))})
		return
	}
	s.Verify(c.Src)
	m := s.Active()
	detail := m.Generator
	if v := m.Validation; v.Signer != "" {
		detail += "; signed by " + v.Signer
	}
	c.Add(core.Finding{Rule: "c2pa.manifest", Action: act, Where: where, Tool: Tool(m.Generator, true), Detail: strings.TrimPrefix(detail, "; "), Bytes: int64(len(data))})
	c.Rep.C2PA = append(c.Rep.C2PA, s.Manifests)
	reported := map[string]bool{}
	for _, m := range s.Manifests {
		for _, a := range m.Actions {
			name := strings.TrimSpace(a.Agent + " " + a.Model)
			if ai, full := c2pa.IsAISource(a.SourceType); ai && !reported["src"] {
				reported["src"] = true
				d := "content edited with AI"
				if full {
					d = "content created by AI"
				}
				if name != "" {
					d += " with " + name
				}
				t := Tool(name, true)
				if t == "" {
					t = Tool(m.Generator+" "+m.Validation.Signer, true)
				}
				c.Add(core.Finding{Rule: "ai.source-type", Action: act, Where: where, Tool: t, Detail: d})
			}
			if strings.HasPrefix(a.Action, "c2pa.watermarked") && !reported["wm"] {
				reported["wm"] = true
				d := "stays after metadata is removed"
				if name != "" {
					d = name + "; " + d
				}
				c.Add(core.Finding{Rule: "pixel.declared", Action: core.Detect, Where: where, Detail: d})
			}
		}
		for _, l := range m.Assertions {
			if strings.HasPrefix(l, "c2pa.soft-binding") && !reported["wm"] {
				reported["wm"] = true
				c.Add(core.Finding{Rule: "pixel.declared", Action: core.Detect, Where: where, Detail: "soft binding assertion; stays after metadata is removed"})
			}
		}
	}
}
