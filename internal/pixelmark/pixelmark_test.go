package pixelmark

import (
	"image"
	"math/rand/v2"
	"testing"
)

// embed writes a message the way the reference encoder does, working on the
// blue channel so that only chroma moves.
func embed(m *image.NRGBA, bits []byte) {
	w, h := m.Rect.Dx()/2, m.Rect.Dy()/2
	n := 0
	for by := 0; by < h/4; by++ {
		for bx := 0; bx < w/4; bx++ {
			// Neutral grey has U=128, so the approximation is 256 everywhere:
			// raise one coefficient to the centre of the wanted half-step.
			target := (7 + 0.25 + 0.5*float64(bits[n%len(bits)])) * 36
			n++
			d := (target - 256) / 2 / 0.492 / (1 - 0.114)
			for y := 0; y < 2; y++ {
				for x := 0; x < 2; x++ {
					p := m.PixOffset((bx*4+2)*2+x, (by*4+1)*2+y)
					m.Pix[p+2] = uint8(float64(m.Pix[p+2]) + d + 0.5)
				}
			}
		}
	}
}

func grey(noise bool) *image.NRGBA {
	r := rand.New(rand.NewPCG(1, 2))
	m := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	for i := 0; i < len(m.Pix); i += 4 {
		for k := range 3 {
			m.Pix[i+k] = 120
			if noise {
				m.Pix[i+k] = uint8(60 + r.IntN(120))
			}
		}
		m.Pix[i+3] = 255
	}
	return m
}

func TestDetect(t *testing.T) {
	for _, k := range marks {
		m := grey(false)
		embed(m, k.bits)
		found := false
		for _, x := range Detect(m) {
			found = found || x.Name == k.name
		}
		if !found {
			t.Errorf("%s not found: %+v", k.name, Detect(m))
		}
	}
	for _, noise := range []bool{false, true} {
		if x := Detect(grey(noise)); len(x) > 0 {
			t.Errorf("false positive: %+v", x)
		}
	}
}

func TestStealth(t *testing.T) {
	m := grey(true)
	msg := "stealth_pnginfo\x00\x00\x00\x38a cat; "
	for i := 0; i < len(msg)*8; i++ {
		p := m.PixOffset(i/512, i%512) + 3
		m.Pix[p] = m.Pix[p]&^1 | msg[i/8]>>(7-i%8)&1
	}
	if s, ok := Stealth(m); !ok || s != "a cat; " {
		t.Errorf("%q %v", s, ok)
	}
	if _, ok := Stealth(grey(true)); ok {
		t.Error("false positive")
	}
}
