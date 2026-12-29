package core

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// TestPatches compares overlapping overwrites with a naive implementation.
func TestPatches(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 3000 {
		in := make([]byte, 1+r.IntN(40))
		for i := range in {
			in[i] = byte(1 + r.IntN(200))
		}
		want := bytes.Clone(in)
		var p Patches
		for range r.IntN(12) {
			off := r.IntN(len(in))
			n := 1 + r.IntN(len(in)-off)
			if r.IntN(2) == 0 {
				p.Zero(int64(off), int64(n))
				clear(want[off : off+n])
			} else {
				b := make([]byte, n)
				for i := range b {
					b[i] = byte(r.IntN(256))
				}
				p.Set(int64(off), b)
				copy(want[off:], b)
			}
		}
		plan, err := p.Plan(FromBytes(in))
		if err != nil {
			t.Fatal(err)
		}
		got, _ := plan.Bytes()
		if !bytes.Equal(got, want) {
			t.Fatalf("got %x, want %x", got, want)
		}
		if plan.Changed() == bytes.Equal(in, want) {
			t.Fatal("Changed is wrong")
		}
		view := make([]byte, len(want))
		if _, err := plan.ReaderAt().ReadAt(view, 0); err != nil || !bytes.Equal(view, want) {
			t.Fatalf("random access differs: %v", err)
		}
	}
}
