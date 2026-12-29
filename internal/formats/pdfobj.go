package formats

import (
	"bytes"
	"compress/zlib"
	"strconv"

	"github.com/savagine/marklessx/internal/core"
)

// The PDF object model. Numbers and keywords keep their original spelling.
type (
	pdfName string
	pdfTok  string // numbers, true, false, null
	pdfStr  []byte // decoded string
	pdfRef  struct{ num, gen int }
	pdfArr  []any
	pdfDict struct {
		keys []string
		m    map[string]any
	}
	pdfStream struct {
		dict *pdfDict
		data []byte
	}
)

func (d *pdfDict) get(k string) any {
	if d == nil {
		return nil
	}
	return d.m[k]
}

func (d *pdfDict) set(k string, v any) {
	if _, ok := d.m[k]; !ok {
		d.keys = append(d.keys, k)
	}
	d.m[k] = v
}

func (d *pdfDict) del(k string) {
	if _, ok := d.m[k]; !ok {
		return
	}
	delete(d.m, k)
	for i, x := range d.keys {
		if x == k {
			d.keys = append(d.keys[:i:i], d.keys[i+1:]...)
			return
		}
	}
}

type pdfLexer struct {
	f     *pdfFile
	b     []byte
	pos   int
	depth int
}

func (f *pdfFile) lex(b []byte, pos int) *pdfLexer { return &pdfLexer{f: f, b: b, pos: pos} }

func pdfSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func pdfDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func (l *pdfLexer) skip() {
	from := l.pos
	defer func() { l.f.spend(int64(l.pos - from)) }()
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		if c == '%' {
			for l.pos < len(l.b) && l.b[l.pos] != '\n' && l.b[l.pos] != '\r' {
				l.pos++
			}
		} else if pdfSpace(c) {
			l.pos++
		} else {
			return
		}
	}
}

func (l *pdfLexer) word() string {
	l.skip()
	s := l.pos
	for l.pos < len(l.b) && !pdfSpace(l.b[l.pos]) && !pdfDelim(l.b[l.pos]) {
		l.pos++
	}
	l.f.spend(int64(l.pos - s + 1))
	return string(l.b[s:l.pos])
}

func (l *pdfLexer) integer() (int, bool) {
	n, err := strconv.Atoi(l.word())
	return n, err == nil && n >= 0
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func (l *pdfLexer) value() (any, error) {
	l.skip()
	if l.pos >= len(l.b) {
		return nil, core.Malformed("PDF object is truncated")
	}
	if l.depth++; l.depth > 200 {
		return nil, core.Malformed("PDF nesting is too deep")
	}
	defer func() { l.depth-- }()
	switch c := l.b[l.pos]; {
	case c == '/':
		l.pos++
		var n []byte
		for l.pos < len(l.b) && !pdfSpace(l.b[l.pos]) && !pdfDelim(l.b[l.pos]) {
			x := l.b[l.pos]
			if x == '#' && l.pos+2 < len(l.b) {
				if h, k := unhex(l.b[l.pos+1]), unhex(l.b[l.pos+2]); h >= 0 && k >= 0 {
					x = byte(h<<4 | k)
					l.pos += 2
				}
			}
			n = append(n, x)
			l.pos++
		}
		return pdfName(n), nil
	case c == '(':
		return l.literal()
	case c == '<' && l.pos+1 < len(l.b) && l.b[l.pos+1] == '<':
		l.pos += 2
		d := &pdfDict{m: map[string]any{}}
		for {
			l.skip()
			if l.pos+1 >= len(l.b) {
				return nil, core.Malformed("PDF dictionary is truncated")
			}
			if l.b[l.pos] == '>' && l.b[l.pos+1] == '>' {
				l.pos += 2
				return d, nil
			}
			k, err := l.value()
			if err != nil {
				return nil, err
			}
			n, ok := k.(pdfName)
			if !ok {
				return nil, core.Malformed("PDF dictionary key is not a name")
			}
			v, err := l.value()
			if err != nil {
				return nil, err
			}
			d.set(string(n), v)
		}
	case c == '<':
		l.pos++
		var out []byte
		if bytes.IndexByte(l.b[l.pos:], '>') < 0 {
			l.f.spend(int64(len(l.b) - l.pos))
			return nil, core.Malformed("PDF string is truncated")
		}
		hi := -1
		for l.pos < len(l.b) && l.b[l.pos] != '>' {
			if h := unhex(l.b[l.pos]); h >= 0 {
				if hi < 0 {
					hi = h
				} else {
					out, hi = append(out, byte(hi<<4|h)), -1
				}
			}
			l.pos++
		}
		if hi >= 0 {
			out = append(out, byte(hi<<4))
		}
		l.pos++
		l.f.spend(int64(4 * len(out)))
		return pdfStr(out), nil
	case c == '[':
		l.pos++
		a := pdfArr{}
		for {
			l.skip()
			if l.pos >= len(l.b) {
				return nil, core.Malformed("PDF array is truncated")
			}
			if l.b[l.pos] == ']' {
				l.pos++
				return a, nil
			}
			v, err := l.value()
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
	case pdfDelim(c):
		return nil, core.Malformed("unexpected %q in a PDF object", c)
	}
	w := l.word()
	if n, err := strconv.Atoi(w); err == nil && n >= 0 && w[0] != '+' { // maybe "n g R"
		save := l.pos
		if g, ok := l.integer(); ok && l.word() == "R" {
			return pdfRef{n, g}, nil
		}
		l.pos = save
	}
	return pdfTok(w), nil
}

func (l *pdfLexer) literal() (any, error) {
	from := l.pos
	defer func() { l.f.spend(int64(4 * (l.pos - from))) }()
	l.pos++
	var out []byte
	for depth := 1; l.pos < len(l.b); l.pos++ {
		c := l.b[l.pos]
		switch c {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				l.pos++
				return pdfStr(out), nil
			}
		case '\r':
			if l.pos+1 < len(l.b) && l.b[l.pos+1] == '\n' {
				l.pos++
			}
			c = '\n'
		case '\\':
			if l.pos++; l.pos >= len(l.b) {
				break
			}
			c = l.b[l.pos]
			switch c {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'f':
				c = '\f'
			case '\r':
				if l.pos+1 < len(l.b) && l.b[l.pos+1] == '\n' {
					l.pos++
				}
				continue
			case '\n':
				continue
			default:
				if c >= '0' && c <= '7' {
					v := 0
					n := 0
					for ; n < 3 && l.pos+n < len(l.b) && l.b[l.pos+n] >= '0' && l.b[l.pos+n] <= '7'; n++ {
						v = v<<3 | int(l.b[l.pos+n]-'0')
					}
					l.pos += n - 1
					c = byte(v)
				}
			}
		}
		out = append(out, c)
	}
	return nil, core.Malformed("PDF string is truncated")
}

func pdfWrite(w *bytes.Buffer, v any) {
	switch x := v.(type) {
	case nil:
		w.WriteString("null")
	case pdfTok:
		w.WriteString(string(x))
	case pdfName:
		w.WriteByte('/')
		for i := 0; i < len(x); i++ {
			if c := x[i]; c <= ' ' || c > '~' || c == '#' || pdfDelim(c) {
				w.WriteByte('#')
				w.WriteByte("0123456789ABCDEF"[c>>4])
				w.WriteByte("0123456789ABCDEF"[c&15])
			} else {
				w.WriteByte(c)
			}
		}
	case pdfStr:
		w.WriteByte('(')
		for _, c := range x {
			switch c {
			case '(', ')', '\\':
				w.WriteByte('\\')
				w.WriteByte(c)
			case '\r':
				w.WriteString(`\r`)
			default:
				w.WriteByte(c)
			}
		}
		w.WriteByte(')')
	case pdfRef:
		w.WriteString(strconv.Itoa(x.num) + " " + strconv.Itoa(x.gen) + " R")
	case pdfArr:
		w.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				w.WriteByte(' ')
			}
			pdfWrite(w, e)
		}
		w.WriteByte(']')
	case *pdfDict:
		w.WriteString("<<")
		for _, k := range x.keys {
			pdfWrite(w, pdfName(k))
			w.WriteByte(' ')
			pdfWrite(w, x.m[k])
		}
		w.WriteString(">>")
	}
}

// maxObject is the highest object number the format allows.
const maxObject = 8388607

type pdfLoc struct {
	off    int // file offset, or index inside the object stream
	gen    int
	stream int // containing object stream, 0 when not compressed
}

type pdfFile struct {
	spend     func(int64)
	depth     int
	noStream  int // no "endstream" exists at or after this offset
	revisions int
	tail      int // where the last %%EOF ends
	b         []byte
	xref      map[int]pdfLoc
	trailer   *pdfDict
	cache     map[int]any
	objstm    map[int][]any
	objnum    map[int][]int
	packed    bool
	busy      map[int]bool
}

func (f *pdfFile) int(v any) (int, bool) {
	t, ok := f.resolve(v).(pdfTok)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(string(t))
	return n, err == nil
}

func (f *pdfFile) resolve(v any) any {
	for i := 0; i < 32; i++ {
		r, ok := v.(pdfRef)
		if !ok {
			return v
		}
		v = f.object(r.num)
	}
	return nil
}

func (f *pdfFile) dict(v any) *pdfDict {
	switch x := f.resolve(v).(type) {
	case *pdfDict:
		return x
	case *pdfStream:
		return x.dict
	}
	return nil
}

func (f *pdfFile) object(n int) any {
	if v, ok := f.cache[n]; ok {
		return v
	}
	loc, ok := f.xref[n]
	if !ok || f.busy[n] {
		return nil
	}
	if f.depth > 64 { // lengths that point at each other in a long chain
		return nil
	}
	f.depth++
	f.busy[n] = true
	defer func() { f.depth--; delete(f.busy, n) }()
	var v any
	if loc.stream != 0 {
		objs, nums := f.objects(loc.stream)
		if loc.off >= 0 && loc.off < len(objs) && nums[loc.off] == n {
			v = objs[loc.off]
		} else {
			for i := range nums {
				if nums[i] == n {
					v = objs[i]
				}
			}
		}
	} else {
		v, _ = f.parseAt(loc.off, n)
	}
	f.cache[n] = v
	return v
}

// parseAt reads "n g obj ..." at off. want < 0 accepts any number.
func (f *pdfFile) parseAt(off, want int) (any, int) {
	if off < 0 || off > len(f.b) {
		return nil, -1
	}
	l := f.lex(f.b, off)
	n, ok1 := l.integer()
	_, ok2 := l.integer()
	if !ok1 || !ok2 || l.word() != "obj" || want >= 0 && n != want {
		return nil, -1
	}
	v, err := l.value()
	if err != nil {
		return nil, n
	}
	d, ok := v.(*pdfDict)
	if !ok {
		return v, n
	}
	save := l.pos
	if l.word() != "stream" {
		l.pos = save
		return v, n
	}
	if l.pos < len(f.b) && f.b[l.pos] == '\r' {
		l.pos++
	}
	if l.pos < len(f.b) && f.b[l.pos] == '\n' {
		l.pos++
	}
	start := l.pos
	if size, ok := f.int(d.get("Length")); ok && size >= 0 && size <= len(f.b)-start {
		tail := bytes.TrimLeft(f.b[start+size:min(len(f.b), start+size+32)], "\r\n \t\x00")
		if bytes.HasPrefix(tail, []byte("endstream")) {
			return &pdfStream{d, f.b[start : start+size]}, n
		}
	}
	if start >= f.noStream {
		return nil, n
	}
	i := bytes.Index(f.b[start:], []byte("endstream"))
	if i < 0 {
		f.noStream = start
		return nil, n
	}
	f.spend(int64(i))
	data := f.b[start : start+i]
	data = bytes.TrimSuffix(data, []byte("\n"))
	data = bytes.TrimSuffix(data, []byte("\r"))
	return &pdfStream{d, data}, n
}

// decode undoes FlateDecode with PNG predictors, the only encoding that
// cross-reference and object streams use in practice.
func (f *pdfFile) decode(s *pdfStream) ([]byte, error) {
	filter := f.resolve(s.dict.get("Filter"))
	parms := f.resolve(s.dict.get("DecodeParms"))
	if a, ok := filter.(pdfArr); ok {
		if len(a) > 1 {
			return nil, core.Malformed("unsupported PDF filter chain")
		}
		filter = nil
		if len(a) == 1 {
			filter = f.resolve(a[0])
		}
		if p, ok := parms.(pdfArr); ok && len(p) > 0 {
			parms = f.resolve(p[0])
		}
	}
	if filter == nil {
		return s.data, nil
	}
	if filter != pdfName("FlateDecode") {
		return nil, core.Malformed("unsupported PDF filter")
	}
	out := inflate(s.data, core.MaxBlock)
	f.spend(int64(4 * len(out)))
	if out == nil {
		return nil, core.Malformed("damaged PDF stream")
	}
	p, _ := parms.(*pdfDict)
	pred, _ := f.int(p.get("Predictor"))
	if pred < 10 {
		return out, nil
	}
	num := func(k string, def int) int {
		if n, ok := f.int(p.get(k)); ok && n > 0 && n < 1<<16 {
			return n
		}
		return def
	}
	bpp := max(1, num("Colors", 1)*num("BitsPerComponent", 8)/8)
	row := (num("Columns", 1)*num("Colors", 1)*num("BitsPerComponent", 8) + 7) / 8
	prev := make([]byte, row)
	var res []byte
	for len(out) > row {
		t, cur := out[0], bytes.Clone(out[1:1+row])
		out = out[1+row:]
		for i := range cur {
			var a, b, c int
			b = int(prev[i])
			if i >= bpp {
				a, c = int(cur[i-bpp]), int(prev[i-bpp])
			}
			switch t {
			case 1:
				cur[i] += byte(a)
			case 2:
				cur[i] += byte(b)
			case 3:
				cur[i] += byte((a + b) / 2)
			case 4:
				q := a + b - c
				pa, pb, pc := abs(q-a), abs(q-b), abs(q-c)
				switch {
				case pa <= pb && pa <= pc:
					cur[i] += byte(a)
				case pb <= pc:
					cur[i] += byte(b)
				default:
					cur[i] += byte(c)
				}
			}
		}
		res = append(res, cur...)
		prev = cur
	}
	return res, nil
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func (f *pdfFile) objects(n int) ([]any, []int) {
	if o, ok := f.objstm[n]; ok {
		return o, f.objnum[n]
	}
	f.objstm[n] = nil
	s, ok := f.object(n).(*pdfStream)
	if !ok {
		return nil, nil
	}
	data, err := f.decode(s)
	first, ok1 := f.int(s.dict.get("First"))
	count, ok2 := f.int(s.dict.get("N"))
	if err != nil || !ok1 || !ok2 || first < 0 || first > len(data) || count > len(data) {
		return nil, nil
	}
	head := f.lex(data[:first], 0)
	var objs []any
	var nums []int
	for i := 0; i < count; i++ {
		num, ok1 := head.integer()
		off, ok2 := head.integer()
		if !ok1 || !ok2 || off > len(data)-first {
			break
		}
		v, _ := f.lex(data, first+off).value()
		objs, nums = append(objs, v), append(nums, num)
	}
	f.objstm[n], f.objnum[n] = objs, nums
	return objs, nums
}

func openPDF(b []byte, spend func(int64)) (*pdfFile, error) {
	// Offsets count from the header, which may follow junk.
	if i := bytes.Index(b[:min(len(b), 1024)], []byte("%PDF-")); i > 0 {
		b = b[i:]
	}
	f := &pdfFile{spend: spend, noStream: len(b), b: b, xref: map[int]pdfLoc{}, cache: map[int]any{}, objstm: map[int][]any{}, objnum: map[int][]int{}, busy: map[int]bool{}}
	if f.readXref() && f.dict(f.dict(f.trailer.get("Root")).get("Pages")) != nil {
		return f, nil
	}
	f.xref, f.cache, f.objstm, f.objnum = map[int]pdfLoc{}, map[int]any{}, map[int][]any{}, map[int][]int{}
	f.trailer, f.revisions = nil, max(0, bytes.Count(b, []byte("%%EOF"))-1)
	f.rebuild()
	if f.trailer == nil || f.dict(f.trailer.get("Root")) == nil {
		return nil, core.Malformed("PDF cross-reference data cannot be read")
	}
	return f, nil
}

func (f *pdfFile) readXref() bool {
	i := bytes.LastIndex(f.b, []byte("startxref"))
	if i < 0 {
		return false
	}
	l := f.lex(f.b, i+9)
	off, ok := l.integer()
	seen := map[int]bool{}
	hybrid := map[int]bool{}
	queue := []int{off}
	for ok && len(queue) > 0 {
		off, queue = queue[0], queue[1:]
		if seen[off] || off < 0 || off >= len(f.b) {
			continue
		}
		seen[off] = true
		l := f.lex(f.b, off)
		var t *pdfDict
		if l.word() == "xref" {
			for {
				save := l.pos
				start, ok1 := l.integer()
				n, ok2 := l.integer()
				if !ok1 || !ok2 {
					l.pos = save
					break
				}
				for k := 0; k < n; k++ {
					f.spend(32)
					o, ok1 := l.integer()
					g, ok2 := l.integer()
					kind := l.word()
					if !ok1 || !ok2 {
						return false
					}
					if _, dup := f.xref[start+k]; !dup {
						if kind == "n" {
							f.xref[start+k] = pdfLoc{off: o, gen: g}
						} else {
							f.xref[start+k] = pdfLoc{off: -1}
						}
					}
				}
			}
			if l.word() != "trailer" {
				return false
			}
			v, err := l.value()
			t, _ = v.(*pdfDict)
			if err != nil || t == nil {
				return false
			}
			if x, ok := f.int(t.get("XRefStm")); ok {
				hybrid[x] = true
				queue = append([]int{x}, queue...)
			}
		} else {
			v, _ := f.parseAt(off, -1)
			s, ok := v.(*pdfStream)
			if !ok || !f.xrefStream(s) {
				return false
			}
			t = s.dict
		}
		if f.trailer == nil {
			f.trailer = t
		} else if !hybrid[off] {
			f.revisions++
		}
		if p, ok := f.int(t.get("Prev")); ok {
			queue = append(queue, p)
		}
	}
	// A linearised file splits its first revision into two sections.
	if f.revisions > 0 && bytes.Contains(f.b[:min(len(f.b), 2048)], []byte("/Linearized")) {
		f.revisions--
	}
	for n, x := range f.xref {
		if x.off < 0 || n > maxObject {
			delete(f.xref, n)
		}
	}
	return f.trailer != nil
}

func (f *pdfFile) xrefStream(s *pdfStream) bool {
	data, err := f.decode(s)
	w, _ := s.dict.get("W").(pdfArr)
	if err != nil || len(w) != 3 {
		return false
	}
	f.packed = true
	var width [3]int
	total := 0
	for i := range w {
		width[i], _ = f.int(w[i])
		if width[i] < 0 || width[i] > 8 {
			return false
		}
		total += width[i]
	}
	index, _ := s.dict.get("Index").(pdfArr)
	if index == nil {
		index = pdfArr{pdfTok("0"), s.dict.get("Size")}
	}
	if total == 0 {
		return false
	}
	for i := 0; i+1 < len(index); i += 2 {
		start, ok1 := f.int(index[i])
		n, ok2 := f.int(index[i+1])
		if !ok1 || !ok2 {
			return false
		}
		for k := 0; k < n && len(data) >= total; k++ {
			f.spend(32)
			typ := 1
			if width[0] > 0 {
				typ = int(varint(data, width[0]))
			}
			a := int(varint(data[width[0]:], width[1]))
			b := int(varint(data[width[0]+width[1]:], width[2]))
			data = data[total:]
			if _, dup := f.xref[start+k]; dup {
				continue
			}
			switch typ {
			case 1:
				f.xref[start+k] = pdfLoc{off: a, gen: b}
			case 2:
				f.xref[start+k] = pdfLoc{off: b, stream: a}
			default:
				f.xref[start+k] = pdfLoc{off: -1}
			}
		}
	}
	return true
}

// rebuild indexes a damaged file by scanning for objects; later ones win.
func (f *pdfFile) rebuild() {
	b := f.b
	for pos := 0; ; {
		i := bytes.Index(b[pos:], []byte("obj"))
		if i < 0 {
			break
		}
		at := pos + i
		pos = at + 3
		if at >= 3 && string(b[at-3:at]) == "end" {
			continue
		}
		p := at
		back := func(ok func(byte) bool) int {
			n := 0
			for p > 0 && ok(b[p-1]) {
				p--
				n++
			}
			return n
		}
		digit := func(c byte) bool { return c >= '0' && c <= '9' }
		if back(pdfSpace) == 0 || back(digit) == 0 || back(pdfSpace) == 0 || back(digit) == 0 {
			continue
		}
		v, n := f.parseAt(p, -1)
		if n < 0 || n > maxObject || v == nil {
			continue
		}
		f.xref[n] = pdfLoc{off: p}
		if s, ok := v.(*pdfStream); ok {
			if len(s.data) > 0 {
				pos = max(pos, cap(b)-cap(s.data)+len(s.data))
			}
			switch s.dict.get("Type") {
			case pdfName("XRef"):
				f.trailer = s.dict
				f.packed = true
			case pdfName("ObjStm"):
				f.packed = true
			}
		}
	}
	for n, loc := range f.xref {
		if loc.stream != 0 {
			continue
		}
		if s, ok := f.object(n).(*pdfStream); ok && s.dict.get("Type") == pdfName("ObjStm") {
			_, nums := f.objects(n)
			for i, k := range nums {
				if _, dup := f.xref[k]; !dup {
					f.xref[k] = pdfLoc{off: i, stream: n}
				}
			}
		}
	}
	for pos := 0; ; {
		i := bytes.Index(b[pos:], []byte("trailer"))
		if i < 0 {
			break
		}
		pos += i + 7
		f.spend(64)
		if v, err := f.lex(b, pos).value(); err == nil {
			if d, ok := v.(*pdfDict); ok && d.get("Root") != nil {
				f.trailer = d
			}
		}
	}
}

func deflate(b []byte) []byte {
	var w bytes.Buffer
	z, _ := zlib.NewWriterLevel(&w, zlib.BestCompression)
	z.Write(b)
	z.Close()
	return w.Bytes()
}
