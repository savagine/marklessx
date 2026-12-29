package formats

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/savagine/marklessx/internal/core"
)

func nest(typ string, n int) []byte {
	b := make([]byte, 0, 8*n)
	for i := n; i > 0; i-- {
		b = binary.BigEndian.AppendUint32(b, uint32(8*i))
		b = append(b, typ...)
	}
	return b
}

// TestHostile runs small files built to exhaust the stack, memory or time.
func TestHostile(t *testing.T) {
	const mb = 1 << 20
	rep := func(s string, size int) []byte { return bytes.Repeat([]byte(s), size/len(s)) }
	ftyp := []byte("\x00\x00\x00\x10ftypisom\x00\x00\x00\x00")

	var chain bytes.Buffer
	chain.WriteString("%PDF-1.4\n")
	n := 200000
	off := make([]int, n+1)
	for i := 1; i <= n; i++ {
		off[i] = chain.Len()
		fmt.Fprintf(&chain, "%d 0 obj<</Length %d 0 R>>stream\nx\nendstream endobj\n", i, i%n+1)
	}
	at := chain.Len()
	fmt.Fprintf(&chain, "xref\n0 %d\n0000000000 65535 f \n", n+1)
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&chain, "%010d 00000 n \n", off[i])
	}
	fmt.Fprintf(&chain, "trailer<</Root 1 0 R>>\nstartxref\n%d\n%%%%EOF", at)

	mkv := []byte("\x1a\x45\xdf\xa3\x80\x18\x53\x80\x67\x01\xff\xff\xff\xff\xff\xff\xff\x12\x54\xc3\x67")
	size := func(n int) []byte { b := binary.BigEndian.AppendUint64(nil, uint64(n)); b[0] = 1; return b }
	depth := 200000
	inner := make([]byte, 0, depth*10)
	for i := depth; i > 0; i-- {
		inner = append(append(inner, 0x67, 0xC8), size(10*i-10)...)
	}
	tag := append(append([]byte{0x73, 0x73}, size(len(inner))...), inner...)
	mkv = append(append(mkv, size(len(tag))...), tag...)

	big := func(v uint32) string { return string(binary.BigEndian.AppendUint32(nil, v)) }
	bx := func(typ string, parts ...string) string {
		s := strings.Join(parts, "")
		return big(uint32(8+len(s))) + typ + s
	}
	avcc := bx("avcC", "\x01\x64\x00\x1f\xff\xe1\x00")
	entry := bx("avc1", strings.Repeat("\x00", 78), avcc)
	stbl := bx("stbl", bx("stsd", big(0), big(1), entry), bx("stsz", big(0), big(1), big(0xFFFFFFFF)),
		bx("stsc", big(0), big(1), big(1), big(0xFFFFFFFF), big(1)), bx("stco", big(0), big(1), big(16)))
	samples := append(append([]byte{}, ftyp...), bx("moov", bx("trak", bx("mdia", bx("minf", stbl))))...)

	iloc := bx("iloc", big(0), "\x00\x00", "\xff\xff", strings.Repeat("\x00\x01\x00\x00\xff\xff", 65535))
	items := []byte("\x00\x00\x00\x10ftypheic\x00\x00\x00\x00" + bx("meta", big(0), bx("hdlr", big(0), big(0), "pict"), iloc))

	for name, b := range map[string][]byte{
		"nested boxes.mp4":  append(append([]byte{}, ftyp...), nest("moov", 4*mb/8)...),
		"nested meta.mp4":   append(append([]byte{}, ftyp...), nest("trak", 4*mb/8)...),
		"length chain.pdf":  chain.Bytes(),
		"nested tags.mkv":   mkv,
		"sample count.mp4":  samples,
		"item extents.heic": items,
		"metadata tags.svg": append([]byte("<svg>"), rep("<metadata>", 2*mb)...),
		"styles.html":       append([]byte("<html>"), rep("<style>x</style>", 2*mb)...),
		"scripts.html":      append([]byte("<html>"), rep("<script type=application/c2pa>", 2*mb)...),
		"open strings.pdf":  append([]byte("%PDF-1.4\n"), rep("1 0 obj(", 2*mb)...),
		"open hex.pdf":      append([]byte("%PDF-1.4\n"), rep("1 0 obj<", 2*mb)...),
		"comments.pdf":      append([]byte("%PDF-1.4\n"), rep("1 0 obj%", 2*mb)...),
		"no endstream.pdf":  append([]byte("%PDF-1.4\n"), rep("1 0 obj<<>>stream\n", 2*mb)...),
		"trailers.pdf":      append([]byte("%PDF-1.4\n"), rep("trailer(", 2*mb)...),
		"zero width.txt":    rep("a\u200b", 4*mb),
		"tag runs.txt":      rep("a\U000E0041", 4*mb),
		"look-alikes.txt":   append(rep("p\u0430ypal ", 2*mb), rep("plain latin text ", 4*mb)...),
		"armour.txt":        rep("-----BEGIN C2PA MANIFEST----- ", 2*mb),
		"citations.txt":     rep("\ue200cite", 2*mb),
		"brackets.txt":      rep("【1†", 2*mb),
		"entities.xml":      rep("&#x200b;", 2*mb),
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan time.Duration, 1)
			go func() {
				s := time.Now()
				_, plan, err := Process(core.FromBytes(b), name, core.Options{Strict: true})
				if err == nil {
					_, _ = plan.Bytes()
				}
				done <- time.Since(s)
			}()
			select {
			case d := <-done:
				if d > 3*time.Second {
					t.Errorf("%d KB took %v", len(b)>>10, d)
				}
			case <-time.After(20 * time.Second):
				t.Errorf("%d KB: still running after 20 s", len(b)>>10)
			}
		})
	}
}
