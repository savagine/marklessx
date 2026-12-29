package core

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Severity ranks a finding. It drives --fail-on and the SARIF level.
type Severity int

// Severities, lowest first.
const (
	Info Severity = iota
	Low
	Medium
	High
)

var severityNames = [...]string{"info", "low", "medium", "high"}

func (s Severity) String() string {
	if s < 0 || int(s) >= len(severityNames) {
		return "info"
	}
	return severityNames[s]
}

// MarshalText implements encoding.TextMarshaler.
func (s Severity) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (s *Severity) UnmarshalText(b []byte) error {
	v, err := ParseSeverity(string(b))
	*s = v
	return err
}

// ParseSeverity reads a severity name.
func ParseSeverity(v string) (Severity, error) {
	for i, n := range severityNames {
		if strings.EqualFold(v, n) {
			return Severity(i), nil
		}
	}
	return Info, fmt.Errorf("unknown severity %q (use info, low, medium or high)", v)
}

// Action is what cleaning does with a finding.
type Action string

// Actions.
const (
	Remove  Action = "remove"  // the data is dropped or blanked
	Rewrite Action = "rewrite" // replaced by a neutral equivalent
	Keep    Action = "keep"    // left in place on purpose (option or safety)
	Detect  Action = "detect"  // outside what lossless cleaning can change
)

// Finding is one mark located in a file.
type Finding struct {
	Rule     string   `json:"rule"`
	Category string   `json:"category"`
	Severity Severity `json:"severity"`
	Action   Action   `json:"action"`
	Where    string   `json:"where,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	Tool     string   `json:"tool,omitempty"`
	Offset   int64    `json:"offset,omitempty"`
	Bytes    int64    `json:"bytes,omitempty"`
	Line     int      `json:"line,omitempty"`
	Column   int      `json:"column,omitempty"`
	Count    int      `json:"count,omitempty"`
}

// Origin summarises what the file says about how it was made.
type Origin struct {
	// AI is "declared" (a label or manifest says so), "indicated" (a generator
	// name, prompt or known watermark was found) or "none" (no signal, which is
	// not evidence that a human made it).
	AI       string   `json:"ai"`
	Tools    []string `json:"tools,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
}

// Report is the result of inspecting one file.
type Report struct {
	Path     string    `json:"path,omitempty"`
	Format   string    `json:"format"`
	MIME     string    `json:"mime,omitempty"`
	Size     int64     `json:"size"`
	Findings []Finding `json:"findings"`
	Origin   Origin    `json:"origin"`
	C2PA     []any     `json:"c2pa,omitempty"`
	Warnings []string  `json:"warnings,omitempty"`
	Error    string    `json:"error,omitempty"`
	// Incomplete is true when part of the file could not be read, so it may
	// hold marks that are not listed.
	Incomplete bool `json:"incomplete,omitempty"`

	seen  map[string]int // findings per rule, severity and action
	work  int64
	limit int64
}

// ErrTooComplex stops files built to waste time or memory.
var ErrTooComplex = fmt.Errorf("%w: it needs far more work than its size justifies", ErrMalformed)

// NewReport starts a report for a file of the given size.
func NewReport(name string, size int64) *Report {
	return &Report{Path: name, Size: size, Format: "unknown", seen: map[string]int{}, limit: 512<<20 + 32*size}
}

// Spend accounts for n bytes of work. It panics with ErrTooComplex once the
// file has used up its allowance; the format dispatcher recovers it.
func (c *Ctx) Spend(n int64) {
	if c.Rep.limit == 0 {
		return
	}
	if c.Rep.work += n; c.Rep.work > c.Rep.limit || n < 0 {
		panic(ErrTooComplex)
	}
}

// Partial records that some of the file was copied without being understood.
func (c *Ctx) Partial(format string, a ...any) {
	c.Rep.Incomplete = true
	c.Warn(format, a...)
}

// CleanReport is the result of cleaning one file.
type CleanReport struct {
	Report
	Changed bool   `json:"changed"`
	Output  string `json:"output,omitempty"`
	OutSize int64  `json:"out_size"`
	// Residual lists removable findings that a second inspection of the output
	// still sees. It is empty unless something went wrong.
	Residual []Finding `json:"residual,omitempty"`
	// Verified is true when the output was read again in full and is clean.
	Verified bool `json:"verified"`
}

// Options control inspection and cleaning.
type Options struct {
	// Deep decodes pixels to look for known open-source watermarks.
	Deep bool `json:"deep,omitempty"`
	// Strict removes data that is harmless or affects presentation slightly:
	// colour profiles, private-use characters, no-break spaces, reviewer names.
	Strict bool `json:"strict,omitempty"`
	// Typography also turns smart quotes, long dashes and ellipses into ASCII.
	Typography bool `json:"typography,omitempty"`
	// Keep names data to leave alone: c2pa, icc, orientation, tags.
	Keep []string `json:"keep,omitempty"`
	// Disclose writes a minimal IPTC digital source type into cleaned images,
	// so private data goes but the AI disclosure stays: ai or composite.
	Disclose string `json:"disclose,omitempty"`
}

// KeepNames are the accepted values of Options.Keep.
var KeepNames = []string{"c2pa", "icc", "orientation", "tags"}

// Validate rejects unknown option values.
func (o Options) Validate() error {
	for _, k := range o.Keep {
		ok := false
		for _, n := range KeepNames {
			ok = ok || n == k
		}
		if !ok {
			return fmt.Errorf("unknown keep value %q (use %s)", k, strings.Join(KeepNames, ", "))
		}
	}
	switch o.Disclose {
	case "", "ai", "composite":
		return nil
	}
	return fmt.Errorf("unknown disclose value %q (use ai or composite)", o.Disclose)
}

// Keeps reports whether name must be preserved.
func (o Options) Keeps(name string) bool {
	for _, k := range o.Keep {
		if k == name {
			return true
		}
	}
	return !o.Strict && (name == "icc" || name == "orientation")
}

// Ctx is the state of one file being processed. Handlers report findings and
// build the cleaned file in the same pass, so what inspect promises is exactly
// what clean does.
type Ctx struct {
	Src    *Source
	Name   string
	Opt    Options
	Rep    *Report
	Prefix string
	Depth  int
	// Action overrides the default action for findings added while set.
	Action Action
}

// maxPerRule bounds the report. The limit applies to each kind of finding, so
// a flood of harmless ones cannot hide a serious one.
const maxPerRule = 200

// Add records a finding, completing it from the rule table.
func (c *Ctx) Add(f Finding) {
	r, ok := Rules[f.Rule]
	if !ok {
		panic("core: unknown rule " + f.Rule)
	}
	f.Category = r.Category
	if f.Severity == 0 {
		f.Severity = r.Severity
	}
	if f.Action == "" {
		f.Action = c.Action
	}
	if f.Action == "" {
		f.Action = r.Action
	}
	if c.Rep.seen != nil {
		k := fmt.Sprint(f.Rule, f.Severity, f.Action)
		if c.Rep.seen[k]++; c.Rep.seen[k] > maxPerRule {
			c.Warn("only the first %d findings of each kind are listed", maxPerRule)
			return
		}
	}
	f.Where = strings.TrimSuffix(c.Prefix+f.Where, " › ")
	if c.Depth > 0 || c.Prefix != "" {
		f.Line, f.Column = 0, 0 // a position inside an embedded file says nothing about this one
	}
	f.Detail = Printable(f.Detail, 240)
	c.Rep.Findings = append(c.Rep.Findings, f)
}

// Warn records a caveat for the user.
func (c *Ctx) Warn(format string, a ...any) {
	m := fmt.Sprintf(format, a...)
	if !strings.HasPrefix(m, "only the first") {
		m = c.Prefix + m
	}
	for _, w := range c.Rep.Warnings {
		if w == m {
			return
		}
	}
	if len(c.Rep.Warnings) < 100 {
		c.Rep.Warnings = append(c.Rep.Warnings, m)
	}
}

// With runs fn with a default action for the findings it adds.
func (c *Ctx) With(a Action, fn func()) {
	old := c.Action
	c.Action = a
	fn()
	c.Action = old
}

// Printable shortens s and escapes control and invisible characters, so report
// output can never smuggle terminal escapes or hidden text.
func Printable(s string, limit int) string {
	var b strings.Builder
	n := 0
	space := false
	for _, r := range s {
		if n >= limit {
			b.WriteString("…")
			break
		}
		switch {
		case r == '\n' || r == '\t' || r == '\r' || r == ' ':
			if !space && b.Len() > 0 {
				b.WriteByte(' ')
				n++
			}
			space = true
			continue
		case r == utf8.RuneError:
			b.WriteRune('\uFFFD')
		case !unicode.IsPrint(r):
			fmt.Fprintf(&b, "\\u{%x}", r)
			n += 5
		default:
			b.WriteRune(r)
		}
		space = false
		n++
	}
	return strings.TrimSpace(b.String())
}

// Finish computes the origin summary.
func (r *Report) Finish() {
	r.Origin = Origin{AI: "none"}
	seenT, seenE := map[string]bool{}, map[string]bool{}
	for _, f := range r.Findings {
		if f.Tool != "" && !seenT[f.Tool] {
			seenT[f.Tool] = true
			r.Origin.Tools = append(r.Origin.Tools, f.Tool)
		}
		level := Rules[f.Rule].AI
		if level == "" {
			continue
		}
		if !seenE[f.Rule] {
			seenE[f.Rule] = true
			r.Origin.Evidence = append(r.Origin.Evidence, f.Rule)
		}
		if level == "declared" || r.Origin.AI == "none" {
			r.Origin.AI = level
		}
	}
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
}

// Max returns the highest severity among findings that cleaning would change.
func (r *Report) Max(includeDetect bool) (Severity, bool) {
	best, any := Info, false
	for _, f := range r.Findings {
		if f.Action == Keep || (f.Action == Detect && !includeDetect) {
			continue
		}
		any = true
		best = max(best, f.Severity)
	}
	return best, any
}
