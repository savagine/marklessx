// Package c2pa reads and cryptographically checks C2PA manifest stores
// (Content Credentials) without external tools: JUMBF boxes, CBOR claims and
// COSE signatures, as described in the C2PA Technical Specification 2.4.
package c2pa

import (
	"encoding/binary"
	"math"

	"github.com/savagine/marklessx/internal/core"
)

const maxDepth = 64

type tagged struct {
	num uint64
	val any
}

type cborReader struct {
	b     []byte
	pos   int
	items int
}

// decodeCBOR decodes one item. Maps become map[any]any keyed by string or
// int64; byte strings alias the input.
func decodeCBOR(b []byte) (any, error) {
	r := &cborReader{b: b}
	return r.item(0)
}

var errBreak = core.Malformed("unexpected CBOR break")

func (r *cborReader) take(n uint64) ([]byte, error) {
	if n > uint64(len(r.b)-r.pos) {
		return nil, core.Malformed("CBOR item is truncated")
	}
	out := r.b[r.pos : r.pos+int(n)]
	r.pos += int(n)
	return out, nil
}

func (r *cborReader) head() (major byte, info byte, arg uint64, err error) {
	b, err := r.take(1)
	if err != nil {
		return 0, 0, 0, err
	}
	major, info = b[0]>>5, b[0]&31
	switch {
	case info < 24:
		return major, info, uint64(info), nil
	case info <= 27:
		b, err = r.take(1 << (info - 24))
		if err != nil {
			return
		}
		for _, x := range b {
			arg = arg<<8 | uint64(x)
		}
		return
	case info == 31:
		return
	}
	return 0, 0, 0, core.Malformed("reserved CBOR length")
}

func (r *cborReader) item(depth int) (any, error) {
	if depth > maxDepth {
		return nil, core.Malformed("CBOR nesting is too deep")
	}
	if r.items++; r.items > 1<<20 {
		return nil, core.Malformed("too many CBOR items")
	}
	major, info, arg, err := r.head()
	if err != nil {
		return nil, err
	}
	switch major {
	case 0:
		if arg > math.MaxInt64 {
			return arg, nil
		}
		return int64(arg), nil
	case 1:
		if arg > math.MaxInt64 {
			return nil, core.Malformed("CBOR integer overflow")
		}
		return -1 - int64(arg), nil
	case 2, 3:
		var data []byte
		if info == 31 {
			for {
				if r.pos < len(r.b) && r.b[r.pos] == 0xff {
					r.pos++
					break
				}
				m, i, n, err := r.head()
				if err != nil {
					return nil, err
				}
				if m != major || i == 31 {
					return nil, core.Malformed("bad CBOR string chunk")
				}
				p, err := r.take(n)
				if err != nil {
					return nil, err
				}
				data = append(data, p...)
			}
		} else if data, err = r.take(arg); err != nil {
			return nil, err
		}
		if major == 3 {
			return string(data), nil
		}
		return data, nil
	case 4:
		var out []any
		for i := uint64(0); info == 31 || i < arg; i++ {
			v, err := r.item(depth + 1)
			if err == errBreak && info == 31 {
				break
			}
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case 5:
		out := map[any]any{}
		for i := uint64(0); info == 31 || i < arg; i++ {
			k, err := r.item(depth + 1)
			if err == errBreak && info == 31 {
				break
			}
			if err != nil {
				return nil, err
			}
			v, err := r.item(depth + 1)
			if err != nil {
				return nil, err
			}
			switch k.(type) {
			case string, int64:
				out[k] = v
			}
		}
		return out, nil
	case 6:
		v, err := r.item(depth + 1)
		if err != nil {
			return nil, err
		}
		return tagged{arg, v}, nil
	}
	switch info {
	case 20:
		return false, nil
	case 21:
		return true, nil
	case 22, 23:
		return nil, nil
	case 25:
		return half(uint16(arg)), nil
	case 26:
		return float64(math.Float32frombits(uint32(arg))), nil
	case 27:
		return math.Float64frombits(arg), nil
	case 31:
		return nil, errBreak
	}
	return int64(arg), nil
}

func half(h uint16) float64 {
	exp, man := int(h>>10&31), float64(h&1023)
	var v float64
	switch exp {
	case 0:
		v = math.Ldexp(man, -24)
	case 31:
		v = math.Inf(1)
		if man != 0 {
			v = math.NaN()
		}
	default:
		v = math.Ldexp(man+1024, exp-25)
	}
	if h&0x8000 != 0 {
		return -v
	}
	return v
}

func untag(v any) any {
	for {
		t, ok := v.(tagged)
		if !ok {
			return v
		}
		v = t.val
	}
}

func get(v any, key any) any {
	m, _ := untag(v).(map[any]any)
	return untag(m[key])
}

func str(v any, key any) string {
	s, _ := get(v, key).(string)
	return s
}

func list(v any, key any) []any {
	l, _ := get(v, key).([]any)
	return l
}

// cborBytes encodes a byte or text string header followed by its content.
func cborBytes(major byte, b []byte) []byte {
	n := uint64(len(b))
	var h []byte
	switch {
	case n < 24:
		h = []byte{major<<5 | byte(n)}
	case n < 1<<8:
		h = []byte{major<<5 | 24, byte(n)}
	case n < 1<<16:
		h = binary.BigEndian.AppendUint16([]byte{major<<5 | 25}, uint16(n))
	default:
		h = binary.BigEndian.AppendUint32([]byte{major<<5 | 26}, uint32(n))
	}
	return append(h, b...)
}
