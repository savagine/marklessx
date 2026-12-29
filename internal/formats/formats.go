// Package formats knows the container formats: how to recognise them, where they
// hide metadata and how to rebuild them without touching the media itself.
package formats

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
	"github.com/savagine/marklessx/internal/textmark"
)

// Format is one supported container.
type Format struct {
	Name  string   `json:"name"`
	Kind  string   `json:"kind"`
	MIME  string   `json:"mime"`
	Exts  []string `json:"extensions"`
	Notes string   `json:"notes"`

	process func(*core.Ctx) (*core.Plan, error)
}

var all []*Format

func register(name, kind, mime, exts, notes string) *Format {
	f := &Format{Name: name, Kind: kind, MIME: mime, Exts: strings.Fields(exts), Notes: notes}
	all = append(all, f)
	return f
}

var (
	fJPEG = register("jpeg", "image", "image/jpeg", ".jpg .jpeg .jpe .jfif", "C2PA, EXIF, XMP, IPTC, comments, MPF, trailers")
	fPNG  = register("png", "image", "image/png", ".png .apng", "C2PA, prompts, text chunks, EXIF, XMP, trailers")
	fWebP = register("webp", "image", "image/webp", ".webp", "C2PA, EXIF, XMP, unknown chunks")
	fGIF  = register("gif", "image", "image/gif", ".gif", "C2PA, comments, XMP, unknown extensions, trailers")
	fTIFF = register("tiff", "image", "image/tiff", ".tif .tiff .dng .cr2 .nef .arw .orf .rw2 .pef .srw", "C2PA, EXIF, GPS, XMP, IPTC, Photoshop; raw files keep what decoders need")
	fHEIF = register("heif", "image", "image/heif", ".heic .heif .avif .hif", "C2PA, EXIF and XMP items")
	fJXL  = register("jxl", "image", "image/jxl", ".jxl", "C2PA, EXIF and XMP boxes")
	fBMP  = register("bmp", "image", "image/bmp", ".bmp .dib", "Trailing data")
	fSVG  = register("svg", "image", "image/svg+xml", ".svg", "C2PA, metadata, editor data, comments, embedded images, hidden text")

	fMP4  = register("mp4", "video", "video/mp4", ".mp4 .m4v .mov .qt .3gp .3g2 .m4a .m4b", "C2PA, tags, AIGC labels, XMP, dates, GPS tracks and dash camera routes, encoder data in H.264/H.265")
	fMKV  = register("matroska", "video", "video/x-matroska", ".mkv .webm .mka", "Tags, application names, dates, attachments, encoder data in H.264/H.265")
	fAVI  = register("avi", "video", "video/x-msvideo", ".avi", "C2PA, INFO lists, XMP")
	fWAV  = register("wav", "audio", "audio/wav", ".wav .wave .bwf", "C2PA, INFO, bext, iXML, ID3, XMP")
	fMP3  = register("mp3", "audio", "audio/mpeg", ".mp3 .mp2 .aac", "C2PA, ID3v1, ID3v2, APE and Lyrics3 tags")
	fFLAC = register("flac", "audio", "audio/flac", ".flac", "C2PA, Vorbis comments, pictures, application blocks")
	fOGG  = register("ogg", "audio", "audio/ogg", ".ogg .oga .opus .ogv .spx", "C2PA stream, comment headers")

	fPDF   = register("pdf", "document", "application/pdf", ".pdf", "C2PA, Info, XMP, editor data, earlier revisions, deleted objects, metadata in embedded JPEGs")
	fOOXML = register("ooxml", "document", "application/vnd.openxmlformats-officedocument", ".docx .xlsx .pptx .docm .xlsm .pptm .dotx .xltx .potx", "C2PA, properties, embedded media, hidden text; reviewer names and editing sessions (strict)")
	fODF   = register("odf", "document", "application/vnd.oasis.opendocument", ".odt .ods .odp .odg", "C2PA, meta.xml, thumbnails, embedded media, hidden text")
	fEPUB  = register("epub", "document", "application/epub+zip", ".epub", "C2PA, generator tags, embedded media, hidden text")
	fZIP   = register("zip", "archive", "application/zip", ".zip .cbz", "Every supported file inside, files left by macOS and Windows")

	fHTML = register("html", "text", "text/html", ".html .htm .xhtml", "C2PA, generator tags, provenance comments, embedded images, hidden text")
	fText = register("text", "text", "text/plain", ".txt .md .markdown .rst .csv .json .yaml .yml .toml .xml .tex .go .py .js .ts .java .c .cpp .rs .sh .sql .css …", "Hidden characters and payloads, bidi attacks, look-alikes, chatbot leftovers, C2PA text manifests")
)

// Handlers call Detect for embedded files, so they are attached at start-up to
// avoid an initialisation cycle.
func init() {
	fJPEG.process = processJPEG
	fPNG.process = processPNG
	fWebP.process = processRIFF
	fGIF.process = processGIF
	fTIFF.process = processTIFF
	fHEIF.process = processBMFF
	fJXL.process = processJXL
	fBMP.process = processBMP
	fSVG.process = processSVG
	fMP4.process = processBMFF
	fMKV.process = processMKV
	fAVI.process = processRIFF
	fWAV.process = processRIFF
	fMP3.process = processMP3
	fFLAC.process = processFLAC
	fOGG.process = processOGG
	fPDF.process = processPDF
	fOOXML.process = processZIP
	fODF.process = processZIP
	fEPUB.process = processZIP
	fZIP.process = processZIP
	fHTML.process = processHTML
	fText.process = processText
}

// All lists the supported formats.
func All() []*Format { return all }

// Detect identifies a file by content; the name only settles text subtypes.
func Detect(src *core.Source, name string) *Format {
	h := src.Upto(0, 4096)
	ext := strings.ToLower(filepath.Ext(name))
	has := func(off int, s string) bool { return len(h) >= off+len(s) && string(h[off:off+len(s)]) == s }
	switch {
	case has(0, "\xff\xd8\xff"):
		return fJPEG
	case has(0, "\x89PNG\r\n\x1a\n"):
		return fPNG
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return fGIF
	case has(0, "RIFF"), has(0, "RF64"), has(0, "BW64"):
		switch {
		case has(8, "WEBP"):
			return fWebP
		case has(8, "WAVE"):
			return fWAV
		case has(8, "AVI "):
			return fAVI
		}
		return nil
	case has(0, "II*\x00"), has(0, "MM\x00*"), has(0, "II+\x00"), has(0, "MM\x00+"), has(0, "IIRO"), has(0, "IIU\x00"):
		return fTIFF
	case has(0, "\x00\x00\x00\x0cJXL \r\n\x87\n"), has(0, "\xff\x0a") && ext == ".jxl":
		return fJXL
	case has(4, "ftyp"):
		return bmffKind(h)
	case has(4, "moov"), has(4, "mdat"), has(4, "wide"), has(4, "free") && ext == ".mov":
		return fMP4
	case has(0, "\x1a\x45\xdf\xa3"):
		return fMKV
	case has(0, "fLaC"):
		return fFLAC
	case has(0, "OggS"):
		return fOGG
	case has(0, "ID3"):
		if n := id3Len(h); n > 0 && string(src.Upto(n, 4)) == "fLaC" {
			return fFLAC
		}
		return fMP3
	case bytes.Contains(h[:min(len(h), 1024)], []byte("%PDF-")):
		return fPDF
	case has(0, "PK\x03\x04"), has(0, "PK\x05\x06"):
		return zipKind(src, ext)
	case has(0, "BM") && len(h) >= 26 && h[6] == 0 && h[7] == 0:
		return fBMP
	case len(h) >= 2 && h[0] == 0xFF && h[1]&0xE0 == 0xE0 && h[1]&0x06 != 0 || len(h) >= 2 && h[0] == 0xFF && h[1]&0xF6 == 0xF0:
		if ext == ".mp3" || ext == ".mp2" || ext == ".aac" || !(h[0] == 0xFF && h[1] == 0xFE) {
			return fMP3
		}
	}
	if !textual(h) {
		return nil
	}
	low := bytes.ToLower(bytes.TrimLeft(h, "\xef\xbb\xbf \t\r\n"))
	switch {
	case ext == ".svg", bytes.HasPrefix(low, []byte("<svg")), bytes.HasPrefix(low, []byte("<?xml")) && bytes.Contains(low, []byte("<svg")):
		return fSVG
	case ext == ".html", ext == ".htm", ext == ".xhtml", bytes.HasPrefix(low, []byte("<!doctype html")), bytes.HasPrefix(low, []byte("<html")):
		return fHTML
	}
	return fText
}

func textual(h []byte) bool {
	if bytes.HasPrefix(h, []byte{0xFF, 0xFE}) || bytes.HasPrefix(h, []byte{0xFE, 0xFF}) {
		return true
	}
	if bytes.IndexByte(h, 0) >= 0 {
		return false
	}
	bad := 0
	for b := h; len(b) > 0; {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 && len(b) >= utf8.UTFMax || (r < 0x20 && r != '\n' && r != '\r' && r != '\t' && r != '\f' && r != 0x1b) {
			bad++
		}
		b = b[n:]
	}
	return bad*10 <= len(h)
}

const maxNesting = 3

// Process inspects src and builds the plan for its cleaned version. The report
// is valid even when an error is returned.
func Process(src *core.Source, name string, opt core.Options) (rep *core.Report, plan *core.Plan, err error) {
	rep = core.NewReport(name, src.Size())
	c := &core.Ctx{Src: src, Name: name, Opt: opt, Rep: rep}
	plan, err = run(c)
	if kind, tool := meta.FileName(filepath.Base(strings.ReplaceAll(name, "\\", "/"))); kind != "" && err == nil {
		c.Add(core.Finding{Rule: "meta.filename", Where: "file name", Detail: kind, Tool: tool})
	}
	rep.Finish()
	if err != nil {
		rep.Error = err.Error()
	}
	return rep, plan, err
}

func run(c *core.Ctx) (plan *core.Plan, err error) {
	defer func() { // a parser bug on a hostile file must not take a server down
		if r := recover(); r == core.ErrTooComplex {
			if c.Depth > 0 {
				panic(r) // the allowance belongs to the whole file
			}
			plan, err = nil, core.ErrTooComplex
		} else if r != nil {
			plan, err = nil, core.Malformed("internal parser error: %v", r)
		}
	}()
	f := Detect(c.Src, c.Name)
	if f == nil {
		return nil, core.ErrUnsupported
	}
	if c.Depth == 0 {
		c.Rep.Format, c.Rep.MIME = f.Name, f.MIME
		if f == fMP4 && (strings.HasSuffix(strings.ToLower(c.Name), ".m4a") || strings.HasSuffix(strings.ToLower(c.Name), ".m4b")) {
			c.Rep.MIME = "audio/mp4"
		}
	}
	if c.Opt.Disclose != "" && c.Depth == 0 && f != fJPEG && f != fPNG && f != fWebP {
		c.Warn("the AI disclosure can only be written to JPEG, PNG and WebP images")
	}
	if c.Src.Size() == 0 {
		return core.Identity(c.Src), nil
	}
	return f.process(c)
}

// nested cleans a file embedded in another one. It returns data unchanged when
// the embedded file is clean, unsupported or damaged.
func nested(c *core.Ctx, where, name string, data []byte, kinds ...string) []byte {
	if c.Depth >= maxNesting || len(data) == 0 {
		return data
	}
	src := core.FromBytes(data)
	f := Detect(src, name)
	if f == nil {
		return data
	}
	if len(kinds) > 0 {
		ok := false
		for _, k := range kinds {
			ok = ok || k == f.Kind
		}
		if !ok {
			return data
		}
	}
	opt := c.Opt
	opt.Deep, opt.Disclose = false, ""
	sub := &core.Ctx{Src: src, Name: name, Opt: opt, Rep: c.Rep, Prefix: c.Prefix + where + " › ", Depth: c.Depth + 1, Action: c.Action}
	plan, err := run(sub)
	if err != nil {
		if !errors.Is(err, core.ErrUnsupported) {
			c.Partial("%s: %v", where, err)
		}
		return data
	}
	if !plan.Changed() {
		return data
	}
	out, err := plan.Bytes()
	if err != nil {
		return data
	}
	return out
}

// noKeep warns that this format cannot be cleaned around a manifest.
func noKeep(c *core.Ctx) core.Action {
	if c.Opt.Keeps("c2pa") {
		c.Warn("the C2PA manifest cannot be kept in this format and is removed")
	}
	return core.Remove
}

func c2paAction(c *core.Ctx) core.Action {
	if c.Opt.Keeps("c2pa") {
		c.Warn("the C2PA manifest is kept, but it will fail validation if anything else in the file changes")
		return core.Keep
	}
	return core.Remove
}

func processText(c *core.Ctx) (*core.Plan, error) {
	b, err := c.Src.All()
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(c.Name))
	out := textmark.Clean(c, b, textmark.Mode{Markup: ext == ".md" || ext == ".markdown" || ext == ".xml"}, textManifest(c))
	return replaced(c, b, out), nil
}

// textManifest reports manifests found in text. Their content binding needs
// Unicode normalisation, so only the signature and assertions are checked.
func textManifest(c *core.Ctx) textmark.Manifest {
	return func(where string, data []byte) {
		src := c.Src
		c.Src = nil
		meta.Manifest(c, where, data, c2paAction(c))
		c.Src = src
	}
}

func replaced(c *core.Ctx, old, new []byte) *core.Plan {
	if bytes.Equal(old, new) {
		return core.Identity(c.Src)
	}
	p := core.NewPlan(c.Src)
	p.Put(new)
	return p
}

func processBMP(c *core.Ctx) (*core.Plan, error) {
	h, err := c.Src.Read(0, 14)
	if err != nil {
		return nil, err
	}
	size := int64(h[2]) | int64(h[3])<<8 | int64(h[4])<<16 | int64(h[5])<<24
	if size < 26 || size >= c.Src.Size() {
		return core.Identity(c.Src), nil
	}
	p := core.NewPlan(c.Src)
	p.Copy(0, size)
	trailer(c, size)
	return p, nil
}

// trailer reports what follows the logical end of a file.
func trailer(c *core.Ctx, off int64) {
	b := c.Src.Upto(off, 1<<20)
	if len(bytes.Trim(b, "\x00")) == 0 {
		c.Add(core.Finding{Rule: "meta.trailer", Severity: core.Low, Where: "end of file", Detail: "zero padding", Offset: off, Bytes: c.Src.Size() - off})
		return
	}
	d := "unknown data"
	switch {
	case bytes.Contains(b[:min(len(b), 64)], []byte("ftyp")):
		d = "embedded video (motion photo)"
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		d = "additional JPEG (HDR gain map, depth map or preview)"
	case bytes.HasPrefix(b, []byte("PK\x03\x04")):
		d = "ZIP archive"
	default:
		if t := meta.Tool(meta.Latin(b[:min(len(b), 4096)]), false); t != "" {
			c.Add(core.Finding{Rule: "ai.generator", Where: "end of file", Tool: t, Offset: off})
		}
	}
	c.Add(core.Finding{Rule: "meta.trailer", Where: "end of file", Detail: d, Offset: off, Bytes: c.Src.Size() - off})
}

func disclosed(c *core.Ctx, xmp []byte) bool {
	return c.Opt.Disclose != "" && bytes.Equal(xmp, meta.DisclosureXMP(c.Opt.Disclose))
}

func addDisclosed(c *core.Ctx, where string) {
	c.Add(core.Finding{Rule: "ai.source-type", Action: core.Keep, Severity: core.Low, Where: where, Detail: "disclosure written by MarklessX"})
}

// exif reports an EXIF block and returns what should replace it: nothing, or a
// minimal block that preserves a non-default orientation.
func exif(c *core.Ctx, where string, b []byte) []byte {
	for v := 2; v <= 8; v++ {
		if bytes.Equal(b, meta.OrientationExif(v)) && c.Opt.Keeps("orientation") {
			c.Add(core.Finding{Rule: "meta.orientation", Where: where, Detail: fmt.Sprint(v)})
			return b
		}
	}
	o := meta.Exif(c, where, b)
	if o > 1 && c.Opt.Keeps("orientation") {
		c.Add(core.Finding{Rule: "meta.orientation", Where: where, Detail: fmt.Sprint(o)})
		return meta.OrientationExif(o)
	}
	return nil
}
