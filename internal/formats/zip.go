package formats

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
	"github.com/savagine/marklessx/internal/textmark"
)

const (
	maxEntries  = 100_000
	maxEntry    = 512 << 20
	maxExpanded = 2 << 30
)

func zipKind(src *core.Source, ext string) *Format {
	z, err := zip.NewReader(src, src.Size())
	if err != nil {
		return fZIP
	}
	for i, f := range z.File {
		if i > 200 {
			break
		}
		switch {
		case f.Name == "[Content_Types].xml":
			return fOOXML
		case f.Name == "mimetype" && f.UncompressedSize64 < 256:
			b, _ := readEntry(f, 256)
			if s := string(b); strings.HasPrefix(s, "application/epub") {
				return fEPUB
			} else if strings.HasPrefix(s, "application/vnd.oasis.opendocument") {
				return fODF
			}
		case f.Name == "AndroidManifest.xml", f.Name == "META-INF/MANIFEST.MF":
			return nil // signed application packages must not be repacked
		}
	}
	return fZIP
}

func readEntry(f *zip.File, limit int64) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(b)) > limit {
		return nil, core.ErrTooLarge
	}
	return b, err
}

const (
	emptyCore   = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/">%s</cp:coreProperties>`
	emptyApp    = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"/>`
	emptyCustom = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + `<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/custom-properties"/>`
	emptyODF    = `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<office:document-meta xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:dc="http://purl.org/dc/elements/1.1/" office:version="1.3"><office:meta>%s</office:meta></office:document-meta>`
)

// fields lists the leaf elements of a property file.
func fields(b []byte) (out [][2]string) {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	name, text := "", ""
	prop := ""
	for {
		t, err := d.RawToken()
		if err != nil {
			return out
		}
		switch x := t.(type) {
		case xml.StartElement:
			name, text = x.Name.Local, ""
			for _, a := range x.Attr {
				if name == "property" && a.Name.Local == "name" || name == "user-defined" && a.Name.Local == "name" {
					prop = a.Value
				}
			}
		case xml.CharData:
			text += string(x)
		case xml.EndElement:
			if x.Name.Local == name {
				if v := strings.TrimSpace(text); v != "" {
					k := name
					if prop != "" {
						k, prop = prop, ""
					}
					out = append(out, [2]string{k, v})
				}
				name = ""
			}
		}
	}
}

var (
	authorAttr   = regexp.MustCompile(`((?:w|w15|w16cid):(?:author|initials|userId))="([^"]*)"`)
	pptAuthor    = regexp.MustCompile(`((?:<p:cmAuthor|<p188:author)\b[^>]*?\s)(name|initials|userId)="([^"]*)"`)
	odfAuthor    = regexp.MustCompile(`(<(?:dc:creator|meta:creator-initials)\b[^>/]*)>([^<]+)<`)
	rsidRe       = regexp.MustCompile(` w:rsid[A-Za-z]*="[0-9A-Fa-f]{8}"|<w:rsids>.*?</w:rsids>`)
	xlsPerson    = regexp.MustCompile(`((?:displayName|userId))="([^"]*)"`)
	relRe        = regexp.MustCompile(`<Relationship\b[^>]*?/>|<Relationship\b[^>]*?>\s*</Relationship>`)
	targetRe     = regexp.MustCompile(`Target="([^"]*)"`)
	overrideRe   = regexp.MustCompile(`<Override\b[^>]*?PartName="([^"]*)"[^>]*?/>`)
	odfEntryRe   = regexp.MustCompile(`<manifest:file-entry\b[^>]*?manifest:full-path="([^"]*)"[^>]*?/>`)
	opfMetaRe    = regexp.MustCompile(`(?i)\s*<(?:opf:)?meta\b[^>]*?name="(generator|calibre:[^"]*|[^"]*ai[-_]?generated[^"]*)"[^>]*?/?>(?:\s*</(?:opf:)?meta>)?`)
	opfPersonRe  = regexp.MustCompile(`<dc:(creator|contributor|publisher)\b[^>]*>([^<]{1,300})<`) // part of the book
	opfContentRe = regexp.MustCompile(`content="([^"]*)"`)
)

// dropPart decides whether a whole part of a document package goes away.
func dropPart(kind *Format, name string) (rule, detail string) {
	low := strings.ToLower(name)
	switch {
	case path.Ext(low) == ".c2pa", low == "meta-inf/content_credential.c2pa":
		return "c2pa.manifest", ""
	case kind == fOOXML && strings.HasPrefix(low, "docprops/thumbnail"), kind == fODF && strings.HasPrefix(low, "thumbnails/"):
		return "privacy.thumbnail", ""
	case kind == fZIP && (strings.HasPrefix(low, "__macosx/") || path.Base(low) == ".ds_store" || path.Base(low) == "thumbs.db"):
		return "meta.unknown", "file left by macOS or Windows; can reveal names of other files"
	case kind == fOOXML && low == "docmetadata/labelinfo.xml":
		return "privacy.id", "sensitivity label with organisation identifiers"
	}
	return "", ""
}

func processZIP(c *core.Ctx) (*core.Plan, error) {
	src := c.Src
	z, err := zip.NewReader(src, src.Size())
	if err != nil {
		return nil, core.Malformed("ZIP directory: %v", err)
	}
	if len(z.File) > maxEntries {
		return nil, core.ErrTooLarge
	}
	kind := zipKind(src, "")
	if kind == nil {
		return nil, core.ErrUnsupported
	}
	dropped := map[string]bool{}
	for _, f := range z.File {
		if rule, _ := dropPart(kind, f.Name); rule != "" && !(rule == "c2pa.manifest" && c.Opt.Keeps("c2pa")) {
			dropped[f.Name] = true
		}
		if strings.HasPrefix(f.Name, "_xmlsignatures/") {
			c.Warn("the document has a digital signature, which changing the file invalidates")
		}
		if f.Flags&1 != 0 {
			return nil, core.Malformed("encrypted ZIP entries are not supported")
		}
	}
	replaced := map[int][]byte{}
	var total int64
	limit := min(int64(maxExpanded), 128<<20+100*src.Size()) // a small file has no business becoming huge
	for i, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		if !interesting(kind, f.Name) {
			continue
		}
		b, err := readEntry(f, min(maxEntry, limit))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", core.Printable(f.Name, 80), err)
		}
		if total += int64(len(b)); total > limit {
			return nil, core.ErrTooLarge
		}
		if rule, detail := dropPart(kind, f.Name); rule != "" {
			if rule == "c2pa.manifest" {
				meta.Manifest(c, f.Name, b, c2paAction(c))
			} else {
				c.Add(core.Finding{Rule: rule, Where: f.Name, Detail: detail, Bytes: int64(len(b))})
			}
			continue
		}
		n := part(c, kind, f.Name, b, dropped)
		if !bytes.Equal(n, b) {
			replaced[i] = n
		}
	}
	comment := z.Comment
	if comment != "" {
		meta.KV(c, "archive", "Comment", comment)
	}
	if len(replaced) == 0 && len(dropped) == 0 && comment == "" {
		return core.Identity(src), nil
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for i, f := range z.File {
		if dropped[f.Name] {
			continue
		}
		h := zip.FileHeader{Name: f.Name, Method: f.Method, NonUTF8: f.NonUTF8, ExternalAttrs: f.ExternalAttrs, CreatorVersion: f.CreatorVersion, Flags: f.Flags}
		if kind == fZIP {
			h.Modified = f.Modified
		} else {
			h.ModifiedDate = 1<<5 | 1 // 1980-01-01, as Office writes
			h.Modified = time.Time{}
		}
		if n, ok := replaced[i]; ok {
			h.Flags = 0
			if h.Method != zip.Store {
				h.Method = zip.Deflate
			}
			e, err := w.CreateHeader(&h)
			if err != nil {
				return nil, err
			}
			if _, err = e.Write(n); err != nil {
				return nil, err
			}
			continue
		}
		h.CRC32, h.CompressedSize64, h.UncompressedSize64 = f.CRC32, f.CompressedSize64, f.UncompressedSize64
		h.Flags &^= 8 // sizes are known, no data descriptor needed
		e, err := w.CreateRaw(&h)
		if err != nil {
			return nil, err
		}
		r, err := f.OpenRaw()
		if err != nil {
			return nil, err
		}
		if _, err = io.Copy(e, r); err != nil {
			return nil, err
		}
		if out.Len() > core.MaxWhole {
			return nil, core.ErrTooLarge
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	p := core.NewPlan(src)
	p.Put(out.Bytes())
	return p, nil
}

func interesting(kind *Format, name string) bool {
	low := strings.ToLower(name)
	if low == "mimetype" {
		return false
	}
	if kind == fZIP {
		return true
	}
	switch path.Ext(low) {
	case ".xml", ".rels", ".opf", ".xhtml", ".html", ".htm", ".c2pa",
		".jpg", ".jpeg", ".png", ".gif", ".webp", ".svg", ".tif", ".tiff", ".bmp", ".heic", ".avif", ".jxl",
		".mp3", ".mp4", ".m4a", ".m4v", ".mov", ".wav", ".ogg", ".webm", ".pdf", ".docx", ".xlsx", ".pptx":
		return true
	}
	return strings.HasPrefix(low, "docprops/") || strings.HasPrefix(low, "thumbnails/")
}

// part cleans one file of a package.
func part(c *core.Ctx, kind *Format, name string, b []byte, dropped map[string]bool) []byte {
	low := strings.ToLower(name)
	ext := path.Ext(low)
	xmlPart := ext == ".xml" || ext == ".rels" || ext == ".opf"
	switch {
	case kind == fOOXML && (low == "docprops/core.xml" || low == "docprops/app.xml" || low == "docprops/custom.xml"):
		return properties(c, name, low, b)
	case kind == fODF && low == "meta.xml":
		return properties(c, name, low, b)
	case kind == fOOXML && ext == ".rels" && len(dropped) > 0:
		return relRe.ReplaceAllFunc(b, func(m []byte) []byte {
			if t := targetRe.FindSubmatch(m); t != nil && !bytes.Contains(m, []byte(`TargetMode="External"`)) {
				target := html.UnescapeString(string(t[1]))
				if !strings.HasPrefix(target, "/") { // relative to the folder above _rels
					target = path.Join(path.Dir(path.Dir(name)), target)
				}
				if dropped[strings.TrimPrefix(target, "/")] {
					return nil
				}
			}
			return m
		})
	case low == "[content_types].xml" && len(dropped) > 0:
		return overrideRe.ReplaceAllFunc(b, func(m []byte) []byte {
			if dropped[strings.TrimPrefix(string(overrideRe.FindSubmatch(m)[1]), "/")] {
				return nil
			}
			return m
		})
	case kind == fODF && low == "meta-inf/manifest.xml" && len(dropped) > 0:
		return odfEntryRe.ReplaceAllFunc(b, func(m []byte) []byte {
			if dropped[string(odfEntryRe.FindSubmatch(m)[1])] {
				return nil
			}
			return m
		})
	case ext == ".opf":
		for _, m := range opfPersonRe.FindAllSubmatch(b, 20) {
			c.With(core.Keep, func() { meta.KV(c, name, string(m[1]), html.UnescapeString(string(m[2]))) })
		}
		return opfMetaRe.ReplaceAllFunc(b, func(m []byte) []byte {
			k := string(opfMetaRe.FindSubmatch(m)[1])
			v := ""
			if x := opfContentRe.FindSubmatch(m); x != nil {
				v = html.UnescapeString(string(x[1]))
			}
			meta.KV(c, name, k, v)
			return nil
		})
	case kind != fZIP && xmlPart:
		b = reviewers(c, low, b)
		if kind == fOOXML && strings.HasPrefix(low, "word/") {
			b = editSessions(c, low, b)
		}
		if ext != ".xml" || strings.HasPrefix(low, "meta-inf/") || strings.HasPrefix(low, "customxml/") {
			return b
		}
		sub := *c
		sub.Prefix = c.Prefix + name + " › "
		return textmark.Clean(&sub, b, textmark.Mode{Fragment: true, Markup: true}, nil)
	}
	return nested(c, name, name, b)
}

func properties(c *core.Ctx, name, low string, b []byte) []byte {
	found := false
	var kept strings.Builder
	for _, f := range fields(b) {
		k, v := f[0], f[1]
		switch k {
		// Counters and layout data say nothing about people or tools.
		case "Pages", "Words", "Characters", "CharactersWithSpaces", "Lines", "Paragraphs", "DocSecurity", "ScaleCrop", "LinksUpToDate",
			"SharedDoc", "HyperlinksChanged", "lpstr", "i4", "Slides", "Notes", "HiddenSlides", "MMClips", "PresentationFormat", "TotalTime",
			"editing-cycles", "editing-duration":
			if k != "TotalTime" && k != "editing-duration" && k != "editing-cycles" || v == "0" || v == "PT0S" {
				continue
			}
		}
		if c.Opt.Keeps("tags") && (k == "title" || k == "subject") && meta.Tool(v, false) == "" {
			fmt.Fprintf(&kept, "<dc:%s>%s</dc:%s>", k, html.EscapeString(v), k)
			c.With(core.Keep, func() { meta.KV(c, name, k, v) })
			continue
		}
		found = true
		meta.KV(c, name, k, v)
	}
	if !found {
		return b
	}
	switch low {
	case "docprops/app.xml":
		return []byte(emptyApp)
	case "docprops/custom.xml":
		return []byte(emptyCustom)
	case "meta.xml":
		return fmt.Appendf(nil, emptyODF, kept.String())
	}
	return fmt.Appendf(nil, emptyCore, kept.String())
}

// reviewers finds the names attached to comments and tracked changes.
func reviewers(c *core.Ctx, low string, b []byte) []byte {
	var re *regexp.Regexp
	val := 2
	rep := `$1="Author"`
	switch {
	case strings.HasPrefix(low, "word/"):
		re = authorAttr
	case strings.HasPrefix(low, "ppt/") && strings.Contains(low, "author"):
		re, val, rep = pptAuthor, 3, `$1$2="Author"`
	case strings.HasPrefix(low, "xl/persons/"):
		re = xlsPerson
	case low == "content.xml" || low == "styles.xml": // OpenDocument
		re, rep = odfAuthor, `$1>Author<`
	default:
		return b
	}
	names := map[string]int{}
	var order []string
	// The patterns have no literal prefix, so rule parts out cheaply first.
	if !bytes.Contains(b, []byte(":author")) && !bytes.Contains(b, []byte("displayName")) && !bytes.Contains(b, []byte("userId")) && !bytes.Contains(b, []byte("cmAuthor")) && !bytes.Contains(b, []byte(":initials")) && !bytes.Contains(b, []byte("creator")) {
		return b
	}
	for _, m := range re.FindAllSubmatch(b, -1) {
		if n := html.UnescapeString(string(m[val])); n != "" && n != "Author" {
			if names[n]++; names[n] == 1 {
				order = append(order, n)
			}
		}
	}
	if len(order) == 0 {
		return b
	}
	act := core.Keep
	if c.Opt.Strict {
		act = core.Rewrite
	}
	for i, n := range order {
		if i == 50 {
			break
		}
		c.Add(core.Finding{Rule: "privacy.author", Action: act, Where: low + " (reviewer)", Detail: n, Count: names[n]})
	}
	if act == core.Keep {
		return b
	}
	return re.ReplaceAll(b, []byte(rep))
}

// editSessions handles the random numbers Word attaches to every run of text.
// They link documents that share an editing history.
func editSessions(c *core.Ctx, name string, b []byte) []byte {
	if !bytes.Contains(b, []byte("w:rsid")) {
		return b
	}
	n := len(rsidRe.FindAllIndex(b, -1))
	if n == 0 {
		return b
	}
	act := core.Keep
	if c.Opt.Strict {
		act = core.Remove
	}
	c.Add(core.Finding{Rule: "privacy.id", Action: act, Where: name, Detail: "editing session identifiers (rsid)", Count: n})
	if act == core.Keep {
		return b
	}
	return rsidRe.ReplaceAll(b, nil)
}
