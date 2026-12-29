// Package cli implements the marklessx command.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/savagine/marklessx"
	"github.com/savagine/marklessx/internal/i18n"
	"github.com/savagine/marklessx/internal/mcp"
	"github.com/savagine/marklessx/internal/output"
	"github.com/savagine/marklessx/internal/server"
)

// Exit codes. They are part of the interface: scripts rely on them.
const (
	ExitOK    = 0
	ExitMarks = 1 // check or --fail-on found something; verify failed
	ExitError = 2 // bad usage or a file could not be processed
)

type app struct {
	in       io.Reader
	out, err io.Writer
}

type command struct {
	name, args string
	en, es     string
	run        func(*app, []string) int
}

func commands() []command {
	return []command{
		{"inspect", "[paths…]", "Show the marks in files, folders or standard input", "Muestra las marcas de archivos, carpetas o la entrada estándar", (*app).inspect},
		{"clean", "[paths…]", "Remove the marks and write clean copies", "Quita las marcas y escribe copias limpias", (*app).clean},
		{"check", "[paths…]", "Like inspect, but fail when marks are found (for CI)", "Como inspect, pero falla si hay marcas (para CI)", (*app).check},
		{"verify", "<file>", "Check C2PA signatures and hashes", "Comprueba firmas y hashes C2PA", (*app).verify},
		{"compare", "<a> <b>", "Prove that two images have identical pixels", "Demuestra que dos imágenes tienen píxeles idénticos", (*app).compare},
		{"watch", "<folder>", "Clean files as they appear in a folder", "Limpia archivos según aparecen en una carpeta", (*app).watch},
		{"serve", "", "Start the web interface and HTTP API", "Inicia la interfaz web y la API HTTP", (*app).serve},
		{"mcp", "", "Run as an MCP server for AI assistants", "Funciona como servidor MCP para asistentes de IA", (*app).mcp},
		{"hook", "install|uninstall|run", "Manage the Git pre-commit hook", "Gestiona el hook pre-commit de Git", (*app).hook},
		{"formats", "", "List supported formats", "Lista los formatos compatibles", (*app).formats},
		{"rules", "", "List every kind of finding", "Lista todos los tipos de hallazgo", (*app).rules},
		{"completion", "bash|zsh|fish|powershell", "Print a shell completion script", "Imprime el autocompletado de la shell", (*app).completion},
		{"version", "", "Print the version", "Muestra la versión", (*app).version},
	}
}

// Main runs the command line and returns the exit code.
func Main(args []string, in io.Reader, out, errw io.Writer) int {
	a := &app{in, out, errw}
	for i, s := range args { // --lang works in any position
		if v, ok := strings.CutPrefix(s, "--lang="); ok {
			i18n.Lang = i18n.Detect()
			if v == "es" || v == "en" {
				i18n.Lang = v
			}
			args = append(args[:i:i], args[i+1:]...)
			break
		}
	}
	if len(args) == 0 {
		a.usage(a.out)
		return ExitOK
	}
	switch args[0] {
	case "help", "-h", "--help":
		if len(args) > 1 {
			return Main([]string{args[1], "--help"}, in, out, errw)
		}
		a.usage(a.out)
		return ExitOK
	case "--version", "-v":
		return a.version(nil)
	}
	for _, c := range commands() {
		if c.name == args[0] {
			return c.run(a, args[1:])
		}
	}
	if _, err := os.Stat(args[0]); err == nil { // marklessx photo.jpg
		return a.inspect(args)
	}
	fmt.Fprintf(a.err, i18n.T("unknown command %q; run marklessx help\n", "comando desconocido %q; ejecuta marklessx help\n"), args[0])
	return ExitError
}

func (a *app) usage(w io.Writer) {
	fmt.Fprintln(w, i18n.T("MarklessX: see and remove the hidden data in your files.", "MarklessX: descubre y elimina los datos ocultos de tus archivos."))
	fmt.Fprintln(w)
	fmt.Fprintln(w, i18n.T("Usage: marklessx <command> [options]", "Uso: marklessx <comando> [opciones]"))
	fmt.Fprintln(w)
	for _, c := range commands() {
		fmt.Fprintf(w, "  %-11s %s\n", c.name, i18n.T(c.en, c.es))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, i18n.T("Run marklessx <command> --help for its options.", "Ejecuta marklessx <comando> --help para ver sus opciones."))
}

// flags builds a flag set with a consistent help text.
func (a *app) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(a.err)
	fs.Usage = func() {
		for _, c := range commands() {
			if c.name == name {
				fmt.Fprintf(a.err, "marklessx %s %s\n%s\n", c.name, c.args, i18n.T(c.en, c.es))
			}
		}
		n := 0
		fs.VisitAll(func(*flag.Flag) { n++ })
		if n == 0 {
			return
		}
		fmt.Fprintln(a.err)
		fs.VisitAll(func(f *flag.Flag) {
			arg, usage := flag.UnquoteUsage(f)
			dash := "--"
			if len(f.Name) == 1 {
				dash = "-"
			}
			fmt.Fprintf(a.err, "  %-24s %s\n", strings.TrimSpace(dash+f.Name+" "+arg), usage)
		})
	}
	return fs
}

// parse accepts options before, between and after the arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var rest []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		left := fs.Args()
		if len(left) == 0 {
			return rest, nil
		}
		if n := len(args) - len(left); n > 0 && args[n-1] == "--" {
			return append(rest, left...), nil
		}
		rest, args = append(rest, left[0]), left[1:]
	}
}

func parseCode(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return ExitOK
	}
	return ExitError
}

func (a *app) fail(err error) int {
	fmt.Fprintln(a.err, "marklessx:", err)
	return ExitError
}

func (a *app) version([]string) int {
	fmt.Fprintf(a.out, "marklessx %s (%s, %s/%s)\n", marklessx.Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	return ExitOK
}

func (a *app) formats(args []string) int {
	kind := ""
	for _, f := range marklessx.Formats() {
		if f.Kind != kind {
			kind = f.Kind
			fmt.Fprintf(a.out, "\n%s\n", kind)
		}
		fmt.Fprintf(a.out, "  %-9s %s\n            %s\n", f.Name, strings.Join(f.Exts, " "), f.Notes)
	}
	return ExitOK
}

func (a *app) rules([]string) int {
	for _, r := range marklessx.Rules() {
		fmt.Fprintf(a.out, "%-22s %-7s %-8s %s\n", r.ID, r.Severity, r.Action, output.Title(r.ID))
	}
	return ExitOK
}

func (a *app) serve(args []string) int {
	fs := a.flags("serve")
	cfg := server.Config{Token: os.Getenv("MARKLESSX_TOKEN")}
	fs.StringVar(&cfg.Addr, "addr", "127.0.0.1:8017", i18n.T("listen `address`", "`dirección` de escucha"))
	fs.StringVar(&cfg.Token, "token", cfg.Token, i18n.T("require this bearer `token` (or set MARKLESSX_TOKEN)", "exige este `token` (o define MARKLESSX_TOKEN)"))
	fs.Int64Var(&cfg.MaxBytes, "max-bytes", 256<<20, i18n.T("largest accepted upload, in `bytes`", "tamaño máximo de subida, en `bytes`"))
	fs.BoolVar(&cfg.TLS, "tls", false, i18n.T("serve HTTPS with a temporary certificate; browsers show a warning once", "usa HTTPS con un certificado temporal; el navegador avisa una vez"))
	fs.StringVar(&cfg.Cert, "tls-cert", "", i18n.T("HTTPS certificate `file` (PEM)", "`archivo` del certificado HTTPS (PEM)"))
	fs.StringVar(&cfg.Key, "tls-key", "", i18n.T("private key `file` (PEM)", "`archivo` de la clave privada (PEM)"))
	fs.BoolVar(&cfg.Public, "public", false, i18n.T("allow other machines without a token", "permite otras máquinas sin token"))
	if _, err := parse(fs, args); err != nil {
		return parseCode(err)
	}
	if err := server.Run(cfg, func(url, fingerprint string) {
		fmt.Fprintf(a.err, i18n.T("MarklessX is running at %s (Ctrl+C to stop)\n", "MarklessX funciona en %s (Ctrl+C para detener)\n"), url)
		if fingerprint != "" {
			fmt.Fprintf(a.err, i18n.T("Certificate SHA-256: %s\n", "SHA-256 del certificado: %s\n"), fingerprint)
		}
	}); err != nil {
		return a.fail(err)
	}
	return ExitOK
}

func (a *app) mcp(args []string) int {
	fs := a.flags("mcp")
	root := fs.String("root", "", i18n.T("only allow files below this `folder`", "solo permite archivos dentro de esta `carpeta`"))
	if _, err := parse(fs, args); err != nil {
		return parseCode(err)
	}
	if err := mcp.Serve(a.in, a.out, *root); err != nil {
		return a.fail(err)
	}
	return ExitOK
}
