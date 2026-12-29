package c2pa

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"

	"github.com/savagine/marklessx/internal/core"
)

// box is a JUMBF superbox with its description decoded.
type box struct {
	label    string
	uuid     []byte
	body     []byte // everything after the superbox header: what C2PA hashes
	children []box
	content  []content
}

type content struct {
	typ  string
	data []byte
}

// eachBox walks ISO box framing.
func eachBox(b []byte, fn func(typ string, payload []byte) error) error {
	for len(b) >= 8 {
		n, h := uint64(binary.BigEndian.Uint32(b)), uint64(8)
		typ := string(b[4:8])
		switch n {
		case 0:
			n = uint64(len(b))
		case 1:
			if len(b) < 16 {
				return core.Malformed("truncated JUMBF box")
			}
			n, h = binary.BigEndian.Uint64(b[8:]), 16
		}
		if n < h || n > uint64(len(b)) {
			return core.Malformed("JUMBF box %q has a bad length", core.Printable(typ, 8))
		}
		if err := fn(typ, b[h:n]); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func parseSuper(body []byte, depth int) (box, error) {
	out := box{body: body}
	if depth > 16 {
		return out, core.Malformed("JUMBF nesting is too deep")
	}
	first := true
	err := eachBox(body, func(typ string, p []byte) error {
		if first {
			first = false
			if typ != "jumd" || len(p) < 17 {
				return core.Malformed("JUMBF superbox has no description")
			}
			out.uuid = p[:16]
			if p[16]&2 != 0 {
				label, _, _ := bytes.Cut(p[17:], []byte{0})
				out.label = string(label)
			}
			return nil
		}
		if typ == "jumb" {
			c, err := parseSuper(p, depth+1)
			if err != nil {
				return err
			}
			out.children = append(out.children, c)
			return nil
		}
		out.content = append(out.content, content{typ, p})
		return nil
	})
	return out, err
}

func (b *box) child(prefix string) *box {
	for i := range b.children {
		if l := b.children[i].label; l == prefix || strings.HasPrefix(l, prefix+".v") {
			return &b.children[i]
		}
	}
	return nil
}

func (b *box) first(typ string) []byte {
	for _, c := range b.content {
		if c.typ == typ {
			return c.data
		}
	}
	return nil
}

// Action is one entry of a c2pa.actions assertion.
type Action struct {
	Action     string `json:"action"`
	When       string `json:"when,omitempty"`
	Agent      string `json:"software_agent,omitempty"`
	SourceType string `json:"digital_source_type,omitempty"`
	Model      string `json:"model,omitempty"`
}

// Manifest is the readable content of one C2PA manifest.
type Manifest struct {
	Label       string     `json:"label"`
	Active      bool       `json:"active"`
	Generator   string     `json:"claim_generator,omitempty"`
	Title       string     `json:"title,omitempty"`
	Actions     []Action   `json:"actions,omitempty"`
	Ingredients []string   `json:"ingredients,omitempty"`
	Assertions  []string   `json:"assertions,omitempty"`
	Validation  Validation `json:"validation"`

	box   box
	claim any
	raw   []byte // CBOR claim as signed
}

// Store is a parsed manifest store. The active manifest is the last one.
type Store struct{ Manifests []*Manifest }

// Active returns the manifest that describes the current file.
func (s *Store) Active() *Manifest {
	if len(s.Manifests) == 0 {
		return nil
	}
	return s.Manifests[len(s.Manifests)-1]
}

// Parse decodes a manifest store. Zero padding after the store is accepted.
func Parse(b []byte) (*Store, error) {
	if len(b) < 8 || string(b[4:8]) != "jumb" {
		return nil, core.Malformed("not a JUMBF superbox")
	}
	n := uint64(binary.BigEndian.Uint32(b))
	if n >= 8 && n < uint64(len(b)) {
		b = b[:n]
	}
	var root box
	err := eachBox(b, func(_ string, p []byte) (err error) {
		root, err = parseSuper(p, 0)
		return err
	})
	if err != nil {
		return nil, err
	}
	if root.label != "c2pa" {
		return nil, core.Malformed("JUMBF box is not a C2PA manifest store")
	}
	s := &Store{}
	for _, c := range root.children {
		s.Manifests = append(s.Manifests, readManifest(c))
	}
	if len(s.Manifests) == 0 {
		return nil, core.Malformed("C2PA manifest store is empty")
	}
	s.Active().Active = true
	return s, nil
}

func agent(v any) string {
	switch a := untag(v).(type) {
	case string:
		return a
	case map[any]any:
		return strings.TrimSpace(str(a, "name") + " " + str(a, "version"))
	case []any:
		var names []string
		for _, x := range a {
			if n := agent(x); n != "" {
				names = append(names, n)
			}
		}
		return strings.Join(names, ", ")
	}
	return ""
}

func (b *box) value() any {
	if d := b.first("cbor"); d != nil {
		v, _ := decodeCBOR(d)
		return untag(v)
	}
	if d := b.first("json"); d != nil {
		var v any
		if json.Unmarshal(d, &v) == nil {
			return fromJSON(v)
		}
	}
	return nil
}

func fromJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[any]any, len(x))
		for k, e := range x {
			m[k] = fromJSON(e)
		}
		return m
	case []any:
		for i := range x {
			x[i] = fromJSON(x[i])
		}
	}
	return v
}

func readManifest(b box) *Manifest {
	m := &Manifest{Label: b.label, box: b}
	if c := b.child("c2pa.claim"); c != nil {
		m.raw = c.first("cbor")
		m.claim = c.value()
	}
	m.Title = str(m.claim, "dc:title")
	m.Generator = agent(get(m.claim, "claim_generator_info"))
	if g := str(m.claim, "claim_generator"); m.Generator == "" {
		m.Generator = g
	}
	store := b.child("c2pa.assertions")
	if store == nil {
		return m
	}
	for i := range store.children {
		a := &store.children[i]
		m.Assertions = append(m.Assertions, a.label)
		base, _, _ := strings.Cut(a.label, "__")
		switch {
		case strings.HasPrefix(base, "c2pa.actions"):
			for _, e := range list(a.value(), "actions") {
				act := Action{
					Action:     str(e, "action"),
					When:       str(e, "when"),
					Agent:      agent(get(e, "softwareAgent")),
					SourceType: str(e, "digitalSourceType"),
				}
				p := get(e, "parameters")
				for _, k := range []string{"model_name", "model", "model_id", "modelName"} {
					if act.Model == "" {
						act.Model = str(p, k)
					}
				}
				if act.SourceType == "" {
					act.SourceType = str(p, "digitalSourceType")
				}
				m.Actions = append(m.Actions, act)
			}
		case strings.HasPrefix(base, "c2pa.ingredient"):
			v := a.value()
			name := str(v, "dc:title")
			if name == "" {
				name = str(v, "title")
			}
			if name == "" {
				name = base
			}
			if r := str(v, "relationship"); r != "" {
				name += " (" + r + ")"
			}
			m.Ingredients = append(m.Ingredients, name)
		}
	}
	return m
}

// IsAISource reports whether an IPTC digital source type means that AI made or
// altered the content, and whether it was made entirely by AI.
func IsAISource(uri string) (ai, full bool) {
	i := strings.LastIndexAny(uri, "/:")
	switch strings.ToLower(strings.TrimSpace(uri[i+1:])) {
	case "trainedalgorithmicmedia", "trainedalgorithmicdata":
		return true, true
	case "compositewithtrainedalgorithmicmedia", "compositesynthetic", "algorithmicallyenhanced":
		return true, false
	}
	return false, false
}
