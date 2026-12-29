// Package output renders reports for people, scripts and CI systems.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/savagine/marklessx"
	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/i18n"
)

// Item is one processed file. Clean is set by the clean command.
type Item struct {
	Report *marklessx.Report
	Clean  *marklessx.CleanReport
	DryRun bool
	Err    error
}

func (it Item) value() any {
	if it.Clean != nil {
		return it.Clean
	}
	return it.Report
}

// Formats are the accepted --format values.
var Formats = []string{"human", "json", "jsonl", "sarif", "markdown", "github"}

// Printer renders a stream of items.
type Printer interface {
	Item(Item)
	Close() error
}

// New returns the printer for a format.
func New(format string, w io.Writer, color, quiet bool) (Printer, error) {
	switch format {
	case "", "human":
		return &human{w: w, color: color, quiet: quiet}, nil
	case "json":
		return &list{w: w}, nil
	case "jsonl":
		return &lines{json.NewEncoder(w)}, nil
	case "sarif":
		return &sarif{w: w}, nil
	case "markdown":
		return &markdown{w: w}, nil
	case "github":
		return &github{w: w}, nil
	}
	return nil, fmt.Errorf("unknown format %q (use %s)", format, strings.Join(Formats, ", "))
}

// Title is the localised name of a rule.
func Title(rule string) string {
	r := core.Rules[rule]
	return i18n.T(r.EN, r.ES)
}

// Size formats a byte count.
func Size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

type human struct {
	w                                io.Writer
	color, quiet                     bool
	files, marked, changed, failures int
	cleaning                         bool
}

func (h *human) paint(code, s string) string {
	if !h.color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

var sevColor = [...]string{"2", "36", "33", "31"}

func (h *human) Item(it Item) {
	h.files++
	r := it.Report
	if it.Clean != nil {
		r = &it.Clean.Report
		h.cleaning = true
	}
	name := core.Printable(r.Path, 500)
	if it.Err != nil {
		h.failures++
		fmt.Fprintf(h.w, "%s  %s\n", h.paint("1", name), h.paint("31", it.Err.Error()))
		return
	}
	if len(r.Findings) > 0 {
		h.marked++
	}
	if it.Clean != nil && it.Clean.Changed {
		h.changed++
	}
	if h.quiet {
		return
	}
	fmt.Fprintf(h.w, "%s  %s\n", h.paint("1", name), h.paint("2", r.Format+" · "+Size(r.Size)))
	if len(r.Findings) == 0 {
		if r.Incomplete {
			fmt.Fprintf(h.w, "  %s\n", h.paint("33", i18n.T("No marks found in the part that could be read", "Sin marcas en la parte que se pudo leer")))
		} else {
			fmt.Fprintf(h.w, "  %s\n", h.paint("32", i18n.T("No marks found", "Sin marcas")))
		}
	}
	sorted := slices.Clone(r.Findings)
	slices.SortStableFunc(sorted, func(a, b marklessx.Finding) int { return int(b.Severity) - int(a.Severity) })
	for _, f := range sorted {
		action := ""
		switch f.Action {
		case core.Keep:
			action = i18n.T(" (kept)", " (se conserva)")
		case core.Detect:
			action = i18n.T(" (cannot be removed)", " (no se puede quitar)")
		}
		sev := map[string]string{"info": i18n.T("info", "info"), "low": i18n.T("low", "baja"), "medium": i18n.T("medium", "media"), "high": i18n.T("high", "alta")}[f.Severity.String()]
		fmt.Fprintf(h.w, "  %s %s%s\n", h.paint(sevColor[f.Severity], fmt.Sprintf("%-6s", sev)), Title(f.Rule), h.paint("2", action))
		var d []string
		if f.Line > 0 {
			d = append(d, fmt.Sprintf("%s %d:%d", i18n.T("line", "línea"), f.Line, f.Column))
		}
		if f.Where != "" {
			d = append(d, f.Where)
		}
		if f.Detail != "" {
			d = append(d, f.Detail)
		}
		if f.Count > 1 {
			d = append(d, fmt.Sprintf("×%d", f.Count))
		}
		if len(d) > 0 {
			fmt.Fprintf(h.w, "         %s\n", h.paint("2", strings.Join(d, " · ")))
		}
	}
	switch r.Origin.AI {
	case "declared":
		fmt.Fprintf(h.w, "  %s\n", i18n.T("Origin: the file declares AI content", "Origen: el archivo declara contenido de IA")+tools(r))
	case "indicated":
		fmt.Fprintf(h.w, "  %s\n", i18n.T("Origin: signs of an AI tool", "Origen: indicios de una herramienta de IA")+tools(r))
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(h.w, "  %s %s\n", h.paint("33", "!"), w)
	}
	if c := it.Clean; c != nil {
		switch {
		case !c.Changed:
			fmt.Fprintf(h.w, "  %s\n", i18n.T("Nothing to remove", "Nada que quitar"))
		case it.DryRun:
			fmt.Fprintf(h.w, "  %s\n", fmt.Sprintf(i18n.T("Would be cleaned: %s → %s", "Se limpiaría: %s → %s"), Size(c.Size), Size(c.OutSize)))
		default:
			state := h.paint("32", i18n.T("Cleaned and verified", "Limpio y verificado"))
			if len(c.Residual) > 0 {
				state = h.paint("33", i18n.T("Cleaned, but some marks remain", "Limpio, pero quedan marcas"))
			} else if !c.Verified {
				state = h.paint("33", i18n.T("Cleaned, but part of the file could not be checked", "Limpio, pero una parte del archivo no se pudo comprobar"))
			}
			fmt.Fprintf(h.w, "  %s: %s → %s  %s\n", state, Size(c.Size), Size(c.OutSize), c.Output)
		}
	}
	fmt.Fprintln(h.w)
}

func tools(r *marklessx.Report) string {
	if len(r.Origin.Tools) == 0 {
		return ""
	}
	return " (" + strings.Join(r.Origin.Tools, ", ") + ")"
}

func (h *human) Close() error {
	if h.files < 2 && !(h.quiet && h.files > 0) {
		return nil
	}
	s := fmt.Sprintf(i18n.T("%d files, %d with marks", "%d archivos, %d con marcas"), h.files, h.marked)
	if h.cleaning {
		s += fmt.Sprintf(i18n.T(", %d cleaned", ", %d limpiados"), h.changed)
	}
	if h.failures > 0 {
		s += fmt.Sprintf(i18n.T(", %d errors", ", %d errores"), h.failures)
	}
	_, err := fmt.Fprintln(h.w, h.paint("1", s))
	return err
}

type list struct {
	w     io.Writer
	items []any
}

func (l *list) Item(it Item) { l.items = append(l.items, it.value()) }

func (l *list) Close() error {
	e := json.NewEncoder(l.w)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	if l.items == nil {
		l.items = []any{}
	}
	return e.Encode(map[string]any{"version": marklessx.Version, "files": l.items})
}

type lines struct{ e *json.Encoder }

func (l *lines) Item(it Item) { _ = l.e.Encode(it.value()) }
func (l *lines) Close() error { return nil }

type github struct{ w io.Writer }

func (g *github) Item(it Item) {
	esc := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	prop := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
	r := report(it)
	if it.Err != nil {
		fmt.Fprintf(g.w, "::warning file=%s,title=MarklessX::%s\n", prop.Replace(slash(r.Path)), esc.Replace(it.Err.Error()))
		return
	}
	for _, f := range r.Findings {
		if f.Action == core.Keep {
			continue
		}
		pos := ""
		if f.Line > 0 {
			pos = fmt.Sprintf(",line=%d,col=%d", f.Line, max(1, f.Column))
		}
		fmt.Fprintf(g.w, "::%s file=%s%s,title=%s::%s\n", [...]string{"notice", "notice", "warning", "error"}[f.Severity],
			prop.Replace(slash(r.Path)), pos, prop.Replace("MarklessX "+f.Rule), esc.Replace(message(f)))
	}
}

func (g *github) Close() error { return nil }

func report(it Item) *marklessx.Report {
	if it.Clean != nil {
		return &it.Clean.Report
	}
	return it.Report
}

func slash(p string) string { return filepath.ToSlash(p) }

func message(f marklessx.Finding) string {
	m := Title(f.Rule)
	if f.Where != "" {
		m += " in " + f.Where
	}
	if f.Detail != "" {
		m += ": " + f.Detail
	}
	return m
}

type markdown struct {
	w             io.Writer
	rows          []string
	files, marked int
}

func (m *markdown) Item(it Item) {
	m.files++
	r := report(it)
	cell := strings.NewReplacer("|", "\\|", "\n", " ", "`", "'", "<", "&lt;", ">", "&gt;", "@", "&#64;")
	hit := false
	for _, f := range r.Findings {
		if f.Action == core.Keep {
			continue
		}
		hit = true
		if len(m.rows) < 500 {
			loc := cell.Replace(slash(r.Path))
			if f.Line > 0 {
				loc += fmt.Sprintf(":%d", f.Line)
			}
			m.rows = append(m.rows, fmt.Sprintf("| %s | %s | %s | %s |", f.Severity, loc, cell.Replace(Title(f.Rule)), cell.Replace(core.Printable(f.Detail, 120))))
		}
	}
	if hit {
		m.marked++
	}
}

func (m *markdown) Close() error {
	fmt.Fprintf(m.w, "### MarklessX\n\n%s\n", fmt.Sprintf(i18n.T("Files checked: %d. With marks: %d.", "Archivos revisados: %d. Con marcas: %d."), m.files, m.marked))
	if len(m.rows) > 0 {
		fmt.Fprintf(m.w, "\n| %s | %s | %s | %s |\n| --- | --- | --- | --- |\n%s\n", i18n.T("Severity", "Gravedad"), i18n.T("File", "Archivo"), i18n.T("Finding", "Hallazgo"), i18n.T("Detail", "Detalle"), strings.Join(m.rows, "\n"))
	}
	return nil
}

type sarif struct {
	w       io.Writer
	results []any
}

func (s *sarif) Item(it Item) {
	r := report(it)
	for _, f := range r.Findings {
		if f.Action == core.Keep {
			continue
		}
		loc := map[string]any{"artifactLocation": map[string]any{"uri": uri(r.Path)}}
		if f.Line > 0 {
			loc["region"] = map[string]any{"startLine": f.Line, "startColumn": max(1, f.Column)}
		}
		s.results = append(s.results, map[string]any{
			"ruleId": f.Rule, "level": level(f.Severity), "message": map[string]any{"text": message(f)},
			"locations": []any{map[string]any{"physicalLocation": loc}},
		})
	}
}

func uri(p string) string {
	var b strings.Builder
	for _, c := range []byte(slash(p)) {
		if c <= ' ' || c > '~' || strings.IndexByte(`%"<>\^{|}#?`, c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func level(s marklessx.Severity) string {
	return [...]string{"note", "note", "warning", "error"}[s]
}

func (s *sarif) Close() error {
	var rules []any
	for _, r := range marklessx.Rules() {
		rules = append(rules, map[string]any{
			"id": r.ID, "shortDescription": map[string]any{"text": r.EN},
			"defaultConfiguration": map[string]any{"level": level(r.Severity)},
			"helpUri":              "https://github.com/savagine/marklessx/blob/main/docs/rules.md",
			"properties":           map[string]any{"tags": []string{r.Category}},
		})
	}
	if s.results == nil {
		s.results = []any{}
	}
	e := json.NewEncoder(s.w)
	e.SetIndent("", " ")
	return e.Encode(map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json", "version": "2.1.0",
		"runs": []any{map[string]any{
			"tool":    map[string]any{"driver": map[string]any{"name": "MarklessX", "informationUri": "https://github.com/savagine/marklessx", "version": marklessx.Version, "rules": rules}},
			"results": s.results,
		}},
	})
}
