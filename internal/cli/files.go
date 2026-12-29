package cli

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/savagine/marklessx"
	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/fsop"
	"github.com/savagine/marklessx/internal/i18n"
	"github.com/savagine/marklessx/internal/output"
)

type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }

func (l *stringList) Set(v string) error {
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			*l = append(*l, s)
		}
	}
	return nil
}

// config is the content of .marklessx.json.
type config struct {
	Keep       []string `json:"keep"`
	Strict     bool     `json:"strict"`
	Deep       bool     `json:"deep"`
	Typography bool     `json:"typography"`
	Exclude    []string `json:"exclude"`
	Ignore     []string `json:"ignore"`
	FailOn     string   `json:"fail_on"`
}

const configName = ".marklessx.json"

func loadConfig(explicit string) (config, error) {
	var c config
	p := explicit
	if p == "" {
		dir, err := os.Getwd()
		for err == nil {
			if _, e := os.Stat(filepath.Join(dir, configName)); e == nil {
				p = filepath.Join(dir, configName)
				break
			}
			up := filepath.Dir(dir)
			if up == dir {
				break
			}
			dir = up
		}
		if p == "" {
			return c, nil
		}
	}
	f, err := os.Open(p)
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", p, err)
	}
	for _, r := range c.Ignore {
		if _, ok := core.Rules[r]; !ok {
			return c, fmt.Errorf("%s: unknown rule %q in ignore", p, r)
		}
	}
	return c, nil
}

// common holds the options shared by the file commands.
type common struct {
	opt     marklessx.Options
	keep    stringList
	exclude stringList
	ignore  stringList
	format  string
	asJSON  bool
	quiet   bool
	noColor bool
	jobs    int
	config  string
	failOn  string
	name    string
	mu      sync.Mutex
}

func (c *common) register(f *flag.FlagSet) {
	t := i18n.T
	f.BoolVar(&c.opt.Deep, "deep", false, t("also look for known watermarks in the pixels", "busca también marcas de agua conocidas en los píxeles"))
	f.BoolVar(&c.opt.Strict, "strict", false, t("also remove colour profiles, reviewer names and private-use characters", "quita también perfiles de color, nombres de revisores y caracteres de uso privado"))
	f.BoolVar(&c.opt.Typography, "typography", false, t("turn smart quotes, dashes and ellipses into plain ASCII", "convierte comillas, rayas y puntos suspensivos en ASCII"))
	f.Var(&c.keep, "keep", t("`list` of data to leave alone: c2pa, icc, orientation, tags", "`lista` de datos que se conservan: c2pa, icc, orientation, tags"))
	f.Var(&c.exclude, "exclude", t("skip paths matching this `glob` (repeatable)", "omite rutas que coincidan con este `patrón` (repetible)"))
	f.Var(&c.ignore, "ignore", t("ignore these `rules` (repeatable)", "ignora estas `reglas` (repetible)"))
	f.StringVar(&c.format, "format", "human", t("output `format`: ", "`formato` de salida: ")+strings.Join(output.Formats, ", "))
	f.BoolVar(&c.asJSON, "json", false, t("same as --format json", "igual que --format json"))
	f.BoolVar(&c.quiet, "q", false, t("print only errors and the summary", "muestra solo errores y el resumen"))
	f.BoolVar(&c.noColor, "no-color", false, t("disable colours", "desactiva los colores"))
	f.IntVar(&c.jobs, "jobs", runtime.NumCPU(), t("`number` of files processed at once", "`número` de archivos en paralelo"))
	f.StringVar(&c.config, "config", "", t("configuration `file` (default: nearest .marklessx.json)", "`archivo` de configuración (por defecto, el .marklessx.json más cercano)"))
	f.StringVar(&c.name, "stdin-name", "stdin.txt", t("file `name` to assume for standard input", "`nombre` de archivo para la entrada estándar"))
}

func (c *common) finish() error {
	cfg, err := loadConfig(c.config)
	if err != nil {
		return err
	}
	c.opt.Keep = append(cfg.Keep, c.keep...)
	c.opt.Strict = c.opt.Strict || cfg.Strict
	c.opt.Deep = c.opt.Deep || cfg.Deep
	c.opt.Typography = c.opt.Typography || cfg.Typography
	c.exclude = append(c.exclude, cfg.Exclude...)
	c.ignore = append(c.ignore, cfg.Ignore...)
	if c.failOn == "" {
		c.failOn = cfg.FailOn
	}
	if c.asJSON {
		c.format = "json"
	}
	c.jobs = max(1, c.jobs)
	for _, p := range c.exclude {
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("bad pattern %q", p)
		}
	}
	return c.opt.Validate()
}

func (c *common) printer(w io.Writer) (output.Printer, error) {
	color := false
	if f, ok := w.(*os.File); ok && !c.noColor && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" {
		st, err := f.Stat()
		color = err == nil && st.Mode()&os.ModeCharDevice != 0
	}
	return output.New(c.format, w, color, c.quiet)
}

// drop removes ignored rules from a report.
func (c *common) drop(r *marklessx.Report) {
	if len(c.ignore) == 0 || r == nil {
		return
	}
	r.Findings = slices.DeleteFunc(r.Findings, func(f marklessx.Finding) bool { return slices.Contains(c.ignore, f.Rule) })
}

var skipDirs = map[string]bool{".git": true, ".hg": true, ".svn": true, "node_modules": true, "__pycache__": true, ".venv": true, ".tox": true}

func (c *common) excluded(p string) bool {
	p = strings.TrimPrefix(filepath.ToSlash(p), "./")
	for _, g := range c.exclude {
		g = strings.TrimPrefix(filepath.ToSlash(g), "./")
		dir := strings.TrimSuffix(strings.TrimSuffix(g, "**"), "/")
		if dir != "" && dir != g && (p == dir || strings.HasPrefix(p, dir+"/")) || strings.HasPrefix(p, g+"/") || p == g {
			return true
		}
		if ok, _ := path.Match(g, p); ok {
			return true
		}
		if ok, _ := path.Match(strings.TrimPrefix(g, "**/"), path.Base(p)); ok && (!strings.Contains(g, "/") || strings.HasPrefix(g, "**/")) {
			return true
		}
	}
	return false
}

type file struct {
	path     string
	base     string // the argument it came from
	explicit bool
}

// collect expands arguments into files. Folders are walked recursively and
// symbolic links inside them are not followed.
func (c *common) collect(args []string) ([]file, error) {
	var out []file
	skipped := false
	for _, a := range args {
		names := []string{a}
		if _, err := os.Stat(a); err != nil && strings.ContainsAny(a, "*?[") { // shells on Windows do not expand
			if m, _ := filepath.Glob(a); len(m) > 0 {
				names = m
			}
		}
		for _, n := range names {
			st, err := os.Stat(n)
			if err != nil {
				return nil, err
			}
			if !st.IsDir() {
				if c.excluded(n) {
					skipped = true
				} else {
					out = append(out, file{n, filepath.Dir(n), true})
				}
				continue
			}
			err = filepath.WalkDir(n, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if p != n && (d.IsDir() && skipDirs[d.Name()] || c.excluded(p)) {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if d.Type().IsRegular() && !strings.HasPrefix(d.Name(), ".marklessx-") {
					out = append(out, file{p, n, false})
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	if len(out) == 0 && skipped {
		return nil, errors.New(i18n.T("every file given is excluded by --exclude or "+configName, "todos los archivos indicados están excluidos por --exclude o "+configName))
	}
	return out, nil
}

// each runs fn over the files in parallel and hands results over in order.
func (c *common) each(files []file, fn func(file) *output.Item, sink func(output.Item)) {
	type slot chan *output.Item
	queue := make(chan slot, c.jobs*4)
	sem := make(chan struct{}, c.jobs)
	go func() {
		for _, f := range files {
			s := make(slot, 1)
			queue <- s
			sem <- struct{}{}
			go func() {
				defer func() { <-sem }()
				s <- fn(f)
			}()
		}
		close(queue)
	}()
	for s := range queue {
		if it := <-s; it != nil {
			sink(*it)
		}
	}
}

func (a *app) inspect(args []string) int { return a.scan("inspect", args, "") }
func (a *app) check(args []string) int   { return a.scan("check", args, "medium") }

func (a *app) scan(name string, args []string, failOn string) int {
	fl := a.flags(name)
	c := &common{}
	c.register(fl)
	fl.StringVar(&c.failOn, "fail-on", "", i18n.T("exit with 1 from this `severity` up: info, low, medium, high", "sale con 1 desde esta `gravedad`: info, low, medium, high"))
	paths, err := parse(fl, args)
	if err != nil {
		return parseCode(err)
	}
	if err := c.finish(); err != nil {
		return a.fail(err)
	}
	if name == "check" && c.failOn == "" {
		c.failOn = failOn
	}
	if name == "inspect" && !flagSet(fl, "fail-on") {
		c.failOn = ""
	}
	limit := marklessx.High + 1
	if c.failOn != "" {
		if limit, err = marklessx.ParseSeverity(c.failOn); err != nil {
			return a.fail(err)
		}
	}
	p, err := c.printer(a.out)
	if err != nil {
		return a.fail(err)
	}
	code := ExitOK
	sink := func(it output.Item) {
		c.drop(it.Report)
		if it.Err != nil {
			code = ExitError
		} else if s, any := it.Report.Max(false); any && s >= limit && code == ExitOK {
			code = ExitMarks
		}
		if name == "check" && c.format == "human" && it.Err == nil {
			if _, any := it.Report.Max(true); !any {
				return // check only prints problems
			}
		}
		p.Item(it)
	}
	if len(paths) == 0 || len(paths) == 1 && paths[0] == "-" {
		if len(paths) == 0 && terminal(a.in) {
			fl.Usage()
			return ExitError
		}
		b, err := io.ReadAll(a.in)
		if err != nil {
			return a.fail(err)
		}
		r, err := marklessx.Inspect(b, c.name, c.opt)
		if r != nil {
			r.Path = "-"
		}
		sink(output.Item{Report: r, Err: err})
	} else {
		files, err := c.collect(paths)
		if err != nil {
			return a.fail(err)
		}
		c.each(files, func(f file) *output.Item {
			r, err := fsop.Inspect(f.path, c.opt)
			if errors.Is(err, marklessx.ErrUnsupported) && !f.explicit {
				return nil
			}
			return &output.Item{Report: r, Err: err}
		}, sink)
	}
	if err := p.Close(); err != nil {
		return a.fail(err)
	}
	return code
}

func flagSet(fl *flag.FlagSet, name string) (set bool) {
	fl.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

func terminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func (a *app) clean(args []string) int {
	t := i18n.T
	fl := a.flags("clean")
	c := &common{}
	c.register(fl)
	var w fsop.Write
	var inPlace, inPlaceShort bool
	var out string
	fl.StringVar(&out, "o", "", t("output `path`: a file, or a folder for several inputs", "`ruta` de salida: un archivo, o una carpeta si hay varias entradas"))
	fl.BoolVar(&inPlace, "in-place", false, t("replace the originals", "sustituye los originales"))
	fl.BoolVar(&inPlaceShort, "i", false, t("same as --in-place", "igual que --in-place"))
	fl.StringVar(&w.Backup, "backup", "", t("with --in-place, keep the original with this `suffix`", "con --in-place, conserva el original con este `sufijo`"))
	fl.BoolVar(&w.KeepTimes, "keep-times", false, t("preserve modification times", "conserva las fechas de modificación"))
	fl.BoolVar(&w.DryRun, "dry-run", false, t("show what would change without writing", "muestra los cambios sin escribir nada"))
	rename := fl.Bool("rename", false, t("give the clean copies neutral random names", "da a las copias limpias nombres aleatorios neutros"))
	fl.StringVar(&c.opt.Disclose, "disclose", "", t("write a minimal AI disclosure into images: `kind` is ai or composite", "escribe en la imagen un aviso de IA mínimo: `tipo` ai o composite"))
	paths, err := parse(fl, args)
	if err != nil {
		return parseCode(err)
	}
	if err := c.finish(); err != nil {
		return a.fail(err)
	}
	inPlace = inPlace || inPlaceShort
	if inPlace && out != "" {
		return a.fail(errors.New(t("use either --in-place or -o, not both", "usa --in-place o -o, no los dos")))
	}
	if *rename && inPlace {
		return a.fail(errors.New(t("--rename writes copies and cannot be used with --in-place", "--rename crea copias y no se puede usar con --in-place")))
	}
	if w.Backup != "" && !inPlace {
		return a.fail(errors.New(t("--backup needs --in-place", "--backup necesita --in-place")))
	}

	if len(paths) == 0 || len(paths) == 1 && paths[0] == "-" {
		if len(paths) == 0 && terminal(a.in) {
			fl.Usage()
			return ExitError
		}
		return a.cleanStream(c, out)
	}
	if out != "" && out != "-" { // do not clean the copies of an earlier run again
		for _, p := range paths {
			if rel, err := filepath.Rel(p, out); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				c.exclude = append(c.exclude, filepath.ToSlash(filepath.Join(p, rel)))
			}
		}
	}
	files, err := c.collect(paths)
	if err != nil {
		return a.fail(err)
	}
	toDir := false
	if out != "" {
		st, err := os.Stat(out)
		toDir = err == nil && st.IsDir() || strings.HasSuffix(out, "/") || strings.HasSuffix(out, string(filepath.Separator)) || len(paths) > 1
		if ps, err := os.Stat(paths[0]); err == nil && ps.IsDir() {
			toDir = true
		}
	}
	// Reports go to standard error so that -o - keeps the data stream clean.
	report := a.out
	if out == "-" {
		if len(files) != 1 {
			return a.fail(errors.New(t("-o - needs exactly one input", "-o - necesita una sola entrada")))
		}
		b, err := os.ReadFile(files[0].path)
		if err != nil {
			return a.fail(err)
		}
		a.in, c.name = strings.NewReader(string(b)), files[0].path
		return a.cleanStream(c, "-")
	}
	p, err := c.printer(report)
	if err != nil {
		return a.fail(err)
	}
	code := ExitOK
	target := func(f file) string {
		p := fsop.DefaultOutput(f.path)
		if toDir {
			rel, err := filepath.Rel(f.base, f.path)
			if err != nil {
				rel = filepath.Base(f.path)
			}
			p = filepath.Join(out, rel)
		} else if out != "" {
			p = out
		}
		if *rename && (toDir || out == "") {
			p = filepath.Join(filepath.Dir(p), neutralName()+strings.ToLower(filepath.Ext(p)))
		}
		return p
	}
	targets := map[string]string{}
	if !inPlace && !*rename && len(files) > 1 {
		for _, f := range files {
			p := target(f)
			if prev, dup := targets[p]; dup {
				return a.fail(fmt.Errorf(t("%s and %s would both be written to %s", "%s y %s se escribirían en %s"), prev, f.path, p))
			}
			targets[p] = f.path
		}
	}
	c.each(files, func(f file) *output.Item {
		job := w
		if !inPlace {
			if ext := filepath.Ext(f.path); out == "" && !f.explicit && strings.HasSuffix(strings.TrimSuffix(f.path, ext), ".clean") {
				return nil // our own earlier output
			}
			job.Out, job.Always = target(f), out != "" || *rename
		}
		r, err := fsop.Clean(f.path, c.opt, job)
		if errors.Is(err, marklessx.ErrUnsupported) && !f.explicit {
			return nil
		}
		return &output.Item{Clean: r, Err: err, DryRun: job.DryRun}
	}, func(it output.Item) {
		c.drop(&it.Clean.Report)
		if it.Err != nil {
			code = ExitError
		} else if len(it.Clean.Residual) > 0 && code == ExitOK {
			code = ExitMarks
		}
		p.Item(it)
	})
	if err := p.Close(); err != nil {
		return a.fail(err)
	}
	return code
}

func neutralName() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "file-" + hex.EncodeToString(b)
}

func (a *app) cleanStream(c *common, out string) int {
	b, err := io.ReadAll(a.in)
	if err != nil {
		return a.fail(err)
	}
	d, rep, err := marklessx.Clean(b, c.name, c.opt)
	if err != nil {
		return a.fail(err)
	}
	if out != "" && out != "-" {
		if err := os.WriteFile(out, d, 0o644); err != nil {
			return a.fail(err)
		}
		rep.Output = out
	} else if _, err := a.out.Write(d); err != nil {
		return a.fail(err)
	}
	if !c.quiet && len(rep.Findings) > 0 {
		rep.Path = "-"
		if p, err := c.printer(a.err); err == nil {
			p.Item(output.Item{Clean: rep})
			_ = p.Close()
		}
	}
	return ExitOK
}
