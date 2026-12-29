// Package core holds the types every format handler shares: the byte source,
// the edit plan, findings, options and reports.
package core

import (
	"bytes"
	"container/heap"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
)

// ErrMalformed is wrapped by every error caused by a damaged or hostile file.
var ErrMalformed = errors.New("malformed file")

// ErrTooLarge is returned when a block would exceed the in-memory limits.
var ErrTooLarge = errors.New("block too large to process in memory")

// ErrUnsupported is returned for formats or variants that cannot be handled.
var ErrUnsupported = errors.New("unsupported format")

// Malformed builds an error that wraps ErrMalformed.
func Malformed(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrMalformed, fmt.Sprintf(format, a...))
}

const (
	// MaxBlock caps a single metadata block read from a file-backed source.
	MaxBlock = 256 << 20
	// MaxWhole caps files that a handler must hold in memory at once.
	MaxWhole = 1 << 30
)

// Source is random access to the input. Byte-backed sources are zero-copy;
// file-backed ones read only the ranges a handler asks for, so a multi-gigabyte
// video costs a few kilobytes of memory.
type Source struct {
	data []byte
	r    io.ReaderAt
	size int64
}

// FromBytes wraps an in-memory buffer. The buffer must not be modified.
func FromBytes(b []byte) *Source { return &Source{data: b, size: int64(len(b))} }

// FromReaderAt wraps a file or any other random-access reader.
func FromReaderAt(r io.ReaderAt, size int64) *Source { return &Source{r: r, size: size} }

// Size is the total length in bytes.
func (s *Source) Size() int64 { return s.size }

// Read returns n bytes at off. The result may alias the source: treat it as
// read-only.
func (s *Source) Read(off, n int64) ([]byte, error) {
	if off < 0 || n < 0 || off > s.size || n > s.size-off {
		return nil, Malformed("range %d+%d is outside the file (%d bytes)", off, n, s.size)
	}
	if s.r == nil {
		return s.data[off : off+n : off+n], nil
	}
	if n > MaxBlock {
		return nil, ErrTooLarge
	}
	return s.readFile(off, n)
}

func (s *Source) readFile(off, n int64) ([]byte, error) {
	b := make([]byte, n)
	m, err := s.r.ReadAt(b, off)
	if int64(m) == n {
		return b, nil
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return nil, err
}

// Upto returns at most n bytes at off, fewer at the end of the file.
func (s *Source) Upto(off, n int64) []byte {
	if off < 0 || off >= s.size {
		return nil
	}
	b, err := s.Read(off, min(n, s.size-off))
	if err != nil {
		return nil
	}
	return b
}

// Zeroed reports whether the range holds nothing but zeros.
func (s *Source) Zeroed(off, n int64) bool {
	for n > 0 {
		b := s.Upto(off, min(n, 256<<10))
		if len(b) == 0 {
			return true
		}
		if len(bytes.Trim(b, "\x00")) > 0 {
			return false
		}
		off, n = off+int64(len(b)), n-int64(len(b))
	}
	return true
}

// All returns the whole file.
func (s *Source) All() ([]byte, error) {
	if s.r == nil {
		return s.data, nil
	}
	if s.size > MaxWhole {
		return nil, ErrTooLarge
	}
	return s.readFile(0, s.size)
}

// Reader returns a sequential reader over the whole source.
func (s *Source) Reader() io.Reader { return io.NewSectionReader(s, 0, s.size) }

// ReadAt implements io.ReaderAt.
func (s *Source) ReadAt(p []byte, off int64) (int, error) {
	if s.r != nil {
		return s.r.ReadAt(p, off)
	}
	if off < 0 || off >= s.size {
		return 0, io.EOF
	}
	n := copy(p, s.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

type span struct {
	off int64  // source offset when kind is copy
	n   int64  // length
	lit []byte // literal bytes, nil otherwise
	typ uint8  // 0 copy, 1 literal, 2 zeros
}

// Plan describes an output file as ranges copied from the source plus literal
// bytes. Cleaning never re-encodes media: whatever is not explicitly replaced
// is copied verbatim.
type Plan struct {
	src   *Source
	spans []span
	size  int64
}

// NewPlan starts an empty plan over src.
func NewPlan(src *Source) *Plan { return &Plan{src: src} }

// Identity is the plan that reproduces the source unchanged.
func Identity(src *Source) *Plan {
	p := NewPlan(src)
	p.Copy(0, src.size)
	return p
}

// Copy appends n source bytes starting at off.
func (p *Plan) Copy(off, n int64) {
	if n <= 0 {
		return
	}
	p.size += n
	if k := len(p.spans); k > 0 {
		if l := &p.spans[k-1]; l.typ == 0 && l.off+l.n == off {
			l.n += n
			return
		}
	}
	p.spans = append(p.spans, span{off: off, n: n})
}

// Put appends literal bytes. The slice is retained, so it can still be patched
// by the caller until the plan is written.
func (p *Plan) Put(b []byte) {
	if len(b) == 0 {
		return
	}
	p.size += int64(len(b))
	p.spans = append(p.spans, span{n: int64(len(b)), lit: b, typ: 1})
}

// Zero appends n zero bytes.
func (p *Plan) Zero(n int64) {
	if n <= 0 {
		return
	}
	p.size += n
	p.spans = append(p.spans, span{n: n, typ: 2})
}

// Size is the length of the output so far.
func (p *Plan) Size() int64 { return p.size }

// Changed reports whether the output can differ from the source.
func (p *Plan) Changed() bool {
	if p.Size() != p.src.size {
		return true
	}
	pos := int64(0)
	for _, s := range p.spans {
		switch s.typ {
		case 0:
			if s.off != pos {
				return true
			}
		default:
			for at := int64(0); at < s.n; { // a literal may repeat what was there
				b := p.src.Upto(pos+at, min(s.n-at, 1<<16))
				if len(b) == 0 {
					return true
				}
				if s.typ == 1 && !bytes.Equal(b, s.lit[at:at+int64(len(b))]) || s.typ != 1 && len(bytes.Trim(b, "\x00")) > 0 {
					return true
				}
				at += int64(len(b))
			}
		}
		pos += s.n
	}
	return false
}

// MapOffset translates a source offset to its position in the output. It
// reports false when that byte was dropped or replaced.
func (p *Plan) MapOffset(old int64) (int64, bool) {
	var pos int64
	for _, s := range p.spans {
		if s.typ == 0 && old >= s.off && old < s.off+s.n {
			return pos + old - s.off, true
		}
		pos += s.n
	}
	return 0, false
}

// Mapper returns a fast offset translator for many lookups.
func (p *Plan) Mapper() func(int64) (int64, bool) {
	type seg struct{ off, n, pos int64 }
	var segs []seg
	var pos int64
	for _, s := range p.spans {
		if s.typ == 0 {
			segs = append(segs, seg{s.off, s.n, pos})
		}
		pos += s.n
	}
	sort.SliceStable(segs, func(i, j int) bool { return segs[i].off < segs[j].off })
	return func(old int64) (int64, bool) {
		i := sort.Search(len(segs), func(i int) bool { return segs[i].off+segs[i].n > old })
		if i == len(segs) || old < segs[i].off {
			return 0, false
		}
		return segs[i].pos + old - segs[i].off, true
	}
}

var zeros [32 << 10]byte

// WriteTo streams the output.
func (p *Plan) WriteTo(w io.Writer) (int64, error) {
	var total int64
	for _, s := range p.spans {
		var n int64
		var err error
		switch s.typ {
		case 0:
			if p.src.r == nil {
				var m int
				m, err = w.Write(p.src.data[s.off : s.off+s.n])
				n = int64(m)
			} else {
				n, err = io.Copy(w, io.NewSectionReader(p.src.r, s.off, s.n))
				if err == nil && n != s.n {
					err = io.ErrUnexpectedEOF
				}
			}
		case 1:
			var m int
			m, err = w.Write(s.lit)
			n = int64(m)
		case 2:
			for left := s.n; left > 0 && err == nil; {
				var m int
				m, err = w.Write(zeros[:min(left, int64(len(zeros)))])
				left -= int64(m)
				n += int64(m)
			}
		}
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

type sliceWriter struct{ b []byte }

func (w *sliceWriter) Write(p []byte) (int, error) { w.b = append(w.b, p...); return len(p), nil }

// Bytes renders the output in memory.
func (p *Plan) Bytes() ([]byte, error) {
	if !p.Changed() {
		return p.src.All()
	}
	if p.size > MaxWhole || p.size > math.MaxInt32 {
		return nil, ErrTooLarge
	}
	w := sliceWriter{b: make([]byte, 0, p.size)}
	_, err := p.WriteTo(&w)
	return w.b, err
}

// Patches collects same-size overwrites for formats whose internal offsets make
// it safer to blank data than to splice it out.
type Patches struct {
	list []patch
}

type patch struct {
	off  int64
	n    int64
	data []byte // nil means zeros
}

// Set overwrites the bytes at off.
func (p *Patches) Set(off int64, b []byte) {
	p.list = append(p.list, patch{off, int64(len(b)), b})
}

// Zero blanks n bytes at off.
func (p *Patches) Zero(off, n int64) {
	if n > 0 {
		p.list = append(p.list, patch{off: off, n: n})
	}
}

// Len is the number of overwrites collected.
func (p *Patches) Len() int { return len(p.list) }

// Plan applies the overwrites. Where two overlap, the later call wins.
func (p *Patches) Plan(src *Source) (*Plan, error) {
	for _, q := range p.list {
		if q.off < 0 || q.n > src.size-q.off {
			return nil, Malformed("overwrite outside the file")
		}
	}
	list := append([]patch(nil), p.list...)
	sort.SliceStable(list, func(i, j int) bool { return list[i].off < list[j].off })
	for i := 1; i < len(list); i++ {
		if list[i].off < list[i-1].off+list[i-1].n {
			list = p.flatten()
			break
		}
	}
	out := NewPlan(src)
	var pos int64
	for _, e := range list {
		out.Copy(pos, e.off-pos)
		if e.data == nil {
			out.Zero(e.n)
		} else {
			out.Put(e.data)
		}
		pos = e.off + e.n
	}
	out.Copy(pos, src.size-pos)
	return out, nil
}

// flatten resolves overlaps with a sweep over all patch edges; at every point
// the patch added last wins.
func (p *Patches) flatten() []patch {
	order := make([]int, len(p.list)) // patch numbers by start
	edges := make([]int64, 0, 2*len(p.list))
	for i, q := range p.list {
		order[i] = i
		edges = append(edges, q.off, q.off+q.n)
	}
	sort.SliceStable(order, func(a, b int) bool { return p.list[order[a]].off < p.list[order[b]].off })
	slices.Sort(edges)
	edges = slices.Compact(edges)
	var out []patch
	var live intHeap
	last := -1
	for k := 0; k+1 < len(edges); k++ {
		lo, hi := edges[k], edges[k+1]
		for len(order) > 0 && p.list[order[0]].off <= lo {
			heap.Push(&live, order[0])
			order = order[1:]
		}
		for len(live) > 0 && p.list[live[0]].off+p.list[live[0]].n <= lo {
			heap.Pop(&live)
		}
		if len(live) == 0 {
			last = -1
			continue
		}
		q := p.list[live[0]]
		if live[0] == last {
			e := &out[len(out)-1]
			e.n += hi - lo
			if q.data != nil {
				e.data = q.data[e.off-q.off : hi-q.off]
			}
			continue
		}
		last = live[0]
		e := patch{off: lo, n: hi - lo}
		if q.data != nil {
			e.data = q.data[lo-q.off : hi-q.off]
		}
		out = append(out, e)
	}
	return out
}

// intHeap keeps the largest number first.
type intHeap []int

func (h intHeap) Len() int           { return len(h) }
func (h intHeap) Less(i, j int) bool { return h[i] > h[j] }
func (h intHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *intHeap) Push(x any)        { *h = append(*h, x.(int)) }
func (h *intHeap) Pop() any {
	x := (*h)[len(*h)-1]
	*h = (*h)[:len(*h)-1]
	return x
}

// Append adds every range of q, which must share the same source.
func (p *Plan) Append(q *Plan) {
	for _, s := range q.spans {
		switch s.typ {
		case 0:
			p.Copy(s.off, s.n)
		case 1:
			p.Put(s.lit)
		case 2:
			p.Zero(s.n)
		}
	}
}

// Without returns the plan minus the given source ranges, which must be sorted
// and lie inside copied data.
func (p *Plan) Without(ranges func(yield func(off, n int64))) *Plan {
	type rng struct{ off, end int64 }
	var cut []rng
	ranges(func(off, n int64) { cut = append(cut, rng{off, off + n}) })
	out := NewPlan(p.src)
	for _, s := range p.spans {
		if s.typ != 0 {
			q := Plan{src: p.src, spans: []span{s}}
			out.Append(&q)
			continue
		}
		pos, end := s.off, s.off+s.n
		i := sort.Search(len(cut), func(i int) bool { return cut[i].end > pos })
		for ; i < len(cut) && cut[i].off < end; i++ {
			out.Copy(pos, cut[i].off-pos)
			pos = cut[i].end
		}
		out.Copy(pos, end-pos)
	}
	return out
}

// ReaderAt gives random access to the output without materialising it.
func (p *Plan) ReaderAt() io.ReaderAt {
	starts := make([]int64, len(p.spans))
	var pos int64
	for i, s := range p.spans {
		starts[i] = pos
		pos += s.n
	}
	return &planReader{p, starts}
}

type planReader struct {
	p      *Plan
	starts []int64
}

func (r *planReader) ReadAt(b []byte, off int64) (int, error) {
	if off < 0 || off >= r.p.size {
		return 0, io.EOF
	}
	i := sort.Search(len(r.starts), func(i int) bool { return r.starts[i] > off }) - 1
	n := 0
	for ; n < len(b) && i < len(r.p.spans); i++ {
		s := r.p.spans[i]
		at := off + int64(n) - r.starts[i]
		m := int(min(int64(len(b)-n), s.n-at))
		dst := b[n : n+m]
		switch s.typ {
		case 0:
			if k, err := r.p.src.ReadAt(dst, s.off+at); k < m {
				return n + k, err
			}
		case 1:
			copy(dst, s.lit[at:])
		case 2:
			clear(dst)
		}
		n += m
	}
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

// Output exposes the cleaned file as a source, so it can be inspected again
// before anything is written.
func (p *Plan) Output() *Source { return FromReaderAt(p.ReaderAt(), p.size) }

// Join appends the overwrites of q, which take precedence.
func (p *Patches) Join(q *Patches) { p.list = append(p.list, q.list...) }

// Range returns the part of a same-size plan that covers source bytes
// [off, off+n).
func (p *Plan) Range(off, n int64) *Plan {
	out := NewPlan(p.src)
	var pos int64
	for _, s := range p.spans {
		lo, hi := max(off, pos), min(off+n, pos+s.n)
		if lo < hi {
			switch s.typ {
			case 0:
				out.Copy(s.off+lo-pos, hi-lo)
			case 1:
				out.Put(s.lit[lo-pos : hi-pos])
			case 2:
				out.Zero(hi - lo)
			}
		}
		if pos += s.n; pos >= off+n {
			break
		}
	}
	return out
}
