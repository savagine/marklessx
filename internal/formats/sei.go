package formats

import (
	"bytes"

	"github.com/savagine/marklessx/internal/core"
	"github.com/savagine/marklessx/internal/meta"
)

// samples lists where the samples of a track live in the file.
type samples struct {
	entry   string // sample entry type
	config  []byte // avcC or hvcC
	handler string
	sizes   []byte // stsz table
	fixed   uint32
	count   int
	stsc    []byte
	chunks  []byte
	wide    bool
}

func readSamples(trak []byte) (s samples) {
	var walk func(b []byte, depth int)
	walk = func(b []byte, depth int) {
		if depth > 8 {
			return
		}
		memBoxes(b, func(typ string, _, d []byte) {
			switch typ {
			case "trak", "mdia", "minf", "stbl":
				walk(d, depth+1)
			case "hdlr":
				if len(d) >= 12 && s.handler == "" {
					s.handler = string(d[8:12])
				}
			case "stsd":
				if len(d) < 16 {
					return
				}
				memBoxes(d[8:], func(t string, _, e []byte) {
					if s.entry != "" {
						return
					}
					s.entry = t
					if videoEntry[t] && len(e) > 78 {
						memBoxes(e[78:], func(k string, _, v []byte) {
							if k == "avcC" || k == "hvcC" {
								s.config = v
							}
						})
					}
				})
			case "stsz":
				if len(d) >= 12 {
					s.fixed, s.count, s.sizes = be.Uint32(d[4:]), int(be.Uint32(d[8:])), d[12:]
					if s.fixed == 0 {
						s.count = min(s.count, len(s.sizes)/4)
					}
				}
			case "stsc":
				if len(d) >= 8 {
					s.stsc = d[8:]
				}
			case "stco", "co64":
				if len(d) >= 8 {
					s.chunks, s.wide = d[8:], typ == "co64"
				}
			}
		})
	}
	walk(trak, 0)
	return s
}

// each calls fn with the position of every sample until fn returns false.
func (s *samples) each(fn func(off, n int64) bool) {
	width := 4
	if s.wide {
		width = 8
	}
	nchunks, idx, run := len(s.chunks)/width, 0, 0
	per := 0
	for c := 0; c < nchunks && idx < s.count; c++ {
		for run*12+12 <= len(s.stsc) && int(be.Uint32(s.stsc[run*12:])) <= c+1 {
			per = int(be.Uint32(s.stsc[run*12+4:]))
			run++
		}
		off := varint(s.chunks[c*width:], width)
		for k := 0; k < per && idx < s.count; k++ {
			n := int64(s.fixed)
			if n == 0 {
				n = int64(be.Uint32(s.sizes[4*idx:]))
			}
			if !fn(off, n) {
				return
			}
			off += n
			idx++
		}
	}
}

// telemetry names tracks that carry sensor data next to the video.
func telemetry(trak []byte) string {
	s := readSamples(trak)
	switch s.entry {
	case "gpmd", "camm", "mebx", "fdsc", "djmd", "dbgi", "rtmd":
		return s.entry
	}
	return ""
}

// blankTrack zeroes the samples of a track that is being removed.
func (w *bmff) blankTrack(trak []byte) (total int64) {
	s := readSamples(trak)
	s.each(func(off, n int64) bool {
		w.c.Spend(64)
		if off >= 0 && n > 0 && n <= w.src.Size()-off {
			w.media.Zero(off, n)
			total += n
		}
		return true
	})
	return total
}

// seiScan finds user-data messages inside H.264 and H.265 streams. They are
// overwritten byte for byte, so no sample changes size and decoded frames are
// identical.
type seiScan struct {
	c     *core.Ctx
	src   *core.Source
	media *core.Patches
	count int
	texts []string
}

// codec says how the NAL units of a track are framed; size 0 means the track
// is not H.264 or H.265.
type codec struct {
	hevc bool
	size int
}

func avcCodec(config []byte) (c codec) {
	if len(config) >= 7 {
		c.size = int(config[4]&3) + 1
	}
	return c
}

func hevcCodec(config []byte) (c codec) {
	if len(config) >= 23 {
		c = codec{true, int(config[21]&3) + 1}
	}
	return c
}

func (s *samples) codec() codec {
	switch s.entry {
	case "avc1", "avc3":
		return avcCodec(s.config)
	case "hvc1", "hev1", "dvh1", "dvhe":
		return hevcCodec(s.config)
	}
	return codec{}
}

// sample scans the length-prefixed NAL units in [off, off+n).
func (w *seiScan) sample(c codec, off, n int64) {
	w.c.Spend(64)
	size := int64(c.size)
	if size == 0 || off < 0 || n < size+2 || n > w.src.Size()-off {
		return
	}
	const window = 2048
	end := off + n
	buf, base := w.src.Upto(off, min(n, window)), off
	w.c.Spend(int64(len(buf)))
	for p := off; p+size+1 < end; {
		if p+size+2 > base+int64(len(buf)) {
			buf, base = w.src.Upto(p, min(end-p, window)), p
			w.c.Spend(int64(len(buf)))
		}
		at := p - base
		if at+size+2 > int64(len(buf)) {
			return
		}
		l := varint(buf[at:], c.size)
		if l <= 0 || l > end-p-size {
			return
		}
		if from := at + size; c.sei(buf[from]) && l < 1<<20 {
			var nal []byte
			if from+l <= int64(len(buf)) {
				nal = buf[from : from+l]
			} else {
				nal, _ = w.src.Read(p+size, l)
			}
			if r := w.clean(nal, c.hevc); r != nil {
				w.media.Set(p+size, r)
			}
		}
		p += size + l
	}
}

func (c codec) sei(h byte) bool {
	if c.hevc {
		t := h >> 1 & 63
		return t == 39 || t == 40
	}
	return h&31 == 6
}

// config blanks messages stored next to the parameter sets of an hvcC record
// and says whether it changed anything.
func (w *seiScan) config(b []byte) (changed bool) {
	if len(b) < 23 {
		return false
	}
	p := 23
	for range int(b[22]) {
		if p+3 > len(b) {
			return changed
		}
		num := int(be.Uint16(b[p+1:]))
		p += 3
		for range num {
			if p+2 > len(b) {
				return changed
			}
			n := int(be.Uint16(b[p:]))
			p += 2
			if n > len(b)-p {
				return changed
			}
			if nal := b[p : p+n]; n > 2 && (codec{hevc: true}).sei(nal[0]) {
				if r := w.clean(nal, true); r != nil {
					copy(nal, r)
					changed = true
				}
			}
			p += n
		}
	}
	return changed
}

// fragment scans the samples listed in a movie fragment at file offset off.
func (w *seiScan) fragment(moof []byte, off int64, tracks map[uint32]fragTrack) {
	memBoxes(moof, func(_ string, _, body []byte) {
		memBoxes(body, func(typ string, _, traf []byte) {
			if typ != "traf" {
				return
			}
			var tr fragTrack
			base, next := off, off
			memBoxes(traf, func(typ string, _, d []byte) {
				if len(d) < 8 {
					return
				}
				flags := be.Uint32(d) & 0xFFFFFF
				r := d[4:]
				word := func() uint32 {
					if len(r) < 4 {
						r = nil
						return 0
					}
					v := be.Uint32(r)
					r = r[4:]
					return v
				}
				switch typ {
				case "tfhd":
					tr = tracks[word()]
					if flags&1 != 0 {
						base = int64(word())<<32 | int64(word())
						next = base
					}
					for _, f := range []uint32{2, 8} {
						if flags&f != 0 {
							word()
						}
					}
					if flags&0x10 != 0 {
						tr.size = word()
					}
				case "trun":
					n := word()
					if flags&1 != 0 {
						next = base + int64(int32(word()))
					}
					if flags&4 != 0 {
						word()
					}
					for i := uint32(0); i < n; i++ {
						size := int64(tr.size)
						if flags&0x100 != 0 {
							word()
						}
						if flags&0x200 != 0 {
							size = int64(word())
						}
						for _, f := range []uint32{0x400, 0x800} {
							if flags&f != 0 {
								word()
							}
						}
						if size <= 0 || r == nil || next > w.src.Size() {
							return
						}
						w.sample(tr.codec, next, size)
						next += size
					}
				}
			})
		})
	})
}

type fragTrack struct {
	codec
	size uint32 // default sample size
}

// fragTracks maps track numbers to codecs and default sizes.
func fragTracks(moov []byte) map[uint32]fragTrack {
	out := map[uint32]fragTrack{}
	memBoxes(moov, func(_ string, _, body []byte) {
		memBoxes(body, func(typ string, whole, d []byte) {
			switch typ {
			case "trak":
				s := readSamples(whole)
				memBoxes(d, func(typ string, _, h []byte) {
					at := 12
					if len(h) > 0 && h[0] == 1 {
						at = 20
					}
					if typ == "tkhd" && len(h) >= at+4 {
						id := be.Uint32(h[at:])
						t := out[id]
						t.codec = s.codec()
						out[id] = t
					}
				})
			case "mvex":
				memBoxes(d, func(typ string, _, h []byte) {
					if typ == "trex" && len(h) >= 20 {
						t := out[be.Uint32(h[4:])]
						t.size = be.Uint32(h[16:])
						out[be.Uint32(h[4:])] = t
					}
				})
			}
		})
	})
	return out
}

// clean returns the NAL unit with user-data payloads overwritten, or nil.
func (w *seiScan) clean(nal []byte, hevc bool) []byte {
	head := 1
	if hevc {
		head = 2
	}
	// Remove emulation prevention, remembering where each byte came from.
	var rb []byte
	var pos []int
	zeros := 0
	for i := head; i < len(nal); i++ {
		if zeros >= 2 && nal[i] == 3 {
			zeros = 0
			continue
		}
		if nal[i] == 0 {
			zeros++
		} else {
			zeros = 0
		}
		rb, pos = append(rb, nal[i]), append(pos, i)
	}
	var out []byte
	for p := 0; p+2 < len(rb); {
		typ, n := 0, 0
		for p < len(rb) && rb[p] == 0xFF {
			typ += 255
			p++
		}
		if p >= len(rb) {
			break
		}
		typ += int(rb[p])
		p++
		for p < len(rb) && rb[p] == 0xFF {
			n += 255
			p++
		}
		if p >= len(rb) {
			break
		}
		n += int(rb[p])
		p++
		if n > len(rb)-p {
			break
		}
		if typ == 5 && n >= 16 {
			d := rb[p : p+n]
			if len(bytes.Trim(d, "\xff\x00")) > 0 {
				if out == nil {
					out = bytes.Clone(nal)
				}
				w.count++
				if len(w.texts) < 20 {
					t := core.Printable(meta.Latin(bytes.TrimRight(d[16:], "\x00\x80")), 200)
					known := false
					for _, x := range w.texts {
						known = known || x == t
					}
					if !known {
						w.texts = append(w.texts, t)
					}
				}
				for k := p; k < p+n; k++ {
					// Zeros that precede an emulation byte must survive, or the
					// message length would change.
					i := pos[k]
					if nal[i] == 0 && (i+1 < len(nal) && nal[i+1] == 3 && i > 0 && nal[i-1] == 0 ||
						i+2 < len(nal) && nal[i+1] == 0 && nal[i+2] == 3) {
						continue
					}
					out[i] = 0xFF
				}
			}
		}
		p += n
	}
	return out
}

func (w *seiScan) report() {
	for i, t := range w.texts {
		cl := meta.Classify("encoder", t)
		f := core.Finding{Rule: "meta.encoder", Where: "video stream", Detail: t}
		if cl.Rule == "ai.label" || cl.Rule == "ai.generator" || cl.Rule == "ai.prompt" {
			f.Rule, f.Tool = cl.Rule, cl.Tool
		}
		if i == 0 && w.count > 1 {
			f.Count = w.count
		}
		w.c.Add(f)
	}
}
