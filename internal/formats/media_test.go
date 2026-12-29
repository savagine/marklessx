package formats

import (
	"bytes"
	"crypto/sha256"
	"os"
	"testing"

	"github.com/savagine/marklessx/internal/core"
)

// sampleHashes fingerprints every sample that the tables of a file point to.
func sampleHashes(t *testing.T, b []byte) (out [][32]byte) {
	src := core.FromBytes(b)
	boxes, _ := fileBoxes(src)
	for _, x := range boxes {
		if x.typ != "moov" {
			continue
		}
		memBoxes(b[x.off+8:x.off+x.n], func(typ string, whole, _ []byte) {
			if typ != "trak" {
				return
			}
			s := readSamples(whole)
			s.each(func(off, n int64) bool {
				d, err := src.Read(off, n)
				if err != nil {
					t.Fatalf("sample outside the file: %v", err)
				}
				out = append(out, sha256.Sum256(d))
				return true
			})
		})
	}
	return out
}

// TestSampleOffsets proves that shrinking the header of a video keeps every
// chunk offset pointing at the same media bytes.
func TestSampleOffsets(t *testing.T) {
	for _, name := range []string{"front.mp4", "tail.mp4", "quicktime.mov", "hevc.mp4"} {
		in, err := os.ReadFile("../../testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		c := &core.Ctx{Src: core.FromBytes(in), Name: name, Rep: &core.Report{}}
		p, err := processBMFF(c)
		if err != nil {
			t.Fatal(name, err)
		}
		out, err := p.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		if len(out) >= len(in) {
			t.Errorf("%s: metadata was not cut", name)
		}
		a, b := sampleHashes(t, in), sampleHashes(t, out)
		if len(a) == 0 || len(a) != len(b) {
			t.Fatalf("%s: %d samples before, %d after", name, len(a), len(b))
		}
		diff := 0
		for i := range a {
			if a[i] != b[i] {
				diff++
			}
		}
		// Only the frame that carries the encoder message may differ.
		if diff > 1 {
			t.Errorf("%s: %d samples differ", name, diff)
		}
	}
}

func TestVoidElement(t *testing.T) {
	for _, n := range []int64{2, 3, 128, 129, 1000, 100000} {
		b := voidElement(n)
		e, ok := readEBML(core.FromBytes(b), 0, n)
		if !ok || e.id != mkVoid || e.data+e.n != n {
			t.Errorf("void of %d bytes parses as %+v", n, e)
		}
	}
}

func TestDetect(t *testing.T) {
	for _, c := range []struct{ data, name, want string }{
		{"\x89PNG\r\n\x1a\n", "x", "png"},
		{"\xff\xd8\xff\xe0", "x.png", "jpeg"}, // content beats the extension
		{"hello", "a.md", "text"},
		{"%PDF-1.7", "", "pdf"},
	} {
		data := append([]byte(c.data), bytes.Repeat([]byte{' '}, 32)...)
		f := Detect(core.FromBytes(data), c.name)
		if f == nil || f.Name != c.want {
			t.Errorf("%q %s: got %v, want %s", c.data, c.name, f, c.want)
		}
	}
}

// TestDashcam plants the GPS index that Novatek-based dash cameras write.
func TestDashcam(t *testing.T) {
	in, err := os.ReadFile("../../testdata/tail.mp4")
	if err != nil {
		t.Fatal(err)
	}
	boxes, _ := fileBoxes(core.FromBytes(in))
	m := boxes[len(boxes)-1]
	if m.typ != "moov" {
		t.Fatal("moov is not last")
	}
	// The record goes into its own free box, the index into moov.
	record := append(be.AppendUint32(nil, 64), "freeGPS "...)
	record = append(record, bytes.Repeat([]byte("N4026.46 "), 6)[:52]...)
	index := makeBox("gps ", be.AppendUint32(be.AppendUint32(make([]byte, 8), uint32(m.off)), 64))
	out := append(bytes.Clone(in[:m.off]), record...)
	out = be.AppendUint32(out, uint32(m.n)+uint32(len(index)))
	out = append(append(append(out, "moov"...), in[m.off+8:]...), index...)
	c := &core.Ctx{Src: core.FromBytes(out), Name: "a.mp4", Rep: &core.Report{}}
	p, err := processBMFF(c)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := p.Bytes()
	if bytes.Contains(b, []byte("4026.46")) || bytes.Contains(b, []byte("gps ")) {
		t.Error("the route survived")
	}
	if x, y := sampleHashes(t, in), sampleHashes(t, b); len(x) != len(y) {
		t.Error("samples were lost")
	}
}
