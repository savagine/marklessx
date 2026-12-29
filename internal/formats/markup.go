package formats

import (
	"bytes"
	"encoding/base64"
	"html"
	"regexp"
	"strings"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
	"github.com/savagine/marklessx/internal/textmark"
)

// tag is one markup token. kind is '<' for start tags, '/' for end tags, '!'
// for comments and '?' for processing instructions.
type tag struct {
	kind     byte
	from, to int
	name     string
	self     bool
}

// markupTags tokenises just enough of XML and HTML to locate elements.
func markupTags(b []byte, isHTML bool) (out []tag) {
	for i := 0; i < len(b); {
		if len(out) > 1<<23 {
			panic(core.ErrTooComplex)
		}
		j := bytes.IndexByte(b[i:], '<')
		if j < 0 || i+j+1 >= len(b) {
			return out
		}
		i += j
		until := func(s string, from int) int {
			if k := bytes.Index(b[from:], []byte(s)); k >= 0 {
				return from + k + len(s)
			}
			return len(b)
		}
		rest := b[i:]
		switch {
		case bytes.HasPrefix(rest, []byte("<!--")):
			e := until("-->", i+4)
			out = append(out, tag{kind: '!', from: i, to: e})
			i = e
			continue
		case bytes.HasPrefix(rest, []byte("<![CDATA[")):
			i = until("]]>", i)
			continue
		case rest[1] == '?':
			e := until("?>", i)
			out = append(out, tag{kind: '?', from: i, to: e})
			i = e
			continue
		case rest[1] == '!':
			i++
			continue
		}
		t := tag{kind: '<', from: i}
		p := i + 1
		if b[p] == '/' {
			t.kind = '/'
			p++
		}
		s := p
		for p < len(b) && b[p] != '>' && b[p] != '/' && b[p] > ' ' {
			p++
		}
		t.name = string(b[s:p])
		if t.name == "" {
			i++
			continue
		}
		if isHTML {
			t.name = strings.ToLower(t.name)
		}
		for p < len(b) && b[p] != '>' {
			if q := b[p]; (q == '"' || q == '\'') && b[p-1] == '=' {
				k := bytes.IndexByte(b[p+1:], q)
				if k < 0 {
					return out
				}
				p += k + 1
			}
			p++
		}
		if p >= len(b) {
			return out
		}
		t.self = b[p-1] == '/'
		t.to = p + 1
		out = append(out, t)
		i = t.to
		if isHTML && t.kind == '<' && (t.name == "script" || t.name == "style" || t.name == "textarea") {
			k := indexFold(b[i:], "</"+t.name)
			if k < 0 {
				return out // browsers treat the rest as its content
			}
			i += k
		}
	}
	return out
}

// closing finds the end tag of every start tag in one pass; -1 means none.
func closing(tags []tag) []int {
	out := make([]int, len(tags))
	open := map[string][]int{}
	for i, t := range tags {
		out[i] = -1
		switch {
		case t.self:
		case t.kind == '<':
			open[t.name] = append(open[t.name], i)
		case t.kind == '/':
			if s := open[t.name]; len(s) > 0 {
				out[s[len(s)-1]] = i
				open[t.name] = s[:len(s)-1]
			}
		}
	}
	return out
}

// element returns the end of the element that starts at tags[i] and the index
// of its closing tag, which is i when it has none.
func element(tags []tag, end []int, i int) (to, last int) {
	if k := end[i]; k >= 0 {
		return tags[k].to, k
	}
	return tags[i].to, i
}

// indexFold is bytes.Index for a lower-case ASCII needle, ignoring case.
func indexFold(b []byte, needle string) int {
	for i := 0; i+len(needle) <= len(b); i++ {
		k := bytes.IndexByte(b[i:], needle[0])
		if k < 0 || i+k+len(needle) > len(b) {
			return -1
		}
		i += k
		if strings.EqualFold(string(b[i:i+len(needle)]), needle) {
			return i
		}
	}
	return -1
}

var attrRe = regexp.MustCompile(`([^\s=<>"'/]+)\s*=\s*("[^"]*"|'[^']*'|[^\s"'>]+)`)

func attr(b []byte, name string) string {
	for _, m := range attrRe.FindAllSubmatch(b, -1) {
		if strings.EqualFold(string(m[1]), name) {
			return html.UnescapeString(strings.Trim(string(m[2]), `"'`))
		}
	}
	return ""
}

type cutter struct {
	b    []byte
	out  []byte
	pos  int
	used bool
}

func (k *cutter) cut(from, to int) {
	if from < k.pos {
		return
	}
	k.out = append(k.out, k.b[k.pos:from]...)
	k.pos, k.used = to, true
}

func (k *cutter) bytes() []byte {
	if !k.used {
		return k.b
	}
	return append(k.out, k.b[k.pos:]...)
}

var dataURI = regexp.MustCompile(`data:(image/[a-zA-Z0-9.+-]+|application/pdf|audio/[a-zA-Z0-9.+-]+|video/[a-zA-Z0-9.+-]+);base64,([A-Za-z0-9+/=\s]{32,})`)

// embedded cleans files stored as base64 data URIs.
func embedded(c *core.Ctx, b []byte) []byte {
	if !bytes.Contains(b, []byte(";base64,")) {
		return b
	}
	return dataURI.ReplaceAllFunc(b, func(m []byte) []byte {
		g := dataURI.FindSubmatch(m)
		raw := strings.Join(strings.Fields(string(g[2])), "")
		d, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return m
		}
		n := nested(c, "embedded "+string(g[1]), "", d, "image", "audio", "video", "document")
		if bytes.Equal(n, d) {
			return m
		}
		return []byte("data:" + string(g[1]) + ";base64," + base64.StdEncoding.EncodeToString(n))
	})
}

func inlineManifest(c *core.Ctx, where string, text []byte, act core.Action) {
	d, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(text)), ""))
	if err != nil {
		c.Add(core.Finding{Rule: "c2pa.manifest", Action: act, Where: where, Detail: "unreadable"})
		return
	}
	meta.Manifest(c, where, d, act)
}

var svgPrivate = regexp.MustCompile(`\s(?:sodipodi:docname|sodipodi:absref|inkscape:export-filename|inkscape:version|sodipodi:version|inkscape:export-[xy]dpi)\s*=\s*(?:"[^"]*"|'[^']*')`)

func processSVG(c *core.Ctx) (*core.Plan, error) {
	b, err := c.Src.All()
	if err != nil {
		return nil, err
	}
	tags := markupTags(b, false)
	ends := closing(tags)
	k := &cutter{b: b}
	for i := 0; i < len(tags); i++ {
		t := tags[i]
		raw := b[t.from:t.to]
		switch {
		case t.kind == '!':
			meta.KV(c, "XML comment", "comment", strings.TrimSpace(strings.TrimSuffix(string(raw[4:]), "-->")))
			k.cut(t.from, t.to)
		case t.kind == '?' && bytes.HasPrefix(raw, []byte("<?xpacket")):
			k.cut(t.from, t.to)
		case t.kind == '<' && (t.name == "metadata" || strings.HasSuffix(t.name, ":metadata") || t.name == "x:xmpmeta" || t.name == "rdf:RDF" || t.name == "sodipodi:namedview"):
			end, last := element(tags, ends, i)
			body := b[t.from:end]
			act := core.Remove
			found := false
			for j := i; j < last; j++ {
				if n := tags[j].name; tags[j].kind == '<' && (n == "manifest" || strings.HasSuffix(n, ":manifest")) {
					e, x := element(tags, ends, j)
					act = c2paAction(c)
					inlineManifest(c, "c2pa:manifest element", b[tags[j].to:max(tags[j].to, min(e, tags[x].from))], act)
					found = true
				}
			}
			if !found {
				meta.XMP(c, "<"+t.name+">", body)
			}
			if act == core.Remove {
				k.cut(t.from, end)
			}
			i = last
		case t.kind == '<' && t.name == "desc":
			end, last := element(tags, ends, i)
			if last > i {
				if s := strings.TrimSpace(string(b[t.to:tags[last].from])); strings.HasPrefix(strings.ToLower(s), "created with") || meta.Tool(s, false) != "" {
					meta.KV(c, "<desc>", "generator", s)
					k.cut(t.from, end)
				}
			}
		case t.kind == '<':
			for _, m := range svgPrivate.FindAllIndex(raw, -1) {
				a := strings.TrimSpace(string(raw[m[0]:m[1]]))
				key, val, _ := strings.Cut(a, "=")
				rule := "meta.software"
				if strings.Contains(key, "docname") || strings.Contains(key, "filename") || strings.Contains(key, "absref") {
					rule = "privacy.id"
				}
				c.Add(core.Finding{Rule: rule, Where: "<" + core.Printable(t.name, 40) + ">", Detail: key + ": " + strings.Trim(val, `"' `), Offset: int64(t.from + m[0])})
				k.cut(t.from+m[0], t.from+m[1])
			}
		}
	}
	out := embedded(c, k.bytes())
	out = textmark.Clean(c, out, textmark.Mode{Markup: true}, textManifest(c))
	return replaced(c, b, out), nil
}

var (
	chatAttr   = regexp.MustCompile(`\s(?:data-message-(?:id|author-role|model-slug)|data-is-(?:last|only)-node|data-turn(?:-id)?|data-testid="conversation-turn[^"]*"|data-start="\d+"(?:\s+data-end="\d+")|data-sourcepos)(?:\s*=\s*(?:"[^"]*"|'[^']*'))?`)
	provenance = regexp.MustCompile(`(?i)c2pa|content.?credential|ai[-_ ]generated|generated (?:by|with)|trainedAlgorithmicMedia|created with`)
)

func processHTML(c *core.Ctx) (*core.Plan, error) {
	b, err := c.Src.All()
	if err != nil {
		return nil, err
	}
	tags := markupTags(b, true)
	ends := closing(tags)
	k := &cutter{b: b}
	line := func(from, to int) { // take the whole line when nothing else is on it
		s, e := from, to
		for s > 0 && (b[s-1] == ' ' || b[s-1] == '\t') {
			s--
		}
		for e < len(b) && (b[e] == ' ' || b[e] == '\t' || b[e] == '\r') {
			e++
		}
		if (s == 0 || b[s-1] == '\n') && e < len(b) && b[e] == '\n' {
			from, to = s, e+1
		}
		k.cut(from, to)
	}
	for i, t := range tags {
		raw := b[t.from:t.to]
		if t.kind == '!' {
			s := strings.TrimSpace(strings.TrimSuffix(string(raw[4:]), "-->"))
			if strings.Contains(s, "C2PA MANIFEST-----") {
				continue // handled as a text manifest
			}
			if provenance.MatchString(s) || meta.Tool(s, false) != "" {
				meta.KV(c, "HTML comment", "generator", s)
				line(t.from, t.to)
			}
			continue
		}
		if t.kind != '<' {
			continue
		}
		switch t.name {
		case "meta":
			n, v := strings.ToLower(attr(raw, "name")), attr(raw, "content")
			if n == "" {
				n = strings.ToLower(attr(raw, "property"))
			}
			if n == "generator" || strings.HasPrefix(n, "ai-") || strings.HasPrefix(n, "ai:") || strings.Contains(n, "ai-generated") ||
				strings.Contains(n, "digitalsourcetype") || strings.HasPrefix(n, "c2pa") {
				if strings.Contains(n, "ai-generated") || strings.HasPrefix(n, "ai-") || strings.HasPrefix(n, "ai:") {
					c.Add(core.Finding{Rule: "ai.generator", Where: "<meta>", Detail: n + ": " + v, Tool: meta.Tool(v, true), Offset: int64(t.from)})
				} else {
					meta.KV(c, "<meta>", n, v)
				}
				line(t.from, t.to)
			}
		case "link":
			if strings.EqualFold(attr(raw, "rel"), "c2pa-manifest") {
				act := c2paAction(c)
				c.Add(core.Finding{Rule: "c2pa.reference", Action: act, Where: "<link>", Detail: attr(raw, "href"), Offset: int64(t.from)})
				if act == core.Remove {
					line(t.from, t.to)
				}
			}
		case "script":
			end, last := element(tags, ends, i)
			typ := strings.ToLower(attr(raw, "type"))
			switch {
			case typ == "application/c2pa" && last > i:
				act := c2paAction(c)
				inlineManifest(c, "<script>", b[t.to:tags[last].from], act)
				if act == core.Remove {
					line(t.from, end)
				}
			case typ == "application/ld+json" && last > i:
				if body := string(b[t.to:tags[last].from]); strings.Contains(body, "lgorithmicMedia") {
					c.Add(core.Finding{Rule: "ai.source-type", Action: core.Keep, Where: "JSON-LD", Detail: "structured data declares an AI source; edit it by hand if needed", Offset: int64(t.from)})
				}
			}
		default:
			for _, m := range chatAttr.FindAllIndex(raw, -1) {
				c.Add(core.Finding{Rule: "ai.chat-artifact", Where: "<" + core.Printable(t.name, 40) + ">", Detail: strings.TrimSpace(string(raw[m[0]:m[1]])), Offset: int64(t.from + m[0])})
				k.cut(t.from+m[0], t.from+m[1])
			}
		}
	}
	out := embedded(c, k.bytes())
	out = textmark.Clean(c, out, textmark.Mode{Markup: true}, textManifest(c))
	return replaced(c, b, out), nil
}
