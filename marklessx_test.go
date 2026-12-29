package marklessx_test

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/savagine/marklessx"
	"github.com/savagine/marklessx/internal/pixelmark"
)

// expected lists, per fixture, the format and some rules that must be found.
var expected = map[string][]string{
	"anim.webp":     {"webp", "privacy.location", "privacy.serial", "privacy.author", "privacy.device"},
	"audio.flac":    {"flac", "privacy.author", "meta.software"},
	"audio.mp3":     {"mp3", "privacy.author", "meta.tags", "meta.comment"},
	"audio.ogg":     {"ogg", "privacy.author", "meta.software"},
	"audio.opus":    {"ogg", "privacy.author", "meta.software"},
	"audio.wav":     {"wav", "privacy.author", "privacy.date"},
	"book.epub":     {"epub", "meta.software", "ai.generator", "text.zero-width"},
	"camera.jpg":    {"jpeg", "privacy.location", "privacy.serial", "privacy.author", "privacy.device", "privacy.date"},
	"camera.png":    {"png", "privacy.location", "ai.prompt"},
	"camera.tif":    {"tiff", "privacy.location", "privacy.serial"},
	"camera.webp":   {"webp", "privacy.location"},
	"classic.pdf":   {"pdf", "privacy.author", "ai.generator", "privacy.location", "privacy.serial"},
	"comment.gif":   {"gif", "meta.comment"},
	"drawing.svg":   {"svg", "privacy.id"},
	"fragment.mp4":  {"mp4", "privacy.author", "meta.encoder"},
	"front.mp4":     {"mp4", "privacy.author", "meta.encoder"},
	"hevc.mp4":      {"mp4", "privacy.author", "meta.encoder"},
	"letter.docx":   {"ooxml", "privacy.author", "ai.generator", "text.zero-width", "privacy.location"},
	"objstm.pdf":    {"pdf", "privacy.author", "ai.generator"},
	"page.html":     {"html", "ai.generator", "text.zero-width"},
	"plain.bmp":     {"bmp"},
	"quicktime.mov": {"mp4", "privacy.author", "meta.encoder"},
	"revised.pdf":   {"pdf", "privacy.revision", "privacy.author"},
	"sheet.xlsx":    {"ooxml", "privacy.author"},
	"slides.pptx":   {"ooxml", "privacy.author"},
	"still.avif":    {"heif"},
	"still.jxl":     {"jxl"},
	"tail.mp4":      {"mp4", "privacy.author", "meta.encoder"},
	"text.odt":      {"odf", "privacy.author", "meta.software", "text.zero-width"},
	"video.avi":     {"avi", "privacy.author"},
	"video.mkv":     {"matroska", "privacy.author", "meta.encoder"},
	"video.webm":    {"matroska", "privacy.author"},
}

// secrets are strings planted in the fixtures. None may survive cleaning.
var secrets = []string{"Alice", "alice", "SN123456", "EOS R5", "Secret", "made_with", "castle", "ChatGPT", "x264", "x265", "Lavf"}

func fixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func rules(fs []marklessx.Finding) (out []string) {
	for _, f := range fs {
		out = append(out, f.Rule)
	}
	return out
}

// unpacked returns the bytes to search for secrets, with ZIP members inflated.
func unpacked(t *testing.T, b []byte) []byte {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return b
	}
	var out []byte
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		d, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		out = append(append(out, f.Name...), d...)
	}
	return out
}

func TestFixtures(t *testing.T) {
	for name, want := range expected {
		t.Run(name, func(t *testing.T) {
			in := fixture(t, name)
			orig := bytes.Clone(in)
			out, rep, err := marklessx.Clean(in, name, marklessx.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(in, orig) {
				t.Error("the input was modified")
			}
			if rep.Format != want[0] {
				t.Errorf("format %s, want %s", rep.Format, want[0])
			}
			got := rules(rep.Findings)
			for _, r := range want[1:] {
				if !slices.Contains(got, r) {
					t.Errorf("missing %s in %v", r, got)
				}
			}
			if !rep.Verified || len(rep.Residual) > 0 {
				t.Errorf("not verified: %+v", rep.Residual)
			}
			if rep.OutSize != int64(len(out)) {
				t.Errorf("OutSize %d, real size %d", rep.OutSize, len(out))
			}
			data := unpacked(t, out)
			for _, s := range secrets {
				if bytes.Contains(data, []byte(s)) {
					t.Errorf("%q survived", s)
				}
			}
			again, rep2, err := marklessx.Clean(out, name, marklessx.Options{})
			if err != nil || rep2.Changed || !bytes.Equal(again, out) {
				t.Errorf("cleaning twice changes the file again: %v %v", err, rules(rep2.Findings))
			}
			if a, ok := pixelmark.Decode(in); ok {
				b, ok := pixelmark.Decode(out)
				if !ok || !bytes.Equal(a.Pix, b.Pix) {
					t.Error("pixels changed")
				}
			}
		})
	}
	files, _ := filepath.Glob("testdata/*.*")
	if len(files) != len(expected)+1 { // locked.pdf is the exception
		t.Errorf("%d fixtures, %d covered", len(files), len(expected))
	}
}

func TestReaderMatchesBytes(t *testing.T) {
	for name := range expected {
		in := fixture(t, name)
		want, _, err := marklessx.Clean(in, name, marklessx.Options{})
		if err != nil {
			t.Fatal(name, err)
		}
		res, err := marklessx.CleanReader(bytes.NewReader(in), int64(len(in)), name, marklessx.Options{})
		if err != nil {
			t.Fatal(name, err)
		}
		var got bytes.Buffer
		if _, err := res.WriteTo(&got); err != nil {
			t.Fatal(name, err)
		}
		if !bytes.Equal(got.Bytes(), want) {
			t.Errorf("%s: streaming output differs", name)
		}
	}
}

// TestIncomplete checks that a file which could only be read in part is never
// called verified, whatever its remainder hides.
func TestIncomplete(t *testing.T) {
	photo := fixture(t, "camera.jpg")
	hidden := append(append([]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"), "??"...), photo[2:]...)
	_, rep, err := marklessx.Clean(hidden, "a.jpg", marklessx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verified || !rep.Incomplete {
		t.Errorf("verified %v, incomplete %v", rep.Verified, rep.Incomplete)
	}
	video := append(fixture(t, "tail.mp4"), "\x00\x00\x00\x01junk"...)
	if _, rep, err = marklessx.Clean(video, "a.mp4", marklessx.Options{}); err != nil || rep.Verified {
		t.Errorf("trailing bytes in a video: %v, verified %v", err, rep.Verified)
	}
	video = append(fixture(t, "tail.mp4"), "\x00\x00\x00\x00priv leftover: Alice"...)
	out, rep, err := marklessx.Clean(video, "a.mp4", marklessx.Options{})
	if err != nil || !rep.Verified || bytes.Contains(out, []byte("leftover")) {
		t.Errorf("unknown box: %v, verified %v", err, rep.Verified)
	}
}

// TestFlood checks that harmless findings cannot push a serious one out.
func TestFlood(t *testing.T) {
	b := bytes.Repeat([]byte("word\u00a0word\n"), 30000)
	b = append(b, "x \u202e y\n"...)
	rep, err := marklessx.Inspect(b, "a.txt", marklessx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := rep.Max(false); s != marklessx.High {
		t.Errorf("highest severity %v", s)
	}
}

func TestStrictOffice(t *testing.T) {
	const doc = `<w:document xmlns:w="x"><w:p w:rsidR="00AB12CD" w:rsidRDefault="00AB12CD"><w:ins w:author="Alice" w:initials="AL"/></w:p></w:document>`
	var in bytes.Buffer
	z := zip.NewWriter(&in)
	for _, f := range [][2]string{{"[Content_Types].xml", "<Types/>"}, {"_rels/.rels", `<Relationships><Relationship Id="1" Target="docProps/thumbnail.jpeg"/><Relationship Id="2" Target="word/document.xml"/><Relationship Id="3" TargetMode="External" Target="/"/></Relationships>`}, {"word/document.xml", doc}, {"docProps/thumbnail.jpeg", "x"}} {
		w, _ := z.Create(f[0])
		_, _ = w.Write([]byte(f[1]))
	}
	_ = z.Close()
	loose, _, err := marklessx.Clean(in.Bytes(), "a.docx", marklessx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	strict, rep, err := marklessx.Clean(in.Bytes(), "a.docx", marklessx.Options{Strict: true})
	if err != nil || !rep.Verified {
		t.Fatal(err, rep.Residual)
	}
	a, b := string(unpacked(t, loose)), string(unpacked(t, strict))
	if !strings.Contains(a, "Alice") || !strings.Contains(a, "rsidR=") {
		t.Error("reviewers and sessions should stay by default")
	}
	if strings.Contains(b, "Alice") || strings.Contains(b, "rsid") {
		t.Errorf("strict left identifiers: %s", b)
	}
	if strings.Contains(b, "thumbnail") || !strings.Contains(b, `Id="2"`) || !strings.Contains(b, `Id="3"`) {
		t.Errorf("wrong relationships removed: %s", b)
	}
}

func TestEncryptedPDF(t *testing.T) {
	if _, _, err := marklessx.Clean(fixture(t, "locked.pdf"), "locked.pdf", marklessx.Options{}); err == nil {
		t.Fatal("an encrypted PDF must be refused")
	}
}

func TestKeep(t *testing.T) {
	in := fixture(t, "audio.mp3")
	out, _, err := marklessx.Clean(in, "a.mp3", marklessx.Options{Keep: []string{"tags"}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("Secret")) || bytes.Contains(out, []byte("made_with")) {
		t.Error("keep=tags should preserve the title and drop the comment")
	}
	in = fixture(t, "camera.jpg")
	out, rep, _ := marklessx.Clean(in, "a.jpg", marklessx.Options{})
	if !bytes.Contains(out, []byte("Exif\x00\x00")) || !slices.Contains(rules(rep.Findings), "meta.orientation") {
		t.Error("orientation must be preserved by default")
	}
}

func TestDisclose(t *testing.T) {
	for _, n := range []string{"camera.jpg", "camera.png", "camera.webp"} {
		out, rep, err := marklessx.Clean(fixture(t, n), n, marklessx.Options{Disclose: "ai"})
		if err != nil {
			t.Fatal(n, err)
		}
		if !bytes.Contains(out, []byte("trainedAlgorithmicMedia")) || bytes.Contains(out, []byte("Alice")) {
			t.Errorf("%s: disclosure missing or private data left", n)
		}
		if !rep.Verified {
			t.Errorf("%s: %v", n, rep.Residual)
		}
		again, _ := marklessx.Inspect(out, n, marklessx.Options{})
		if again.Origin.AI != "declared" {
			t.Errorf("%s: origin %q", n, again.Origin.AI)
		}
	}
}

func TestOptionsAreValidated(t *testing.T) {
	for _, o := range []marklessx.Options{{Keep: []string{"nope"}}, {Disclose: "nope"}} {
		if _, err := marklessx.Inspect([]byte("x"), "a.txt", o); err == nil {
			t.Errorf("%+v accepted", o)
		}
	}
}

func TestUnsupported(t *testing.T) {
	if _, err := marklessx.Inspect([]byte("\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00"), "a.out", marklessx.Options{}); err == nil {
		t.Error("a program is not a supported format")
	}
}

// TestDamaged feeds cut and corrupted files. Errors are fine; crashes, hangs
// and outputs that fail their own check are not.
func TestDamaged(t *testing.T) {
	steps := 150
	if testing.Short() {
		steps = 25
	}
	for name := range expected {
		in := fixture(t, name)
		for cut := 1; cut < len(in); cut += 1 + len(in)/steps {
			_, _, _ = marklessx.Clean(in[:cut], name, marklessx.Options{})
			b := bytes.Clone(in)
			b[cut] ^= 0xFF
			if _, rep, err := marklessx.Clean(b, name, marklessx.Options{}); err != nil && strings.Contains(err.Error(), "internal") {
				t.Errorf("%s with byte %d flipped: %v", name, cut, err)
			} else if err == nil && !rep.Verified {
				t.Logf("%s with byte %d flipped: residual %v", name, cut, rules(rep.Residual))
			}
		}
	}
}

func FuzzClean(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.*")
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b, filepath.Base(p))
	}
	f.Fuzz(func(t *testing.T, b []byte, name string) {
		if _, _, err := marklessx.Clean(b, name, marklessx.Options{Strict: true, Deep: true}); err != nil && strings.Contains(err.Error(), "internal") {
			t.Fatal(err)
		}
	})
}

func BenchmarkClean(b *testing.B) {
	for _, n := range []string{"camera.jpg", "front.mp4", "classic.pdf", "letter.docx", "page.html"} {
		in := fixture(b, n)
		b.Run(n, func(b *testing.B) {
			b.SetBytes(int64(len(in)))
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := marklessx.Clean(in, n, marklessx.Options{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
