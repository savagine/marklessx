// Package fsop cleans files on disk safely: output is written to a temporary
// file in the destination directory and moved into place only when complete.
package fsop

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/savagine/marklessx"
)

// Inspect inspects a file on disk.
func Inspect(path string, opt marklessx.Options) (*marklessx.Report, error) {
	f, n, err := open(path)
	if err != nil {
		return &marklessx.Report{Path: path, Format: "unknown", Error: err.Error(), Findings: []marklessx.Finding{}}, err
	}
	defer f.Close()
	return marklessx.InspectReader(f, n, path, opt)
}

func open(path string) (*os.File, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

// Write says where and how to store a cleaned file.
type Write struct {
	Out       string // destination; empty means in place
	Backup    string // suffix for a copy of the original, in place only
	KeepTimes bool
	Always    bool // write even when nothing changed
	NoClobber bool // fail when the destination exists
	DryRun    bool
}

// ErrResidual is returned when a second inspection still finds marks and the
// original was therefore left untouched.
var ErrResidual = errors.New("marks remain after cleaning; the original was left untouched")

// DefaultOutput is the sibling name used when no destination is given.
func DefaultOutput(path string) string {
	ext := filepath.Ext(path)
	return strings.TrimSuffix(path, ext) + ".clean" + ext
}

// Clean cleans one file.
func Clean(path string, opt marklessx.Options, w Write) (*marklessx.CleanReport, error) {
	fail := func(err error) (*marklessx.CleanReport, error) {
		return &marklessx.CleanReport{Report: marklessx.Report{Path: path, Format: "unknown", Error: err.Error(), Findings: []marklessx.Finding{}}}, err
	}
	in := path
	if w.Out == "" { // follow links so that the link itself survives
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return fail(err)
		}
		in = real
	}
	f, n, err := open(in)
	if err != nil {
		return fail(err)
	}
	defer f.Close()
	res, err := marklessx.CleanReader(f, n, path, opt)
	if res == nil {
		return fail(err)
	}
	rep := &res.Report
	if err != nil {
		rep.Error = err.Error()
		return rep, err
	}
	dest := w.Out
	if dest == "" {
		dest = in
		if len(rep.Residual) > 0 {
			return rep, ErrResidual
		}
	}
	if w.DryRun || !rep.Changed && !w.Always {
		return rep, nil
	}
	if same(in, dest) && w.Out != "" {
		return rep, fmt.Errorf("%s: the output is the input itself; use --in-place", dest)
	}
	if w.NoClobber {
		if _, err := os.Lstat(dest); err == nil {
			return rep, fmt.Errorf("%s already exists", dest)
		}
	}
	st, err := f.Stat()
	if err != nil {
		return rep, err
	}
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return rep, err
	}
	tmp, err := os.CreateTemp(dir, ".marklessx-*")
	if err != nil {
		return rep, err
	}
	defer os.Remove(tmp.Name())
	buf := bufio.NewWriterSize(tmp, 1<<20)
	_, err = res.WriteTo(buf)
	if err == nil {
		err = buf.Flush()
	}
	if err == nil {
		err = tmp.Chmod(st.Mode().Perm())
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return rep, err
	}
	f.Close() // Windows cannot replace an open file
	if w.Out == "" && w.Backup != "" {
		b := in + w.Backup
		if _, err := os.Lstat(b); err == nil {
			return rep, fmt.Errorf("backup %s already exists", b)
		}
		if err := os.Link(in, b); err != nil {
			data, err := os.ReadFile(in)
			if err == nil {
				err = os.WriteFile(b, data, st.Mode().Perm())
			}
			if err != nil {
				return rep, fmt.Errorf("backup: %w", err)
			}
		}
	}
	if w.KeepTimes {
		_ = os.Chtimes(tmp.Name(), st.ModTime(), st.ModTime())
	}
	if err := os.Rename(tmp.Name(), dest); err != nil {
		return rep, err
	}
	rep.Output = dest
	return rep, nil
}

func same(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}
