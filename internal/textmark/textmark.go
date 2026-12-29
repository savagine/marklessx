// Package textmark finds and removes characters a reader cannot see: zero-width
// and tag characters, variation-selector payloads, bidi controls, look-alike
// letters and leftover chatbot markup. Characters that a script or emoji really
// needs are preserved.
package textmark

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/savagine/marklessx/internal/core"
)

// Mode tunes cleaning to the kind of text.
type Mode struct {
	// Markup also resolves numeric character references (&#8203;).
	Markup bool
	// Fragment is text inside another document: no byte-order mark handling
	// and no line numbers.
	Fragment bool
}

// Manifest is called with C2PA manifest bytes recovered from text.
type Manifest func(where string, data []byte)

// Clean reports the marks in b and returns the cleaned text. When nothing needs
// to change it returns b itself.
func Clean(c *core.Ctx, b []byte, m Mode, onManifest Manifest) []byte {
	if !m.Fragment && len(b) >= 2 && len(b)%2 == 0 {
		var o binary.ByteOrder
		if b[0] == 0xFF && b[1] == 0xFE {
			o = binary.LittleEndian
		} else if b[0] == 0xFE && b[1] == 0xFF {
			o = binary.BigEndian
		}
		if o != nil {
			return cleanUTF16(c, b, m, o, onManifest)
		}
	}
	out := manifestBlocks(c, b, onManifest)
	if m.Markup && bytes.Contains(out, []byte("&#")) {
		out = entities(c, out)
	}
	if suspicious(out) {
		s := scanner{c: c, src: out, mode: m, onManifest: onManifest}
		out = s.run()
	}
	return artifacts(c, out)
}

func cleanUTF16(c *core.Ctx, b []byte, m Mode, o binary.ByteOrder, onManifest Manifest) []byte {
	u := make([]uint16, len(b)/2-1)
	for i := range u {
		u[i] = o.Uint16(b[2+2*i:])
	}
	utf := []byte(string(utf16.Decode(u)))
	out := Clean(c, utf, m, onManifest)
	if bytes.Equal(out, utf) {
		return b
	}
	res := bytes.Clone(b[:2])
	for _, v := range utf16.Encode([]rune(string(out))) {
		res = append(res, 0, 0)
		o.PutUint16(res[len(res)-2:], v)
	}
	return res
}

// suspicious is the fast path: plain ASCII without control bytes is clean.
func suspicious(b []byte) bool {
	for len(b) >= 8 {
		v := binary.LittleEndian.Uint64(b)
		// high bit set, or any byte below 0x20 or equal to 0x7F
		low := (v - 0x2020202020202020) & ^v
		if (v|low|(v+0x0101010101010101))&0x8080808080808080 != 0 {
			for _, x := range b[:8] {
				if x >= 0x7F || (x < 0x20 && classify(rune(x)) == control) {
					return true
				}
			}
		}
		b = b[8:]
	}
	for _, x := range b {
		if x >= 0x7F || (x < 0x20 && classify(rune(x)) == control) {
			return true
		}
	}
	return false
}

type hit struct {
	rule   string
	action core.Action
	off    int64
	line   int
	col    int
	count  int
	chars  map[rune]int
}

type scanner struct {
	c          *core.Ctx
	src        []byte
	out        []byte
	mode       Mode
	onManifest Manifest

	line, lineStart int
	copied          int // source bytes already copied to out
	hits            []*hit
	perRule         map[string]int
	zero            []rune // zero-width characters removed, in order
	zeroAt          hit
}

func (s *scanner) mark(rule string, act core.Action, off int, r rune) {
	for i := len(s.hits) - 1; i >= 0 && s.hits[i].line == s.line; i-- {
		if h := s.hits[i]; h.rule == rule && h.action == act {
			h.count++
			h.chars[r]++
			return
		}
	}
	k := rule + string(act)
	if s.perRule == nil {
		s.perRule = map[string]int{}
	}
	if s.perRule[k]++; s.perRule[k] > 100 { // merge the rest into the last entry
		for i := len(s.hits) - 1; i >= 0; i-- {
			if h := s.hits[i]; h.rule == rule && h.action == act {
				h.count++
				h.chars[r]++
				return
			}
		}
	}
	s.hits = append(s.hits, &hit{rule, act, int64(off), s.line, utf8.RuneCount(s.src[s.lineStart:off]) + 1, 1, map[rune]int{r: 1}})
}

func (s *scanner) flush(to int) { s.out = append(s.out, s.src[s.copied:to]...); s.copied = to }

// replace substitutes src[from:to] with rep.
func (s *scanner) replace(from, to int, rep string) {
	s.flush(from)
	s.out = append(s.out, rep...)
	s.copied = to
}

func (s *scanner) run() []byte {
	b := s.src
	s.line = 1
	hasRTL, latinN, otherN := false, 0, 0
	for i := 0; i < len(b); {
		if b[i] < utf8.RuneSelf {
			if latin(rune(b[i])) {
				latinN++
			}
			i++
			continue
		}
		r, n := utf8.DecodeRune(b[i:])
		i += n
		hasRTL = hasRTL || rtl(r)
		if in(r, 0x370, 0x52F) {
			otherN++
		}
	}
	fixLookalikes := otherN > 0 && latinN > 4*otherN

	prev := rune(-1)
	wordStart := -1
	for i := 0; i < len(b); {
		r, n := rune(b[i]), 1
		if r >= utf8.RuneSelf {
			r, n = utf8.DecodeRune(b[i:])
		}
		if r == utf8.RuneError && n == 1 { // not UTF-8: leave the byte alone
			prev, wordStart = -1, -1
			i++
			continue
		}
		cl := classify(r)
		if cl == visible {
			if fixLookalikes {
				if unicode.IsLetter(r) || unicode.IsMark(r) {
					if wordStart < 0 {
						wordStart = i
					}
				} else if wordStart >= 0 {
					s.word(wordStart, i)
					wordStart = -1
				}
			}
			if r == '\n' {
				s.line++
				s.lineStart = i + 1
			}
			if s.c.Opt.Typography && r > 0x2000 {
				s.typography(r, i, n)
			}
			prev = r
			i += n
			continue
		}
		if wordStart >= 0 {
			s.word(wordStart, i)
			wordStart = -1
		}
		switch cl {
		case private:
			act := core.Keep
			if s.c.Opt.Strict && !(r >= 0xE200 && r <= 0xE202) {
				act = core.Remove
				s.replace(i, i+n, "")
			}
			if !(r >= 0xE200 && r <= 0xE202) { // chatbot citation markers, handled later
				s.mark("text.private-use", act, i, r)
			}
			prev = r
			i += n
		case control:
			i = s.control(r, i, n)
		case space:
			next, _ := utf8.DecodeRune(b[i+n:])
			s.space(prev, r, next, i, n)
			prev = ' '
			i += n
		default:
			i = s.hidden(prev, i, hasRTL)
		}
	}
	if wordStart >= 0 {
		s.word(wordStart, len(b))
	}
	s.report()
	if s.copied == 0 && s.out == nil {
		return b
	}
	s.flush(len(b))
	return s.out
}

func (s *scanner) control(r rune, i, n int) int {
	end := i + n
	rep := ""
	act := core.Remove
	switch {
	case r == 0x2028 || r == 0x2029 || r == 0x85:
		rep, act = "\n", core.Rewrite
	case r == 0x1B && end < len(s.src) && s.src[end] == '[': // ANSI sequence
		for end++; end < len(s.src) && end < i+32; end++ {
			if x := s.src[end]; x >= 0x40 && x <= 0x7E {
				end++
				break
			}
		}
	}
	s.mark("text.control", act, i, r)
	s.replace(i, end, rep)
	return end
}

func (s *scanner) space(prev, r, next rune, i, n int) {
	digit := func(r rune) bool { return r >= '0' && r <= '9' }
	switch {
	case digit(prev) && digit(next): // digit grouping
		return
	case r == 0xA0 || r == 0x202F || r == 0x2009:
		if strings.ContainsRune("!?:;»%€", next) || prev == '«' { // French typography
			return
		}
	case r == 0x3000 && (cjk(prev) || cjk(next) || prev < 0 || prev == '\n'):
		return
	}
	if r == 0xA0 && !s.c.Opt.Strict {
		s.mark("text.space", core.Keep, i, r)
		return
	}
	s.mark("text.space", core.Rewrite, i, r)
	s.replace(i, i+n, " ")
}

// hidden handles a run of consecutive invisible characters starting at i.
func (s *scanner) hidden(prev rune, i int, hasRTL bool) int {
	var run []rune
	var at []int
	end := i
	for end < len(s.src) {
		r, n := utf8.DecodeRune(s.src[end:])
		if cl := classify(r); cl == visible || cl == control || cl == space || cl == private || (r == utf8.RuneError && n == 1) {
			break
		}
		run = append(run, r)
		at = append(at, end)
		end += n
	}
	at = append(at, end)
	next, _ := utf8.DecodeRune(s.src[end:])
	if end == len(s.src) {
		next = -1
	}

	// Subdivision flags: black flag, tag letters, cancel tag.
	if prev == 0x1F3F4 {
		k := 0
		for k < len(run) && in(run[k], 0xE0030, 0xE007A) {
			k++
		}
		if k >= 2 && k <= 6 && k < len(run) && run[k] == 0xE007F {
			run, at = run[k+1:], at[k+1:]
		}
	}
	// A selector and/or joiner that belongs to the surrounding glyphs.
	if len(run) > 0 && classify(run[0]) == variation && selectorFits(prev, run[0]) &&
		(len(run) == 1 || classify(run[1]) != variation) {
		run, at = run[1:], at[1:]
	}
	if len(run) == 1 {
		r := run[0]
		switch {
		case r == 0x200D && emoji(prev) && emoji(next),
			(r == 0x200D || r == 0x200C) && complexScript(prev),
			r == 0x200B && (unspacedScript(prev) || unspacedScript(next)),
			(r == 0x115F || r == 0x1160) && (in(prev, 0x1100, 0x11FF) || in(next, 0x1100, 0x11FF)),
			r == 0xFEFF && at[0] == 0 && !s.mode.Fragment && !s.c.Opt.Strict:
			run = nil
		}
	}
	if len(run) == 0 {
		return end
	}

	if s.payload(run, at[0]) && s.c.Opt.Keeps("c2pa") {
		return end
	}
	for k, r := range run {
		rule := "text.zero-width"
		switch classify(r) {
		case variation:
			rule = "text.variation"
		case tagChar:
			rule = "text.tags"
		case bidi:
			if hasRTL {
				if r >= 0x202D && r <= 0x202E {
					s.mark("text.bidi", core.Keep, at[k], r)
				}
				continue
			}
			rule = "text.bidi"
		default:
			if len(s.zero) == 0 {
				s.zeroAt = hit{off: int64(at[k]), line: s.line}
			}
			if len(s.zero) < 1<<16 {
				s.zero = append(s.zero, r)
			}
		}
		s.mark(rule, core.Remove, at[k], r)
		s.replace(at[k], at[k+1], "")
	}
	return end
}

// payload decodes byte sequences carried by tag characters or selectors. It
// reports whether they are a C2PA text manifest.
func (s *scanner) payload(run []rune, off int) bool {
	var tags, sel []byte
	for _, r := range run {
		switch {
		case in(r, 0xE0020, 0xE007E):
			tags = append(tags, byte(r-0xE0000))
		case in(r, 0xFE00, 0xFE0F):
			sel = append(sel, byte(r-0xFE00))
		case in(r, 0xE0100, 0xE01EF):
			sel = append(sel, byte(r-0xE0100+16))
		}
	}
	if len(tags) >= 2 {
		s.message("tag characters", string(tags), off)
	}
	if len(sel) >= 13 && string(sel[:8]) == "C2PATXT\x00" {
		data := sel[13:]
		if n := binary.BigEndian.Uint32(sel[9:]); uint64(n) <= uint64(len(data)) {
			data = data[:n]
		}
		if s.onManifest != nil {
			s.onManifest("text variation selectors", data)
		}
		return true
	} else if len(sel) >= 2 {
		if t := readable(sel); t != "" {
			s.message("variation selectors", t, off)
		} else {
			s.message("variation selectors", fmt.Sprintf("%d bytes: %x", len(sel), sel[:min(len(sel), 32)]), off)
		}
	}
	return false
}

func (s *scanner) message(how, text string, off int) {
	f := core.Finding{Rule: "text.payload", Where: how, Detail: text, Offset: int64(off)}
	if !s.mode.Fragment {
		f.Line, f.Column = s.line, utf8.RuneCount(s.src[s.lineStart:off])+1
	}
	s.c.Add(f)
}

func readable(b []byte) string {
	if !utf8.Valid(b) {
		return ""
	}
	for _, r := range string(b) {
		if !unicode.IsPrint(r) && r != '\n' && r != '\t' {
			return ""
		}
	}
	return string(b)
}

// binaryMessage tries to read zero-width characters as bits: the scheme used
// by common text steganography tools.
func binaryMessage(z []rune) string {
	var syms []rune
	for _, r := range z {
		if !slices.Contains(syms, r) {
			syms = append(syms, r)
		}
	}
	if len(syms) < 2 || len(syms) > 3 {
		return ""
	}
	for _, one := range syms {
		for _, zero := range syms {
			if one == zero {
				continue
			}
			var out []byte
			var cur, n uint
			for _, r := range z {
				if r != one && r != zero { // separator
					continue
				}
				cur <<= 1
				if r == one {
					cur |= 1
				}
				if n++; n == 8 {
					out = append(out, byte(cur))
					cur, n = 0, 0
				}
			}
			if t := readable(out); n == 0 && len(out) >= 2 && t != "" {
				return t
			}
		}
	}
	return ""
}

func (s *scanner) word(from, to int) {
	w := s.src[from:to]
	hasLatin, fakes := false, 0
	for _, r := range string(w) {
		switch {
		case lookalikes[r] != 0:
			fakes++
		case latin(r):
			hasLatin = true
		case !unicode.IsMark(r):
			return // a real word of another script
		}
	}
	if !hasLatin || fakes == 0 {
		return
	}
	for i, r := range string(w) {
		if l := lookalikes[r]; l != 0 {
			s.mark("text.homoglyph", core.Rewrite, from+i, r)
			s.replace(from+i, from+i+utf8.RuneLen(r), string(l))
		}
	}
}

func (s *scanner) typography(r rune, i, n int) {
	rep := ""
	switch r {
	case '“', '”', '„', '‟':
		rep = `"`
	case '‘', '’', '‚', '‛':
		rep = "'"
	case '–', '‑', '‒', '―':
		rep = "-"
	case '—':
		rep = "-"
		if i > 0 && s.src[i-1] != ' ' && i+n < len(s.src) && s.src[i+n] != ' ' {
			rep = " - "
		}
	case '…':
		rep = "..."
	default:
		return
	}
	s.mark("text.typography", core.Rewrite, i, r)
	s.replace(i, i+n, rep)
}

func (s *scanner) report() {
	if t := binaryMessage(s.zero); t != "" {
		s.c.Add(core.Finding{Rule: "text.payload", Where: "zero-width characters", Detail: t, Offset: s.zeroAt.off, Line: s.zeroAt.line})
	}
	for _, h := range s.hits {
		f := core.Finding{Rule: h.rule, Action: h.action, Detail: describe(h.chars), Offset: h.off, Count: h.count}
		if !s.mode.Fragment {
			f.Line, f.Column = h.line, h.col
		}
		s.c.Add(f)
	}
}

func describe(chars map[rune]int) string {
	keys := make([]rune, 0, len(chars))
	for r := range chars {
		keys = append(keys, r)
	}
	slices.SortFunc(keys, func(a, b rune) int {
		if d := chars[b] - chars[a]; d != 0 {
			return d
		}
		return int(a - b)
	})
	var parts []string
	for i, r := range keys {
		if i == 6 {
			parts = append(parts, fmt.Sprintf("+%d more", len(keys)-6))
			break
		}
		p := fmt.Sprintf("U+%04X", r)
		if l := lookalikes[r]; l != 0 {
			p += fmt.Sprintf(" (looks like %c)", l)
		}
		if chars[r] > 1 && len(keys) > 1 {
			p += fmt.Sprintf(" ×%d", chars[r])
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ", ")
}

var (
	entityRe   = regexp.MustCompile(`&#(?:[xX]([0-9a-fA-F]{1,6})|([0-9]{1,7}));`)
	blockRe    = regexp.MustCompile(`(?s)-----BEGIN C2PA MANIFEST-----\s*([A-Za-z0-9+/=:.,;_~%&?#@\-\s]{8,}?)\s*-----END C2PA MANIFEST-----`)
	trackRe    = regexp.MustCompile(`(\?|&amp;|&)utm_source=(chatgpt\.com|openai|copilot\.com|perplexity(?:\.ai)?|claude\.ai|gemini(?:\.google\.com)?|grok\.com|chat\.deepseek\.com)(&amp;|&)?`)
	artifactRe = regexp.MustCompile(` ?:?contentReference\[oaicite:\d+\](?:\{index=\d+\})?` +
		`| ?【\d+(?::\d+)?†[^】\n]{0,120}】` +
		"| ?\uE200[a-z_]+(?:\uE202[^\uE200-\uE202\\s]{1,120})*\uE201" +
		`| ?\bcite(?:turn\d+(?:search|view|news|file|image|fetch|academia|reddit)\d+)+` +
		`|\[cite_start\]| ?\[cite: ?\d+(?:, ?\d+)*\]` +
		`| ?<grok-card [a-z_-]+=[^>\n]*>(?:</grok-card>)?` +
		`|oai_citation:\d+‡`)
	artifactHints = [][]byte{[]byte("oaicite"), []byte("†"), []byte("\uE200"), []byte("citeturn"), []byte("[cite"), []byte("<grok-card"), []byte("oai_citation")}
)

func entities(c *core.Ctx, b []byte) []byte {
	chars := map[rune]int{}
	first := -1
	out := entityRe.ReplaceAllFunc(b, func(m []byte) []byte {
		g := entityRe.FindSubmatch(m)
		v, err := strconv.ParseUint(string(g[1]), 16, 32)
		if len(g[2]) > 0 {
			v, err = strconv.ParseUint(string(g[2]), 10, 32)
		}
		r := rune(v)
		if err != nil {
			return m
		}
		switch classify(r) {
		case tagChar:
		case variation:
			if r >= 0xFE00 && r <= 0xFE0F || r <= 0x180F {
				return m
			}
		case zeroWidth:
			if r == 0x200C || r == 0x200D || r == 0xAD {
				return m
			}
		default:
			return m
		}
		if first < 0 {
			first = bytes.Index(b, m)
		}
		chars[r]++
		return nil
	})
	if len(chars) == 0 {
		return b
	}
	n := 0
	for _, x := range chars {
		n += x
	}
	c.Add(core.Finding{Rule: "text.zero-width", Where: "character references", Detail: describe(chars), Offset: int64(first), Count: n})
	return out
}

func lineAt(b []byte, off int) (line, col int) {
	line = 1 + bytes.Count(b[:off], []byte("\n"))
	return line, utf8.RuneCount(b[bytes.LastIndexByte(b[:off], '\n')+1:off]) + 1
}

// manifestBlocks removes the ASCII-armoured C2PA blocks used in source code and
// Markdown, together with the comment line that holds them.
func manifestBlocks(c *core.Ctx, b []byte, onManifest Manifest) []byte {
	if !bytes.Contains(b, []byte("-----BEGIN C2PA MANIFEST-----")) {
		return b
	}
	act := core.Remove
	if c.Opt.Keeps("c2pa") {
		act = core.Keep
	}
	var out []byte
	pos := 0
	line, counted := 1, 0
	for _, m := range blockRe.FindAllSubmatchIndex(b, -1) {
		from, to := m[0], m[1]
		ref := string(b[m[2]:m[3]])
		line += bytes.Count(b[counted:from], []byte("\n"))
		counted = from
		if enc, ok := strings.CutPrefix(ref, "data:application/c2pa;base64,"); ok {
			if data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(enc)); err == nil && onManifest != nil {
				onManifest(fmt.Sprintf("text line %d", line), data)
			}
		} else {
			c.Add(core.Finding{Rule: "c2pa.reference", Action: act, Detail: ref, Line: line, Offset: int64(from)})
		}
		if act == core.Keep {
			continue
		}
		start := bytes.LastIndexByte(b[:from], '\n') + 1
		end := len(b)
		if i := bytes.IndexByte(b[to:], '\n'); i >= 0 {
			end = to + i + 1
		}
		if onlyComment(b[start:from]) && onlyComment(b[to:end]) {
			from, to = start, end
		}
		if from < pos {
			from = pos
		}
		out = append(out, b[pos:from]...)
		pos = to
	}
	if pos == 0 {
		return b
	}
	return append(out, b[pos:]...)
}

func onlyComment(b []byte) bool {
	return len(bytes.Trim(b, " \t\r\n#/*;%!<>-")) == 0
}

// Link removes the tracking parameters chatbots add to links.
func Link(c *core.Ctx, b []byte) []byte {
	return sweep(c, b, trackRe, "ai.tracking", func(m [][]byte) []byte {
		if string(m[1]) == "?" && len(m[3]) > 0 {
			return []byte("?")
		}
		return m[3]
	})
}

func artifacts(c *core.Ctx, b []byte) []byte {
	if bytes.Contains(b, []byte("utm_source=")) {
		b = Link(c, b)
	}
	for _, h := range artifactHints {
		if bytes.Contains(b, h) {
			return sweep(c, b, artifactRe, "ai.chat-artifact", func([][]byte) []byte { return nil })
		}
	}
	return b
}

func sweep(c *core.Ctx, b []byte, re *regexp.Regexp, rule string, rep func([][]byte) []byte) []byte {
	ms := re.FindAllSubmatchIndex(b, -1)
	if len(ms) == 0 {
		return b
	}
	var out []byte
	pos := 0
	for i, m := range ms {
		g := make([][]byte, len(m)/2)
		for k := range g {
			if m[2*k] >= 0 {
				g[k] = b[m[2*k]:m[2*k+1]]
			}
		}
		if i < 100 {
			line, col := lineAt(b, m[0])
			f := core.Finding{Rule: rule, Detail: strings.TrimSpace(string(g[0])), Offset: int64(m[0]), Line: line, Column: col}
			if i == 99 {
				f.Count = len(ms) - 99
			}
			c.Add(f)
		}
		out = append(append(out, b[pos:m[0]]...), rep(g)...)
		pos = m[1]
	}
	return append(out, b[pos:]...)
}
