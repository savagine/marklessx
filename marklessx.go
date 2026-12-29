// Package marklessx finds and removes what files say behind your back: C2PA
// manifests, AI generator tags and prompts, EXIF, XMP, IPTC, document
// properties and characters hidden in text.
//
// Media is never re-encoded. Every format handler produces a plan made of
// ranges copied from the original plus the few bytes that change, so pixels and
// audio samples come out bit for bit identical.
//
//	rep, err := marklessx.Inspect(data, "photo.jpg", marklessx.Options{})
//	out, rep, err := marklessx.Clean(data, "photo.jpg", marklessx.Options{})
package marklessx

import (
	"io"
	"runtime/debug"
	"strings"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/formats"
)

// Version is set at build time with -ldflags.
var Version = "dev"

func init() {
	if Version != "dev" {
		return
	}
	// "go install …@v1.2.3" sets no flags but records the module version.
	if b, ok := debug.ReadBuildInfo(); ok && b.Main.Path == "github.com/savagine/marklessx" && strings.HasPrefix(b.Main.Version, "v") {
		Version = b.Main.Version
	}
}

// Re-exported types. See their fields for documentation.
type (
	Options     = core.Options
	Report      = core.Report
	CleanReport = core.CleanReport
	Finding     = core.Finding
	Severity    = core.Severity
	Action      = core.Action
	Origin      = core.Origin
	Rule        = core.Rule
	Format      = formats.Format
)

// Severities and actions.
const (
	Info   = core.Info
	Low    = core.Low
	Medium = core.Medium
	High   = core.High

	ActionRemove  = core.Remove
	ActionRewrite = core.Rewrite
	ActionKeep    = core.Keep
	ActionDetect  = core.Detect
)

// Errors that callers may want to tell apart with errors.Is.
var (
	ErrUnsupported = core.ErrUnsupported
	ErrMalformed   = core.ErrMalformed
	ErrTooLarge    = core.ErrTooLarge
)

// Formats lists what the package can handle.
func Formats() []*Format { return formats.All() }

// Rules lists every finding type.
func Rules() []Rule { return core.RuleList() }

// ParseSeverity reads a severity name.
func ParseSeverity(s string) (Severity, error) { return core.ParseSeverity(s) }

// Inspect reports the marks in data. The name is only used to tell text formats
// apart and may be empty.
func Inspect(data []byte, name string, opt Options) (*Report, error) {
	return inspect(core.FromBytes(data), name, opt)
}

// InspectReader is Inspect for files, without loading media into memory.
func InspectReader(r io.ReaderAt, size int64, name string, opt Options) (*Report, error) {
	return inspect(core.FromReaderAt(r, size), name, opt)
}

func inspect(src *core.Source, name string, opt Options) (*Report, error) {
	if err := opt.Validate(); err != nil {
		return nil, err
	}
	rep, _, err := formats.Process(src, name, opt)
	return rep, err
}

// Result is a cleaned file that has not been written yet.
type Result struct {
	Report CleanReport
	plan   *core.Plan
}

// WriteTo streams the cleaned file. The source must still be open.
func (r *Result) WriteTo(w io.Writer) (int64, error) { return r.plan.WriteTo(w) }

// Bytes returns the cleaned file in memory.
func (r *Result) Bytes() ([]byte, error) { return r.plan.Bytes() }

// Clean removes the marks in data and returns the new file. When there is
// nothing to remove the input slice itself is returned.
func Clean(data []byte, name string, opt Options) ([]byte, *CleanReport, error) {
	res, err := clean(core.FromBytes(data), name, opt)
	if err != nil {
		if res != nil {
			return nil, &res.Report, err
		}
		return nil, nil, err
	}
	out, err := res.Bytes()
	return out, &res.Report, err
}

// CleanReader is Clean for files of any size.
func CleanReader(r io.ReaderAt, size int64, name string, opt Options) (*Result, error) {
	return clean(core.FromReaderAt(r, size), name, opt)
}

func clean(src *core.Source, name string, opt Options) (*Result, error) {
	if err := opt.Validate(); err != nil {
		return nil, err
	}
	rep, plan, err := formats.Process(src, name, opt)
	res := &Result{Report: CleanReport{Report: *rep}, plan: plan}
	if err != nil {
		return res, err
	}
	res.Report.Changed, res.Report.OutSize = plan.Changed(), plan.Size()

	// Inspect the output before anyone relies on it.
	again := opt
	again.Deep = false
	check, plan2, err := formats.Process(plan.Output(), name, again)
	if err != nil {
		return res, err
	}
	for _, f := range check.Findings {
		if f.Action == core.Remove || f.Action == core.Rewrite {
			res.Report.Residual = append(res.Report.Residual, f)
		}
	}
	res.Report.Verified = len(res.Report.Residual) == 0 && !check.Incomplete && !plan2.Changed()
	return res, nil
}
