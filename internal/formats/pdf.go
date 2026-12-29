package formats

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
	"github.com/savagine/marklessx/internal/textmark"
)

var errEncryptedPDF = errors.New("the PDF is encrypted: remove its password first")

func pdfText(b pdfStr) string {
	if len(b) >= 2 && (b[0] == 0xFE && b[1] == 0xFF || b[0] == 0xFF && b[1] == 0xFE) {
		return meta.UTF16(b, binary.BigEndian)
	}
	return meta.Latin(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")))
}

// processPDF rewrites the document with only the objects its pages still use.
// Metadata, editor data and earlier revisions are not copied, so nothing can be
// recovered from the output.
func processPDF(c *core.Ctx) (*core.Plan, error) {
	b, err := c.Src.All()
	if err != nil {
		return nil, err
	}
	f, err := openPDF(b, c.Spend)
	if err != nil {
		return nil, err
	}
	if f.trailer.get("Encrypt") != nil {
		return nil, errEncryptedPDF
	}
	w := &pdfCleaner{c: c, f: f, done: map[int]any{}, gens: map[int]int{}}

	if info := f.dict(f.trailer.get("Info")); info != nil {
		kept := &pdfDict{m: map[string]any{}}
		for _, k := range info.keys {
			s, ok := f.resolve(info.m[k]).(pdfStr)
			if !ok || len(s) == 0 {
				continue
			}
			v := pdfText(s)
			if c.Opt.Keeps("tags") && (k == "Title" || k == "Subject" || k == "Keywords") && meta.Tool(v, false) == "" {
				kept.set(k, s)
				c.With(core.Keep, func() { meta.KV(c, "Info", infoName(k), v) })
				continue
			}
			w.changed = true
			meta.KV(c, "Info", infoName(k), v)
		}
		if len(kept.keys) > 0 {
			w.info = kept
		}
	}
	if f.revisions > 0 {
		w.changed = true
		c.Add(core.Finding{Rule: "privacy.revision", Where: "incremental updates", Count: f.revisions})
	}
	if i := bytes.LastIndex(b, []byte("%%EOF")); i >= 0 {
		if rest := bytes.TrimLeft(b[i+5:], "\r\n \t\x00"); len(rest) > 0 {
			w.changed = true
			trailer(c, int64(len(b)-len(rest)))
		}
	}
	root, ok := f.trailer.get("Root").(pdfRef)
	if !ok {
		return nil, core.Malformed("PDF has no catalog")
	}
	w.queue = []pdfRef{root}
	for len(w.queue) > 0 {
		r := w.queue[0]
		w.queue = w.queue[1:]
		if _, seen := w.done[r.num]; seen {
			continue
		}
		w.done[r.num] = nil
		w.gens[r.num] = f.xref[r.num].gen
		w.at = r.num
		w.done[r.num] = w.visit(f.object(r.num))
		if len(w.done) > 1<<22 {
			return nil, core.ErrTooLarge
		}
	}
	if n := w.orphans(); n > 0 {
		w.changed = true
		c.Add(core.Finding{Rule: "privacy.revision", Severity: core.Low, Where: "unused objects", Detail: "content that no page refers to any more", Count: n})
	}
	if w.signed {
		c.Warn("the PDF has a digital signature, which rewriting the file invalidates")
	}
	if w.pdfa && !c.Opt.Strict {
		c.Warn("the XMP packet declared PDF/A or PDF/UA conformance; the cleaned file no longer does")
	}
	if !w.changed {
		return core.Identity(c.Src), nil
	}
	p := core.NewPlan(c.Src)
	p.Put(w.write(root))
	return p, nil
}

// orphans counts objects that hold content but cannot be reached from the
// catalogue: what editors leave behind when something is deleted.
func (w *pdfCleaner) orphans() (n int) {
	info, _ := w.f.trailer.get("Info").(pdfRef)
	hints := -1
	for num, loc := range w.f.xref {
		if d, ok := w.f.object(num).(*pdfDict); ok && loc.stream == 0 && d.get("Linearized") != nil {
			if h, ok := d.get("H").(pdfArr); ok && len(h) > 0 {
				hints, _ = w.f.int(h[0])
			}
		}
	}
	for num := range w.f.xref {
		if _, used := w.done[num]; used || num == info.num || w.f.xref[num].stream == 0 && w.f.xref[num].off == hints {
			continue
		}
		var d *pdfDict
		switch x := w.f.object(num).(type) {
		case *pdfStream:
			if t := x.dict.get("Type"); t == pdfName("ObjStm") || t == pdfName("XRef") {
				continue
			}
			n++
			continue
		case *pdfDict:
			d = x
		}
		if d != nil && len(d.keys) > 0 && d.get("Linearized") == nil {
			n++
		}
	}
	return n
}

type pdfCleaner struct {
	c       *core.Ctx
	f       *pdfFile
	done    map[int]any
	gens    map[int]int
	queue   []pdfRef
	info    *pdfDict
	changed bool
	signed  bool
	pdfa    bool
	at      int
	authors map[string]bool
}

func (w *pdfCleaner) manifestSpec(v any) bool {
	d := w.f.dict(v)
	return d != nil && (d.get("AFRelationship") == pdfName("C2PA_Manifest") || d.get("Subtype") == pdfName("application/c2pa"))
}

func (w *pdfCleaner) dropManifest(v any) {
	d := w.f.dict(v)
	act := noKeep(w.c)
	if ef := w.f.dict(d.get("EF")); ef != nil {
		for _, k := range []string{"F", "UF"} {
			if s, ok := w.f.resolve(ef.get(k)).(*pdfStream); ok {
				if data, err := w.f.decode(s); err == nil {
					src := w.c.Src
					meta.Manifest(w.c, "embedded file", data, act)
					w.c.Src = src
					return
				}
			}
		}
	}
	w.c.Add(core.Finding{Rule: "c2pa.manifest", Action: act, Where: "embedded file"})
}

// visit copies a value, leaving out what must go and queueing references.
func (w *pdfCleaner) visit(v any) any {
	switch x := v.(type) {
	case pdfRef:
		if _, ok := w.f.xref[x.num]; !ok {
			return pdfTok("null")
		}
		w.queue = append(w.queue, x)
		return x
	case pdfArr:
		out := make(pdfArr, 0, len(x))
		for i := 0; i < len(x); i++ {
			// Name tree leaves are flat lists of key, value pairs.
			if _, key := x[i].(pdfStr); key && i+1 < len(x) && w.manifestSpec(x[i+1]) {
				w.changed = true
				i++
				continue
			}
			if w.manifestSpec(x[i]) {
				w.changed = true
				w.once("af", func() { w.dropManifest(x[i]) })
				continue
			}
			out = append(out, w.visit(x[i]))
		}
		return out
	case *pdfStream:
		w.c.Spend(int64(len(x.data)))
		d := w.dict(x.dict)
		d.set("Length", pdfTok(strconv.Itoa(len(x.data))))
		data := x.data
		filter := w.f.resolve(x.dict.get("Filter"))
		if a, ok := filter.(pdfArr); ok && len(a) == 1 {
			filter = w.f.resolve(a[0])
		}
		if filter == pdfName("DCTDecode") {
			data = nested(w.c, fmt.Sprintf("image in object %d", w.at), "image.jpg", x.data, "image")
			if !bytes.Equal(data, x.data) {
				w.changed = true
				d.set("Length", pdfTok(strconv.Itoa(len(data))))
			}
		}
		return &pdfStream{d, data}
	case *pdfDict:
		return w.dict(x)
	}
	return v
}

func (w *pdfCleaner) once(key string, fn func()) {
	if w.authors == nil {
		w.authors = map[string]bool{}
	}
	if !w.authors[key] {
		w.authors[key] = true
		fn()
	}
}

func (w *pdfCleaner) dict(x *pdfDict) *pdfDict {
	out := &pdfDict{m: make(map[string]any, len(x.m))}
	sub, _ := x.get("Subtype").(pdfName)
	markup := x.get("Rect") != nil && sub != "" && sub != "Widget" && sub != "Link"
	if t := x.get("Type"); (t == pdfName("Sig") || t == pdfName("DocTimeStamp")) && x.get("ByteRange") != nil {
		w.signed = true
	}
	for _, k := range x.keys {
		v := x.m[k]
		switch k {
		case "Metadata":
			s, ok := w.f.resolve(v).(*pdfStream)
			if !ok {
				break
			}
			w.changed = true
			if data, err := w.f.decode(s); err == nil {
				where := "XMP"
				if x.get("Pages") == nil {
					where = fmt.Sprintf("XMP of object %d", w.at)
				}
				w.pdfa = w.pdfa || bytes.Contains(data, []byte("pdfaid")) || bytes.Contains(data, []byte("pdfuaid"))
				meta.XMP(w.c, where, data)
			} else {
				w.c.Add(core.Finding{Rule: "meta.xmp", Where: "XMP"})
			}
			continue
		case "PieceInfo":
			w.changed = true
			d := "application data"
			if p := w.f.dict(v); p != nil {
				d += ": " + strings.Join(p.keys, ", ")
			}
			w.once("piece"+d, func() { w.c.Add(core.Finding{Rule: "privacy.id", Where: "PieceInfo", Detail: d}) })
			continue
		case "AF", "FS":
			if w.manifestSpec(v) {
				w.changed = true
				w.once("af", func() { w.dropManifest(v) })
				continue
			}
		case "T":
			s, ok := w.f.resolve(v).(pdfStr)
			if markup && ok && len(s) > 0 {
				act := core.Keep
				if w.c.Opt.Strict {
					act, w.changed = core.Remove, true
				}
				name := pdfText(s)
				w.once("author"+name, func() {
					w.c.Add(core.Finding{Rule: "privacy.author", Action: act, Where: "annotation", Detail: name})
				})
				if act == core.Remove {
					continue
				}
			}
		case "M", "CreationDate", "ModDate":
			if s, ok := w.f.resolve(v).(pdfStr); ok && len(s) > 0 && (markup || x.get("Size") != nil || x.get("CheckSum") != nil) {
				act := core.Keep
				if w.c.Opt.Strict {
					act, w.changed = core.Remove, true
				}
				w.once("dates", func() {
					w.c.Add(core.Finding{Rule: "privacy.date", Action: act, Where: "annotations and attachments", Detail: pdfText(s)})
				})
				if act == core.Remove {
					continue
				}
			}
		case "URI":
			if s, ok := w.f.resolve(v).(pdfStr); ok && bytes.Contains(s, []byte("utm_source=")) {
				if n := textmark.Link(w.c, s); !bytes.Equal(n, s) {
					w.changed = true
					out.set(k, pdfStr(n))
					continue
				}
			}
		case "EF":
			w.once("ef", func() { w.c.Warn("files attached to the PDF are kept and were not inspected") })
		case "Length":
			if _, ref := v.(pdfRef); ref {
				if n, ok := w.f.int(v); ok { // written directly, so the helper object goes away
					out.set(k, pdfTok(strconv.Itoa(n)))
					continue
				}
			}
		}
		out.set(k, w.visit(v))
	}
	return out
}

func (w *pdfCleaner) write(root pdfRef) []byte {
	var out bytes.Buffer
	head := w.f.b[:min(len(w.f.b), 8)]
	version := "%PDF-1.7"
	if len(head) == 8 && head[5] >= '1' && head[5] <= '2' && head[6] == '.' {
		version = string(head)
	}
	if w.f.packed && version < "%PDF-1.5" {
		version = "%PDF-1.5"
	}
	out.WriteString(version + "\n%\xe2\xe3\xcf\xd3\n")
	nums := make([]int, 0, len(w.done))
	top := 0
	for n := range w.done {
		nums = append(nums, n)
		top = max(top, n)
	}
	sort.Ints(nums)
	infoRef := pdfRef{}
	if w.info != nil {
		top++
		infoRef = pdfRef{top, 0}
		w.done[top] = w.info
		nums = append(nums, top)
	}
	type entry struct{ typ, a, b int }
	xref := map[int]entry{}
	object := func(n int, v any) {
		xref[n] = entry{1, out.Len(), w.gens[n]}
		fmt.Fprintf(&out, "%d %d obj\n", n, w.gens[n])
		if s, ok := v.(*pdfStream); ok {
			pdfWrite(&out, s.dict)
			out.WriteString("\nstream\n")
			out.Write(s.data)
			out.WriteString("\nendstream")
		} else {
			pdfWrite(&out, v)
		}
		out.WriteString("\nendobj\n")
	}
	var loose []int
	for _, n := range nums {
		if _, stream := w.done[n].(*pdfStream); stream || !w.f.packed || w.gens[n] != 0 {
			object(n, w.done[n])
		} else {
			loose = append(loose, n)
		}
	}
	for len(loose) > 0 {
		batch := loose[:min(len(loose), 200)]
		loose = loose[len(batch):]
		var idx, body bytes.Buffer
		top++
		for i, n := range batch {
			fmt.Fprintf(&idx, "%d %d ", n, body.Len())
			pdfWrite(&body, w.done[n])
			body.WriteByte('\n')
			xref[n] = entry{2, top, i}
		}
		data := deflate(append(idx.Bytes(), body.Bytes()...))
		d := &pdfDict{m: map[string]any{}}
		d.set("Type", pdfName("ObjStm"))
		d.set("N", pdfTok(strconv.Itoa(len(batch))))
		d.set("First", pdfTok(strconv.Itoa(idx.Len())))
		d.set("Filter", pdfName("FlateDecode"))
		d.set("Length", pdfTok(strconv.Itoa(len(data))))
		object(top, &pdfStream{d, data})
	}
	sum := sha256.Sum256(out.Bytes())
	id := pdfStr(sum[:16])
	t := &pdfDict{m: map[string]any{}}
	t.set("Root", root)
	if w.info != nil {
		t.set("Info", infoRef)
	}
	t.set("ID", pdfArr{id, id})
	at := out.Len()
	if w.f.packed {
		top++
		xref[top] = entry{1, at, 0}
		t.set("Type", pdfName("XRef"))
		t.set("Size", pdfTok(strconv.Itoa(top+1)))
		t.set("W", pdfArr{pdfTok("1"), pdfTok("8"), pdfTok("2")})
		var data []byte
		for n := 0; n <= top; n++ {
			e := xref[n]
			if n == 0 {
				e.b = 65535
			}
			data = append(data, byte(e.typ))
			data = be.AppendUint64(data, uint64(e.a))
			data = be.AppendUint16(data, uint16(e.b))
		}
		data = deflate(data)
		t.set("Filter", pdfName("FlateDecode"))
		t.set("Length", pdfTok(strconv.Itoa(len(data))))
		fmt.Fprintf(&out, "%d 0 obj\n", top)
		pdfWrite(&out, t)
		out.WriteString("\nstream\n")
		out.Write(data)
		out.WriteString("\nendstream\nendobj\n")
	} else {
		t.set("Size", pdfTok(strconv.Itoa(top+1)))
		out.WriteString("xref\n0 1\n0000000000 65535 f \n")
		for i := 0; i < len(nums); {
			j := i
			for j < len(nums) && nums[j] == nums[i]+j-i {
				j++
			}
			fmt.Fprintf(&out, "%d %d\n", nums[i], j-i)
			for ; i < j; i++ {
				e := xref[nums[i]]
				fmt.Fprintf(&out, "%010d %05d n \n", e.a, e.b)
			}
		}
		out.WriteString("trailer\n")
		pdfWrite(&out, t)
		out.WriteByte('\n')
	}
	fmt.Fprintf(&out, "startxref\n%d\n%%%%EOF\n", at)
	return out.Bytes()
}

// infoName disambiguates the Creator entry, which in PDF names a program.
func infoName(k string) string {
	if k == "Creator" {
		return "CreatorTool"
	}
	return k
}
