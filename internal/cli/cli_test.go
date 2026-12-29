package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/savagine/marklessx/internal/i18n"
)

const dirty = "He\u200bllo\u202e\n"

func run(stdin string, args ...string) (code int, out, errs string) {
	i18n.Lang = "en"
	var o, e bytes.Buffer
	code = Main(args, strings.NewReader(stdin), &o, &e)
	return code, o.String(), e.String()
}

// workspace is a folder with marked and clean files, set as current directory.
func workspace(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	t.Chdir(d)
	photo, err := os.ReadFile(filepath.Join(filepath.Dir(source()), "../../testdata/camera.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	for n, b := range map[string]string{"a.txt": dirty, "sub/b.jpg": string(photo), "ok.txt": "fine\n", "node_modules/x.txt": dirty, "blob.bin": "\x00\x01\x02\x03"} {
		if err := os.MkdirAll(filepath.Dir(n), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(n, []byte(b), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func source() string { _, f, _, _ := runtime.Caller(0); return f }

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExitCodes(t *testing.T) {
	workspace(t)
	for _, c := range []struct {
		want int
		args []string
	}{
		{0, []string{"inspect", "."}},
		{1, []string{"inspect", "--fail-on", "high", "."}},
		{1, []string{"check", "."}},
		{0, []string{"check", "ok.txt"}},
		{0, []string{"check", ".", "--exclude", "a.txt", "--exclude", "sub/**"}},
		{2, []string{"check", "a.txt", "--exclude", "a.txt"}},
		{0, []string{"check", "a.txt", "--ignore", "text.bidi,text.zero-width"}},
		{2, []string{"check", "missing.txt"}},
		{2, []string{"check", "blob.bin"}},
		{2, []string{"check", "--fail-on", "nope", "."}},
		{2, []string{"clean", "a.txt", "--keep", "nope"}},
		{2, []string{"nope"}},
		{0, []string{"clean", "--help"}},
		{0, []string{"version"}},
		{0, []string{"formats"}},
		{0, []string{"rules"}},
		{1, []string{"verify", "sub/b.jpg"}},
	} {
		if got, out, errs := run("", c.args...); got != c.want {
			t.Errorf("%v: exit %d, want %d\n%s%s", c.args, got, c.want, out, errs)
		}
	}
}

func TestCleanModes(t *testing.T) {
	workspace(t)
	if code, _, e := run("", "clean", "a.txt"); code != 0 || read(t, "a.clean.txt") != "Hello\n" || read(t, "a.txt") != dirty {
		t.Errorf("default output: %d %s", code, e)
	}
	run("", "clean", "a.txt", "-o", "one.txt")
	if read(t, "one.txt") != "Hello\n" {
		t.Error("-o file")
	}
	run("", "clean", ".", "-o", "out/")
	if read(t, "out/a.txt") != "Hello\n" || strings.Contains(read(t, "out/sub/b.jpg"), "Alice") || read(t, "out/ok.txt") != "fine\n" {
		t.Error("-o folder should mirror the tree")
	}
	run("", "clean", "--dry-run", "-i", "a.txt")
	if read(t, "a.txt") != dirty {
		t.Error("--dry-run wrote a file")
	}
	run("", "clean", "-i", "--backup", ".bak", "a.txt")
	if read(t, "a.txt") != "Hello\n" || read(t, "a.txt.bak") != dirty {
		t.Error("in place with backup")
	}
	if st, _ := os.Stat("a.txt"); runtime.GOOS != "windows" && st.Mode().Perm() != 0o640 {
		t.Errorf("mode changed to %v", st.Mode())
	}
	if code, out, _ := run(dirty, "clean"); code != 0 || out != "Hello\n" {
		t.Errorf("stdin: %q", out)
	}
	if code, _, _ := run("", "clean", "ok.txt", "-o", "ok.txt"); code != 2 {
		t.Error("writing over the input with -o must be refused")
	}
	left, _ := filepath.Glob(".marklessx-*")
	if len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestOutputNames(t *testing.T) {
	workspace(t)
	for _, d := range []string{"x", "y"} {
		_ = os.MkdirAll(d, 0o755)
		_ = os.WriteFile(d+"/same.txt", []byte(dirty), 0o600)
	}
	if code, _, e := run("", "clean", "x/same.txt", "y/same.txt", "-o", "both/"); code != 2 || !strings.Contains(e, "would both be written") {
		t.Errorf("two inputs overwrote each other: %d %s", code, e)
	}
	run("", "clean", ".", "-o", "out/")
	run("", "clean", ".", "-o", "out/")
	if _, err := os.Stat("out/out"); err == nil {
		t.Error("a second run cleaned its own output")
	}
	run("", "clean", "x", "-o", "neutral/", "--rename")
	if got, _ := filepath.Glob("neutral/file-*.txt"); len(got) != 1 {
		t.Errorf("--rename: %v", got)
	}
}

func TestCleanThroughSymlink(t *testing.T) {
	workspace(t)
	if err := os.Symlink("a.txt", "link.txt"); err != nil {
		t.Skip(err)
	}
	run("", "clean", "-i", "link.txt")
	if st, _ := os.Lstat("link.txt"); st.Mode()&os.ModeSymlink == 0 || read(t, "a.txt") != "Hello\n" {
		t.Error("the link was replaced instead of its target")
	}
}

func TestOutputs(t *testing.T) {
	workspace(t)
	_, out, _ := run("", "inspect", ".", "--json")
	var j struct {
		Files []struct {
			Path     string
			Findings []struct{ Rule, Severity string }
		}
	}
	if err := json.Unmarshal([]byte(out), &j); err != nil || len(j.Files) != 3 {
		t.Fatalf("json: %v, %d files\n%s", err, len(j.Files), out)
	}
	_, out, _ = run("", "check", ".", "--format", "sarif")
	var s struct {
		Version string
		Runs    []struct {
			Tool struct {
				Driver struct{ Rules []struct{ ID string } }
			}
			Results []struct {
				RuleID    string
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct{ URI string }
						Region           struct{ StartLine int }
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &s); err != nil || s.Version != "2.1.0" || len(s.Runs[0].Results) == 0 {
		t.Fatalf("sarif: %v", err)
	}
	known := map[string]bool{}
	for _, r := range s.Runs[0].Tool.Driver.Rules {
		known[r.ID] = true
	}
	for _, r := range s.Runs[0].Results {
		if !known[r.RuleID] {
			t.Errorf("sarif result with undeclared rule %s", r.RuleID)
		}
	}
	if _, out, _ = run("", "check", "a.txt", "--format", "github"); !strings.HasPrefix(out, "::") || !strings.Contains(out, "file=a.txt,line=1") {
		t.Errorf("github: %s", out)
	}
	if _, out, _ = run("", "check", "a.txt", "--format", "markdown"); !strings.Contains(out, "| a.txt:1 |") {
		t.Errorf("markdown: %s", out)
	}
	if _, out, _ = run("", "inspect", ".", "--format", "jsonl"); strings.Count(out, "\n") != 3 {
		t.Errorf("jsonl: %s", out)
	}
	if _, out, _ = run("", "--lang=es", "inspect", "ok.txt"); !strings.Contains(out, "Sin marcas") {
		t.Errorf("spanish: %s", out)
	}
}

// Values read from files must not reach the terminal or a CI log as commands.
func TestOutputIsInert(t *testing.T) {
	workspace(t)
	evil := "<html><head><meta name=\"generator\" content=\"ChatGPT\x1b[2J&#10;::error::pwned\"></head></html>"
	if err := os.WriteFile("e.html", []byte(evil), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"human", "github", "markdown"} {
		_, out, _ := run("", "inspect", "e.html", "--format", f)
		if strings.Contains(out, "\x1b") || strings.Contains(out, "\n::error::pwned") {
			t.Errorf("%s: control characters got through: %q", f, out)
		}
	}
}

func TestConfig(t *testing.T) {
	workspace(t)
	if err := os.WriteFile(".marklessx.json", []byte(`{"exclude":["sub"],"ignore":["text.zero-width","text.bidi"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := run("", "check", "."); code != 0 {
		t.Errorf("config ignored: %s", out)
	}
	if err := os.WriteFile(".marklessx.json", []byte(`{"typo":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := run("", "check", "."); code != 2 {
		t.Error("an unknown setting must be an error")
	}
}

func TestWatchOnce(t *testing.T) {
	workspace(t)
	if code, _, e := run("", "watch", ".", "-o", "clean", "--once"); code != 0 || read(t, "clean/a.txt") != "Hello\n" {
		t.Errorf("watch: %d %s", code, e)
	}
	run("", "watch", ".", "-o", "clean", "--once")
	if _, err := os.Stat("clean/clean"); err == nil {
		t.Error("watch processed its own output")
	}
}

func TestCompare(t *testing.T) {
	workspace(t)
	run("", "clean", "sub/b.jpg", "-o", "c.jpg")
	if code, out, e := run("", "compare", "sub/b.jpg", "c.jpg"); code != 0 {
		t.Errorf("%s%s", out, e)
	}
}

func TestHook(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	workspace(t)
	for _, a := range [][]string{{"init", "-q"}, {"add", "a.txt"}} {
		if out, err := exec.Command("git", a...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if err := os.WriteFile("a.txt", []byte("clean on disk\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := run("", "hook", "run"); code != 1 {
		t.Error("the staged version has marks and must block the commit")
	}
	if out, err := exec.Command("git", "add", "a.txt").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if code, _, e := run("", "hook", "run"); code != 0 {
		t.Errorf("clean commit blocked: %s", e)
	}
	if code, _, e := run("", "hook", "install"); code != 0 || !strings.Contains(read(t, ".git/hooks/pre-commit"), "marklessx hook run") {
		t.Errorf("install: %s", e)
	}
	if code, _, _ := run("", "hook", "uninstall"); code != 0 {
		t.Error("uninstall")
	}
	if err := os.WriteFile(".git/hooks/pre-commit", []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := run("", "hook", "install"); code != 2 {
		t.Error("an existing hook must not be overwritten")
	}
}
