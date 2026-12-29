package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/savagine/marklessx"
	"github.com/savagine/marklessx/internal/c2pa"
	"github.com/savagine/marklessx/internal/fsop"
	"github.com/savagine/marklessx/internal/i18n"
	"github.com/savagine/marklessx/internal/output"
	"github.com/savagine/marklessx/internal/pixelmark"
)

func (a *app) verify(args []string) int {
	fl := a.flags("verify")
	asJSON := fl.Bool("json", false, i18n.T("print JSON", "imprime JSON"))
	paths, err := parse(fl, args)
	if err != nil {
		return parseCode(err)
	}
	if len(paths) != 1 {
		fl.Usage()
		return ExitError
	}
	r, err := fsop.Inspect(paths[0], marklessx.Options{})
	if err != nil {
		return a.fail(err)
	}
	bad := len(r.C2PA) == 0
	for _, s := range r.C2PA {
		for _, m := range s.([]*c2pa.Manifest) {
			v := m.Validation
			bad = bad || v.Signature != c2pa.Valid || v.Assertions == c2pa.Invalid || v.Content == c2pa.Invalid
		}
	}
	code := ExitOK
	if bad {
		code = ExitMarks
	}
	if *asJSON {
		e := json.NewEncoder(a.out)
		e.SetIndent("", "  ")
		_ = e.Encode(map[string]any{"path": r.Path, "valid": !bad, "trust": "not-evaluated", "stores": r.C2PA})
		return code
	}
	if len(r.C2PA) == 0 {
		fmt.Fprintln(a.out, i18n.T("No C2PA manifest found.", "No hay ningún manifiesto C2PA."))
		return code
	}
	t := i18n.T
	state := func(c c2pa.Check) string {
		switch c {
		case c2pa.Valid:
			return t("valid", "válido")
		case c2pa.Invalid:
			return t("INVALID", "NO VÁLIDO")
		}
		return t("not checked", "sin comprobar")
	}
	for _, s := range r.C2PA {
		ms := s.([]*c2pa.Manifest)
		for i := len(ms) - 1; i >= 0; i-- {
			m := ms[i]
			if m.Active {
				fmt.Fprintln(a.out, t("Active manifest", "Manifiesto activo"))
			} else {
				fmt.Fprintln(a.out, t("Earlier manifest", "Manifiesto anterior"))
			}
			row := func(k, v string) {
				if v != "" {
					fmt.Fprintf(a.out, "  %-13s %s\n", k, clean(v))
				}
			}
			v := m.Validation
			row(t("Generator", "Generador"), m.Generator)
			row(t("Signed by", "Firmado por"), v.Signer)
			row(t("Issued by", "Emitido por"), v.Issuer)
			row(t("Signature", "Firma"), state(v.Signature)+" "+v.Algorithm)
			row(t("Assertions", "Aserciones"), state(v.Assertions))
			if m.Active {
				row(t("Content", "Contenido"), state(v.Content))
			}
			for _, x := range m.Actions {
				st := x.SourceType[strings.LastIndexByte(x.SourceType, '/')+1:]
				row(t("Action", "Acción"), strings.Join(strings.Fields(x.Action+" "+x.When+" "+x.Agent+" "+x.Model+" "+st), " "))
			}
			for _, x := range m.Ingredients {
				row(t("Ingredient", "Ingrediente"), x)
			}
			for _, n := range v.Notes {
				row("!", n)
			}
		}
	}
	fmt.Fprintln(a.out, t("The signer's identity was not checked against a trust list.", "No se ha comprobado la identidad del firmante en ninguna lista de confianza."))
	return code
}

func (a *app) compare(args []string) int {
	fl := a.flags("compare")
	paths, err := parse(fl, args)
	if err != nil {
		return parseCode(err)
	}
	if len(paths) != 2 {
		fl.Usage()
		return ExitError
	}
	var pix [2][]byte
	var size [2]string
	for i, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return a.fail(err)
		}
		m, ok := pixelmark.Decode(b)
		if !ok {
			return a.fail(fmt.Errorf(i18n.T("%s: only PNG, JPEG and GIF can be compared", "%s: solo se pueden comparar PNG, JPEG y GIF"), p))
		}
		pix[i], size[i] = m.Pix, m.Rect.Size().String()
	}
	if size[0] == size[1] && bytes.Equal(pix[0], pix[1]) {
		fmt.Fprintln(a.out, i18n.T("Identical pixels", "Píxeles idénticos"), size[0])
		return ExitOK
	}
	n, worst := 0, 0
	if size[0] == size[1] {
		for i := 0; i < len(pix[0]); i += 4 {
			d := false
			for k := i; k < i+4; k++ {
				if e := int(pix[0][k]) - int(pix[1][k]); e != 0 {
					d = true
					worst = max(worst, e, -e)
				}
			}
			if d {
				n++
			}
		}
		fmt.Fprintf(a.out, i18n.T("Different: %d of %d pixels, largest difference %d\n", "Diferentes: %d de %d píxeles, diferencia máxima %d\n"), n, len(pix[0])/4, worst)
	} else {
		fmt.Fprintf(a.out, i18n.T("Different sizes: %s and %s\n", "Tamaños distintos: %s y %s\n"), size[0], size[1])
	}
	return ExitMarks
}

func (a *app) watch(args []string) int {
	t := i18n.T
	fl := a.flags("watch")
	c := &common{}
	c.register(fl)
	out := fl.String("o", "", t("`folder` for the clean copies (required unless --in-place)", "`carpeta` para las copias limpias (obligatoria salvo con --in-place)"))
	inPlace := fl.Bool("in-place", false, t("replace the originals", "sustituye los originales"))
	every := fl.Duration("interval", 2*time.Second, t("how often to look for changes, as a `duration`", "frecuencia de revisión, como `duración`"))
	once := fl.Bool("once", false, t("process what is there and exit", "procesa lo que haya y termina"))
	paths, err := parse(fl, args)
	if err != nil {
		return parseCode(err)
	}
	if err := c.finish(); err != nil {
		return a.fail(err)
	}
	if len(paths) != 1 || (*out == "") == !*inPlace {
		fl.Usage()
		return ExitError
	}
	root := paths[0]
	if *out != "" {
		ra, _ := filepath.Abs(root)
		oa, _ := filepath.Abs(*out)
		if rel, err := filepath.Rel(ra, oa); err == nil && !strings.HasPrefix(rel, "..") {
			if rel == "." {
				return a.fail(errors.New(t("the output folder must differ from the watched one", "la carpeta de salida debe ser distinta de la vigilada")))
			}
			c.exclude = append(c.exclude, filepath.ToSlash(filepath.Join(root, rel)))
		}
	}
	p, err := c.printer(a.out)
	if err != nil {
		return a.fail(err)
	}
	type stamp struct {
		size int64
		mod  time.Time
	}
	pending, done := map[string]stamp{}, map[string]stamp{}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	*every = max(*every, 100*time.Millisecond)
	for {
		files, err := c.collect([]string{root})
		if err != nil {
			return a.fail(err)
		}
		var ready []file
		for _, f := range files {
			st, err := os.Stat(f.path)
			if err != nil {
				continue
			}
			s := stamp{st.Size(), st.ModTime()}
			if done[f.path] == s {
				continue
			}
			// Wait until a file stops growing before touching it.
			if pending[f.path] != s && !*once {
				pending[f.path] = s
				continue
			}
			delete(pending, f.path)
			done[f.path] = s
			ready = append(ready, f)
		}
		c.each(ready, func(f file) *output.Item {
			var w fsop.Write
			if !*inPlace {
				rel, _ := filepath.Rel(root, f.path)
				w = fsop.Write{Out: filepath.Join(*out, rel), Always: true}
			}
			r, err := fsop.Clean(f.path, c.opt, w)
			if errors.Is(err, marklessx.ErrUnsupported) {
				return nil
			}
			return &output.Item{Clean: r, Err: err}
		}, p.Item)
		if *inPlace {
			for _, f := range ready {
				if st, err := os.Stat(f.path); err == nil {
					done[f.path] = stamp{st.Size(), st.ModTime()}
				}
			}
		}
		if *once {
			_ = p.Close()
			return ExitOK
		}
		select {
		case <-stop:
			return ExitOK
		case <-time.After(*every):
		}
	}
}

const hookMark = "# installed by marklessx"

func git(args ...string) ([]byte, error) {
	var errb bytes.Buffer
	c := exec.Command("git", args...)
	c.Stderr = &errb
	b, err := c.Output()
	if err != nil {
		if m := strings.TrimSpace(errb.String()); m != "" {
			err = errors.New(m)
		}
	}
	return b, err
}

func (a *app) hook(args []string) int {
	t := i18n.T
	fl := a.flags("hook")
	c := &common{}
	c.register(fl)
	fl.StringVar(&c.failOn, "fail-on", "", t("block the commit from this `severity` up (default medium)", "bloquea el commit desde esta `gravedad` (por defecto medium)"))
	force := fl.Bool("force", false, t("replace an existing hook", "sustituye un hook existente"))
	rest, err := parse(fl, args)
	if err != nil {
		return parseCode(err)
	}
	if len(rest) != 1 {
		fl.Usage()
		return ExitError
	}
	if rest[0] != "run" {
		dir, err := git("rev-parse", "--git-path", "hooks")
		if err != nil {
			return a.fail(err)
		}
		p := filepath.Join(strings.TrimSpace(string(dir)), "pre-commit")
		old, err := os.ReadFile(p)
		ours := bytes.Contains(old, []byte(hookMark))
		switch rest[0] {
		case "install":
			if err == nil && !ours && !*force {
				return a.fail(fmt.Errorf(t("%s already exists; add \"marklessx hook run\" to it or use --force", "%s ya existe; añádele \"marklessx hook run\" o usa --force"), p))
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return a.fail(err)
			}
			if err := os.WriteFile(p, []byte("#!/bin/sh\n"+hookMark+"\nexec marklessx hook run\n"), 0o755); err != nil {
				return a.fail(err)
			}
			fmt.Fprintln(a.out, t("Installed", "Instalado en"), p)
		case "uninstall":
			if !ours {
				return a.fail(fmt.Errorf(t("%s was not installed by marklessx", "%s no lo instaló marklessx"), p))
			}
			if err := os.Remove(p); err != nil {
				return a.fail(err)
			}
			fmt.Fprintln(a.out, t("Removed", "Eliminado"), p)
		default:
			fl.Usage()
			return ExitError
		}
		return ExitOK
	}
	if err := c.finish(); err != nil {
		return a.fail(err)
	}
	if c.failOn == "" {
		c.failOn = "medium"
	}
	limit, err := marklessx.ParseSeverity(c.failOn)
	if err != nil {
		return a.fail(err)
	}
	names, err := git("diff", "--cached", "--name-only", "-z", "--diff-filter=ACMR")
	if err != nil {
		return a.fail(err)
	}
	p, err := c.printer(a.err)
	if err != nil {
		return a.fail(err)
	}
	code := ExitOK
	var files []file
	for _, n := range strings.Split(strings.TrimRight(string(names), "\x00"), "\x00") {
		if n != "" && !c.excluded(n) {
			files = append(files, file{path: n})
		}
	}
	c.each(files, func(f file) *output.Item {
		b, err := git("cat-file", "blob", ":"+f.path) // what is staged, not what is on disk
		if err != nil {
			return nil
		}
		r, err := marklessx.Inspect(b, f.path, c.opt)
		if err != nil {
			return nil // an odd file is no reason to block a commit
		}
		return &output.Item{Report: r}
	}, func(it output.Item) {
		c.drop(it.Report)
		if s, any := it.Report.Max(false); any && s >= limit {
			code = ExitMarks
			p.Item(it)
		}
	})
	if code != ExitOK {
		fmt.Fprintln(a.err, t("Commit blocked. Run \"marklessx clean -i <file>\" and stage it again, or commit with --no-verify.", "Commit bloqueado. Ejecuta \"marklessx clean -i <archivo>\" y vuelve a añadirlo, o usa --no-verify."))
	}
	return code
}

func (a *app) completion(args []string) int {
	if len(args) != 1 {
		return a.fail(errors.New("completion bash|zsh|fish|powershell"))
	}
	var names []string
	for _, c := range commands() {
		names = append(names, c.name)
	}
	list := strings.Join(names, " ")
	flags := "--deep --strict --typography --keep --exclude --ignore --format --json --no-color --jobs --config --fail-on --in-place --backup --dry-run --disclose --keep-times --rename --tls --lang= -o -q -i"
	switch args[0] {
	case "bash":
		fmt.Fprintf(a.out, "_marklessx() {\n  local cur=${COMP_WORDS[COMP_CWORD]}\n  if [ \"$COMP_CWORD\" = 1 ]; then COMPREPLY=($(compgen -W \"%s\" -- \"$cur\"))\n  elif [[ $cur == -* ]]; then COMPREPLY=($(compgen -W \"%s\" -- \"$cur\"))\n  else COMPREPLY=($(compgen -f -- \"$cur\")); fi\n}\ncomplete -o filenames -F _marklessx marklessx\n", list, flags)
	case "zsh":
		fmt.Fprintf(a.out, "#compdef marklessx\n_marklessx() {\n  if (( CURRENT == 2 )); then compadd -- %s\n  elif [[ $PREFIX == -* ]]; then compadd -- %s\n  else _files; fi\n}\ncompdef _marklessx marklessx\n", list, flags)
	case "fish":
		for _, c := range commands() {
			fmt.Fprintf(a.out, "complete -c marklessx -n __fish_use_subcommand -a %s -d '%s'\n", c.name, i18n.T(c.en, c.es))
		}
		for _, f := range strings.Fields(flags) {
			if n, ok := strings.CutPrefix(f, "--"); ok {
				fmt.Fprintf(a.out, "complete -c marklessx -l %s\n", strings.TrimSuffix(n, "="))
			}
		}
	case "powershell":
		fmt.Fprintf(a.out, "Register-ArgumentCompleter -Native -CommandName marklessx -ScriptBlock {\n  param($word, $ast, $pos)\n  $words = if ($word -like '-*') { '%s' } else { '%s' }\n  $words -split ' ' | Where-Object { $_ -like \"$word*\" } | ForEach-Object { [System.Management.Automation.CompletionResult]::new($_) }\n}\n", flags, list)
	default:
		return a.fail(fmt.Errorf("unknown shell %q", args[0]))
	}
	return ExitOK
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}
