package marklessx_test

import (
	"bytes"
	"testing"

	"github.com/savagine/marklessx"
	"github.com/savagine/marklessx/internal/c2pa"
	"github.com/savagine/marklessx/internal/c2patest"
)

func manifest(t *testing.T, b []byte) c2pa.Validation {
	t.Helper()
	r, err := marklessx.Inspect(b, "a.png", marklessx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.C2PA) != 1 || r.Origin.AI != "declared" {
		t.Fatalf("manifests %d, origin %q", len(r.C2PA), r.Origin.AI)
	}
	ms := r.C2PA[0].([]*c2pa.Manifest)
	return ms[len(ms)-1].Validation
}

func TestC2PA(t *testing.T) {
	plain, _, err := marklessx.Clean(fixture(t, "camera.png"), "a.png", marklessx.Options{Keep: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	signed := c2patest.PNG(plain)
	v := manifest(t, signed)
	if v.Signature != c2pa.Valid || v.Assertions != c2pa.Valid || v.Content != c2pa.Valid {
		t.Fatalf("a good manifest failed: %+v", v)
	}
	if v.Signer != "Test Signer (Example)" || !v.SelfSigned {
		t.Errorf("signer %q", v.Signer)
	}

	flip := func(needle string, delta int) c2pa.Validation {
		b := bytes.Clone(signed)
		i := bytes.Index(b, []byte(needle))
		if i < 0 {
			t.Fatalf("%q not found", needle)
		}
		b[i+delta] ^= 1
		return manifest(t, b)
	}
	if v := flip("IEND", 5); v.Content != c2pa.Invalid || v.Signature != c2pa.Valid {
		t.Errorf("changed content went unnoticed: %+v", v)
	}
	if v := flip("softwareAgent", 21); v.Assertions != c2pa.Invalid {
		t.Errorf("changed assertion went unnoticed: %+v", v)
	}
	if v := flip("xmp:iid:1", 8); v.Signature != c2pa.Invalid {
		t.Errorf("changed claim went unnoticed: %+v", v)
	}

	// An assertion slipped in after signing must not look trustworthy.
	r, _ := marklessx.Inspect(signed, "a.png", marklessx.Options{})
	if n := len(r.C2PA[0].([]*c2pa.Manifest)[0].Assertions); n != 2 {
		t.Errorf("%d assertions", n)
	}
	if v := flip("c2pa.hash.data\x00", 14); v.Assertions == c2pa.Valid {
		t.Errorf("an assertion that the claim does not list was accepted: %+v", v)
	}

	out, rep, err := marklessx.Clean(signed, "a.png", marklessx.Options{})
	if err != nil || !rep.Verified || !bytes.Equal(out, plain) {
		t.Errorf("removing the manifest should give back the original: %v %v", err, rep.Residual)
	}
	out, rep, err = marklessx.Clean(signed, "a.png", marklessx.Options{Keep: []string{"c2pa"}})
	if err != nil || rep.Changed || !bytes.Equal(out, signed) {
		t.Errorf("keep=c2pa must leave the manifest alone: %v", err)
	}
}
