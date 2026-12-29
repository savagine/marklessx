package c2pa

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	_ "crypto/sha256" // hash algorithms allowed by C2PA
	_ "crypto/sha512"
	"crypto/subtle"
	"crypto/x509"
	"encoding/binary"
	"hash"
	"io"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/savagine/marklessx/internal/core"
)

// Check is the outcome of one verification step.
type Check string

// Outcomes.
const (
	Valid      Check = "valid"
	Invalid    Check = "invalid"
	NotChecked Check = "not-checked"
)

// Validation is what the cryptography says about a manifest. It covers
// integrity only: the signer is reported but not matched against a trust list.
type Validation struct {
	Signature  Check    `json:"signature"`
	Assertions Check    `json:"assertions"`
	Content    Check    `json:"content"`
	Signer     string   `json:"signer,omitempty"`
	Issuer     string   `json:"issuer,omitempty"`
	SelfSigned bool     `json:"self_signed,omitempty"`
	Expires    string   `json:"certificate_expires,omitempty"`
	Algorithm  string   `json:"algorithm,omitempty"`
	Notes      []string `json:"notes,omitempty"`
}

func (v *Validation) note(s string) { v.Notes = append(v.Notes, s) }

// Verify checks every manifest's signature and assertion hashes, and the active
// manifest's binding to the file content.
func (s *Store) Verify(src *core.Source) {
	for _, m := range s.Manifests {
		v := &m.Validation
		v.Signature, v.Assertions, v.Content = NotChecked, NotChecked, NotChecked
		m.checkSignature(v)
		m.checkAssertions(v)
		if m.Active && src != nil {
			m.checkContent(v, src)
		}
	}
}

func hashByName(name string) crypto.Hash {
	switch strings.ToLower(name) {
	case "sha256":
		return crypto.SHA256
	case "sha384":
		return crypto.SHA384
	case "sha512":
		return crypto.SHA512
	}
	return 0
}

func (m *Manifest) checkSignature(v *Validation) {
	sb := m.box.child("c2pa.signature")
	if sb == nil || m.raw == nil {
		v.note("the claim or its signature is missing")
		return
	}
	raw, err := decodeCBOR(sb.first("cbor"))
	sign, _ := untag(raw).([]any)
	if err != nil || len(sign) != 4 {
		v.note("the signature is not a COSE_Sign1 structure")
		return
	}
	protected, _ := sign[0].([]byte)
	sig, _ := sign[3].([]byte)
	head, _ := decodeCBOR(protected)
	alg, _ := get(head, int64(1)).(int64)

	var certs [][]byte
	for _, h := range []any{head, sign[1]} {
		for _, key := range []any{int64(33), "x5chain"} {
			switch c := get(h, key).(type) {
			case []byte:
				certs = append(certs, c)
			case []any:
				for _, e := range c {
					if b, ok := e.([]byte); ok {
						certs = append(certs, b)
					}
				}
			}
		}
	}
	if len(certs) == 0 {
		v.note("the signature carries no certificate")
		return
	}
	cert, err := x509.ParseCertificate(certs[0])
	if err != nil {
		v.note("the signing certificate could not be read")
		return
	}
	v.Signer = cert.Subject.CommonName
	if o := cert.Subject.Organization; len(o) > 0 && o[0] != v.Signer {
		v.Signer = strings.TrimSpace(v.Signer + " (" + o[0] + ")")
	}
	v.Issuer = cert.Issuer.CommonName
	v.SelfSigned = bytes.Equal(cert.RawIssuer, cert.RawSubject)
	v.Expires = cert.NotAfter.UTC().Format(time.DateOnly)

	msg := []byte{0x84}
	msg = append(msg, cborBytes(3, []byte("Signature1"))...)
	msg = append(msg, cborBytes(2, protected)...)
	msg = append(msg, cborBytes(2, nil)...)
	msg = append(msg, cborBytes(2, m.raw)...)

	ok, known := false, true
	digest := func(h crypto.Hash) []byte { d := h.New(); d.Write(msg); return d.Sum(nil) }
	switch alg {
	case -7, -35, -36:
		h := map[int64]crypto.Hash{-7: crypto.SHA256, -35: crypto.SHA384, -36: crypto.SHA512}[alg]
		v.Algorithm = map[int64]string{-7: "ES256", -35: "ES384", -36: "ES512"}[alg]
		pub, is := cert.PublicKey.(*ecdsa.PublicKey)
		if is && len(sig) > 0 && len(sig)%2 == 0 {
			r, s := new(big.Int).SetBytes(sig[:len(sig)/2]), new(big.Int).SetBytes(sig[len(sig)/2:])
			ok = ecdsa.Verify(pub, digest(h), r, s)
		}
		if is && !ok {
			ok = ecdsa.VerifyASN1(pub, digest(h), sig)
		}
	case -37, -38, -39:
		h := map[int64]crypto.Hash{-37: crypto.SHA256, -38: crypto.SHA384, -39: crypto.SHA512}[alg]
		v.Algorithm = map[int64]string{-37: "PS256", -38: "PS384", -39: "PS512"}[alg]
		if pub, is := cert.PublicKey.(*rsa.PublicKey); is {
			ok = rsa.VerifyPSS(pub, h, digest(h), sig, nil) == nil
		}
	case -8:
		v.Algorithm = "Ed25519"
		if pub, is := cert.PublicKey.(ed25519.PublicKey); is {
			ok = ed25519.Verify(pub, msg, sig)
		}
	default:
		known = false
		v.note("the signature algorithm is not supported")
	}
	switch {
	case ok:
		v.Signature = Valid
	case known:
		v.Signature = Invalid
		v.note("the claim was altered after signing, or the signature is not from this certificate")
	}
}

func (m *Manifest) checkAssertions(v *Validation) {
	store := m.box.child("c2pa.assertions")
	if store == nil || m.claim == nil {
		return
	}
	alg := str(m.claim, "alg")
	checked, unknown, hashed := 0, 0, 0
	byLabel := map[string]*box{}
	for i := range store.children {
		byLabel[store.children[i].label] = &store.children[i]
	}
	listed := map[string]bool{}
	for _, key := range []string{"assertions", "created_assertions", "gathered_assertions"} {
		for _, ref := range list(m.claim, key) {
			url := str(ref, "url")
			want, _ := get(ref, "hash").([]byte)
			label := url[strings.LastIndexByte(url, '/')+1:]
			a := alg
			if x := str(ref, "alg"); x != "" {
				a = x
			}
			h := hashByName(a)
			target := byLabel[label]
			if listed[label] {
				continue
			}
			listed[label] = true
			if h == 0 || target == nil || !strings.Contains(url, "c2pa.assertions/") {
				unknown++
				continue
			}
			if hashed += len(target.body); hashed > 512<<20 {
				v.note("the assertions are too large to check")
				return
			}
			d := h.New()
			d.Write(target.body)
			if subtle.ConstantTimeCompare(d.Sum(nil), want) != 1 {
				v.Assertions = Invalid
				v.note("assertion " + core.Printable(label, 60) + " does not match its hash in the claim")
				return
			}
			checked++
		}
	}
	for label := range byLabel {
		if !listed[label] { // added after signing: nothing vouches for it
			v.Assertions = Invalid
			v.note("assertion " + core.Printable(label, 60) + " is not listed in the signed claim")
			return
		}
	}
	if checked > 0 {
		v.Assertions = Valid
	}
	if unknown > 0 {
		v.note("some assertions are redacted, external or use an unsupported hash")
	}
}

func (m *Manifest) checkContent(v *Validation, src *core.Source) {
	store := m.box.child("c2pa.assertions")
	if store == nil {
		return
	}
	for i := range store.children {
		a := &store.children[i]
		base, _, _ := strings.Cut(a.label, "__")
		val := a.value()
		alg := str(val, "alg")
		if alg == "" {
			alg = str(m.claim, "alg")
		}
		want, _ := get(val, "hash").([]byte)
		h := hashByName(alg)
		var got []byte
		var err error
		switch base {
		case "c2pa.hash.data":
			if h == 0 {
				continue
			}
			got, err = dataHash(src, h.New(), list(val, "exclusions"))
		case "c2pa.hash.bmff.v2", "c2pa.hash.bmff.v3":
			if h == 0 || get(val, "merkle") != nil || want == nil {
				v.note("content is bound with a Merkle tree, which is not checked")
				continue
			}
			got, err = bmffHash(src, h.New(), list(val, "exclusions"))
		case "c2pa.hash.boxes", "c2pa.hash.collection.data", "c2pa.hash.multi-asset":
			v.note("content binding " + base + " is not checked")
			continue
		default:
			continue
		}
		if err != nil {
			v.note("content binding could not be computed: " + err.Error())
			continue
		}
		if subtle.ConstantTimeCompare(got, want) == 1 {
			v.Content = Valid
		} else {
			v.Content = Invalid
			v.note("the file was modified after it was signed")
		}
		return
	}
}

func integer(v any) (int64, bool) { n, ok := v.(int64); return n, ok && n >= 0 }

func dataHash(src *core.Source, h hash.Hash, excl []any) ([]byte, error) {
	type rng struct{ off, n int64 }
	var skip []rng
	for _, e := range excl {
		off, ok1 := integer(get(e, "start"))
		n, ok2 := integer(get(e, "length"))
		if !ok1 || !ok2 || off > src.Size() || n > src.Size()-off {
			return nil, core.Malformed("bad exclusion range")
		}
		skip = append(skip, rng{off, n})
	}
	sort.Slice(skip, func(i, j int) bool { return skip[i].off < skip[j].off })
	var pos int64
	for _, s := range skip {
		if s.off > pos {
			if err := feed(h, src, pos, s.off-pos); err != nil {
				return nil, err
			}
		}
		pos = max(pos, s.off+s.n)
	}
	if err := feed(h, src, pos, src.Size()-pos); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

func feed(h hash.Hash, src *core.Source, off, n int64) error {
	_, err := io.Copy(h, io.NewSectionReader(src, off, n))
	return err
}

// bmffHash implements the flat (non-Merkle) v2/v3 binding with exclusions at
// the root level, which is what current tools write for unfragmented files.
func bmffHash(src *core.Source, h hash.Hash, excl []any) ([]byte, error) {
	for _, e := range excl {
		path := str(e, "xpath")
		if strings.Count(path, "/") != 1 || strings.ContainsAny(path, "[") || get(e, "subset") != nil {
			return nil, core.Malformed("nested exclusions are not supported")
		}
	}
	for off := int64(0); off < src.Size(); {
		head := src.Upto(off, 16)
		if len(head) < 8 {
			return nil, core.Malformed("truncated box")
		}
		n := int64(binary.BigEndian.Uint32(head))
		if n == 1 && len(head) == 16 {
			n = int64(binary.BigEndian.Uint64(head[8:]))
		} else if n == 0 {
			n = src.Size() - off
		}
		if n < 8 || n > src.Size()-off {
			return nil, core.Malformed("bad box length")
		}
		if !excluded(src, off, n, string(head[4:8]), excl) {
			var pos [8]byte
			binary.BigEndian.PutUint64(pos[:], uint64(off))
			h.Write(pos[:])
			if err := feed(h, src, off, n); err != nil {
				return nil, err
			}
		}
		off += n
	}
	return h.Sum(nil), nil
}

func excluded(src *core.Source, off, n int64, typ string, excl []any) bool {
next:
	for _, e := range excl {
		if str(e, "xpath") != "/"+typ {
			continue
		}
		if l, ok := integer(get(e, "length")); ok && l != n {
			continue
		}
		for _, d := range list(e, "data") {
			at, ok := integer(get(d, "offset"))
			val, _ := get(d, "value").([]byte)
			if val == nil {
				val, _ = get(d, "bytes").([]byte)
			}
			if !ok || at+int64(len(val)) > n || !bytes.Equal(src.Upto(off+at, int64(len(val))), val) {
				continue next
			}
		}
		if ver, ok := integer(get(e, "version")); ok {
			if b := src.Upto(off+8, 1); len(b) != 1 || int64(b[0]) != ver {
				continue
			}
		}
		if fl, ok := get(e, "flags").([]byte); ok && !bytes.Equal(src.Upto(off+9, 3), fl) {
			continue
		}
		return true
	}
	return false
}
