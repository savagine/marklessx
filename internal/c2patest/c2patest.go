// Package c2patest builds signed C2PA manifests for the tests.
package c2patest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"hash/crc32"
	"math/big"
	"time"
)

// M is an ordered CBOR map: key, value, key, value…
type M []any

func head(major byte, n uint64) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 1<<8:
		return []byte{major<<5 | 24, byte(n)}
	case n < 1<<16:
		return binary.BigEndian.AppendUint16([]byte{major<<5 | 25}, uint16(n))
	}
	return binary.BigEndian.AppendUint32([]byte{major<<5 | 26}, uint32(n))
}

// CBOR encodes the few types a manifest needs.
func CBOR(v any) []byte {
	switch x := v.(type) {
	case int:
		if x < 0 {
			return head(1, uint64(-1-x))
		}
		return head(0, uint64(x))
	case string:
		return append(head(3, uint64(len(x))), x...)
	case []byte:
		return append(head(2, uint64(len(x))), x...)
	case []any:
		out := head(4, uint64(len(x)))
		for _, e := range x {
			out = append(out, CBOR(e)...)
		}
		return out
	case M:
		out := head(5, uint64(len(x)/2))
		for _, e := range x {
			out = append(out, CBOR(e)...)
		}
		return out
	case nil:
		return []byte{0xF6}
	}
	panic("unsupported type")
}

func box(typ string, parts ...[]byte) []byte {
	b := bytes.Join(parts, nil)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(8+len(b))), typ...), b...)
}

func super(kind, label string, parts ...[]byte) []byte {
	uuid := append([]byte(kind), 0, 0x11, 0, 0x10, 0x80, 0, 0, 0xAA, 0, 0x38, 0x9B, 0x71)
	desc := box("jumd", uuid, []byte{3}, append([]byte(label), 0))
	return box("jumb", append([][]byte{desc}, parts...)...)
}

// Store returns a manifest store signed with a fresh self-signed certificate.
// It declares AI-generated content and binds to content, the SHA-256 of the
// file without the bytes [start, start+length).
func Store(content [32]byte, start, length int) []byte {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Signer", Organization: []string{"Example"}}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	cert, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	actions := super("cbor", "c2pa.actions.v2", box("cbor", CBOR(M{"actions", []any{M{
		"action", "c2pa.created", "softwareAgent", M{"name", "Test Generator"},
		"digitalSourceType", "http://cv.iptc.org/newscodes/digitalsourcetype/trainedAlgorithmicMedia"}}})))
	binding := super("cbor", "c2pa.hash.data", box("cbor", CBOR(M{"exclusions", []any{M{"start", start, "length", length}}, "alg", "sha256", "hash", content[:], "pad", []byte{}})))
	ref := func(label string, b []byte) M {
		h := sha256.Sum256(b[8:])
		return M{"url", "self#jumbf=c2pa.assertions/" + label, "hash", h[:]}
	}
	claim := CBOR(M{"instanceID", "xmp:iid:1", "claim_generator_info", M{"name", "Test Generator"}, "signature", "self#jumbf=/c2pa/urn:c2pa:test/c2pa.signature",
		"created_assertions", []any{ref("c2pa.actions.v2", actions), ref("c2pa.hash.data", binding)}, "alg", "sha256"})
	protected := CBOR(M{1, -7, 33, cert})
	sum := sha256.Sum256(CBOR([]any{"Signature1", protected, []byte{}, claim}))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		panic(err)
	}
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	return super("c2pa", "c2pa", super("c2ma", "urn:c2pa:test",
		super("c2as", "c2pa.assertions", actions, binding),
		super("c2cl", "c2pa.claim.v2", box("cbor", claim)),
		super("c2cs", "c2pa.signature", box("cbor", append([]byte{0xD2}, CBOR([]any{protected, M{}, nil, sig})...)))))
}

// PNG signs a PNG by adding a caBX chunk after its header.
func PNG(b []byte) []byte {
	const at = 8 + 25
	sum := sha256.Sum256(b)
	// Certificate and field sizes vary by a few bytes, so retry until the
	// length written in the exclusion matches the real one.
	for guess := 1000; ; {
		s := Store(sum, at, guess)
		if len(s)+12 == guess {
			c := append([]byte("caBX"), s...)
			chunk := binary.BigEndian.AppendUint32(nil, uint32(len(s)))
			chunk = binary.BigEndian.AppendUint32(append(chunk, c...), crc32.ChecksumIEEE(c))
			return bytes.Join([][]byte{b[:at], chunk, b[at:]}, nil)
		}
		guess = len(s) + 12
	}
}
