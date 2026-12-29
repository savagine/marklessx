// Package pixelmark recognises watermarks embedded in pixels by open-source
// tools whose scheme and message are public. It only reads them.
//
// It cannot see SynthID or other proprietary marks: those need the vendor's
// detector.
package pixelmark

import (
	"bytes"
	"compress/gzip"
	"image"
	"image/draw"
	_ "image/gif" // decoders for the supported inputs
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"strconv"
)

// Mark is a recognised watermark.
type Mark struct {
	Name  string
	Tool  string
	Match float64 // share of message bits that agree
}

type known struct {
	name, tool string
	bits       []byte
}

// bits renders a constant the way the reference code does: bin(x)[2:], which
// drops leading zeros.
func bits(v uint64) []byte {
	s := strconv.FormatUint(v, 2)
	out := make([]byte, len(s))
	for i := range s {
		out[i] = s[i] - '0'
	}
	return out
}

func ascii(s string) []byte {
	var out []byte
	for i := 0; i < len(s); i++ {
		for b := 7; b >= 0; b-- {
			out = append(out, s[i]>>b&1)
		}
	}
	return out
}

var marks = []known{
	{"SDXL invisible-watermark", "Stable Diffusion", bits(0b101100111110110010010000011110111011000110011110)},
	{"FLUX invisible-watermark", "FLUX (Black Forest Labs)", bits(0b001010101111111010000111100111001111010100101110)},
	{"Stable Diffusion 1.x invisible-watermark", "Stable Diffusion", ascii("StableDiffusionV1")},
	{"Stable Diffusion 2.x invisible-watermark", "Stable Diffusion", ascii("SDV2")},
}

const maxPixels = 100 << 20

// Decode reads PNG, JPEG or GIF pixels, refusing implausibly large images.
func Decode(b []byte) (*image.NRGBA, bool) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPixels/cfg.Height {
		return nil, false
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, false
	}
	if n, ok := m.(*image.NRGBA); ok {
		return n, true
	}
	out := image.NewNRGBA(image.Rect(0, 0, cfg.Width, cfg.Height))
	draw.Draw(out, out.Bounds(), m, m.Bounds().Min, draw.Src)
	return out, true
}

// Detect looks for the DWT-DCT marks written by the invisible-watermark
// library, the default in the Stable Diffusion and FLUX reference code.
func Detect(m *image.NRGBA) []Mark {
	w, h := m.Rect.Dx()/4*4, m.Rect.Dy()/4*4
	if w*h < 256*256 {
		return nil
	}
	votes := blockBits(m, w, h)
	var out []Mark
	for _, k := range marks {
		n := len(k.bits)
		sum, cnt := make([]int, n), make([]int, n)
		for i, v := range votes {
			sum[i%n] += int(v)
			cnt[i%n]++
		}
		if cnt[n-1] < 8 {
			continue
		}
		agree := 0
		for i, b := range k.bits {
			// The reference decoder thresholds the mean at 127/255.
			got := byte(0)
			if float64(sum[i])/float64(cnt[i])*255 > 127 {
				got = 1
			}
			if got == b {
				agree++
			}
		}
		// Demand a chance match below about one in a hundred million.
		if tail(n, agree) < 1e-8 {
			out = append(out, Mark{k.name, k.tool, float64(agree) / float64(n)})
		}
	}
	return out
}

// tail is the probability of at least k agreements out of n fair coin flips.
func tail(n, k int) float64 {
	p := 0.0
	for i := k; i <= n; i++ {
		a, _ := math.Lgamma(float64(n + 1))
		b, _ := math.Lgamma(float64(i + 1))
		c, _ := math.Lgamma(float64(n - i + 1))
		p += math.Exp(a - b - c - float64(n)*math.Ln2)
	}
	return p
}

// blockBits reads one bit per 8x8 pixel block from the U channel: a Haar
// approximation followed by the largest coefficient of each 4x4 block.
func blockBits(m *image.NRGBA, w, h int) []byte {
	const scale = 36
	hw, hh := w/2, h/2
	ll := make([]float32, hw*hh)
	u := func(x, y int) float32 {
		p := m.Pix[y*m.Stride+x*4:]
		r, g, b := float64(p[0]), float64(p[1]), float64(p[2])
		luma := math.RoundToEven(0.299*r + 0.587*g + 0.114*b)
		return float32(max(0, min(255, math.RoundToEven(0.492*(b-luma)+128))))
	}
	for y := 0; y < hh; y++ {
		for x := 0; x < hw; x++ {
			ll[y*hw+x] = (u(2*x, 2*y) + u(2*x+1, 2*y) + u(2*x, 2*y+1) + u(2*x+1, 2*y+1)) / 2
		}
	}
	out := make([]byte, 0, hw/4*(hh/4))
	for by := 0; by < hh/4; by++ {
		for bx := 0; bx < hw/4; bx++ {
			best, first := float32(-1), true
			for i := 0; i < 16; i++ {
				if first {
					first = false
					continue
				}
				v := ll[(by*4+i/4)*hw+bx*4+i%4]
				if v < 0 {
					v = -v
				}
				if v > best {
					best = v
				}
			}
			bit := byte(0)
			if math.Mod(float64(best), scale) > 0.5*scale {
				bit = 1
			}
			out = append(out, bit)
		}
	}
	return out
}

// Stealth reads the "stealth pnginfo" text that NovelAI and several Stable
// Diffusion extensions hide in the lowest bit of the alpha or colour channels.
func Stealth(m *image.NRGBA) (text string, ok bool) {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	read := func(rgb bool, from, n int) []byte {
		total := w * h
		per := 1
		if rgb {
			per = 3
		}
		if n < 0 || (from+n)*8 > total*per {
			return nil
		}
		out := make([]byte, n)
		for i := range out {
			for b := 0; b < 8; b++ {
				k := (from+i)*8 + b
				px, ch := k/per, 3
				if rgb {
					ch = k % 3
				}
				x, y := px/h, px%h // stored column by column
				out[i] = out[i]<<1 | m.Pix[y*m.Stride+x*4+ch]&1
			}
		}
		return out
	}
	for _, v := range []struct {
		sig  string
		rgb  bool
		pack bool
	}{{"stealth_pnginfo", false, false}, {"stealth_pngcomp", false, true}, {"stealth_rgbinfo", true, false}, {"stealth_rgbcomp", true, true}} {
		n := len(v.sig)
		if string(read(v.rgb, 0, n)) != v.sig {
			continue
		}
		l := read(v.rgb, n, 4)
		if l == nil {
			return "", true
		}
		size := (int(l[0])<<24 | int(l[1])<<16 | int(l[2])<<8 | int(l[3])) / 8
		data := read(v.rgb, n+4, size)
		if v.pack {
			if z, err := gzip.NewReader(bytes.NewReader(data)); err == nil {
				data, _ = io.ReadAll(io.LimitReader(z, 1<<20))
			}
		}
		return string(data), true
	}
	return "", false
}
