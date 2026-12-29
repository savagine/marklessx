package server

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func do(h http.Handler, method, target string, body []byte, set ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8017"+target, bytes.NewReader(body))
	for i := 0; i+1 < len(set); i += 2 {
		if set[i] == "Host" {
			r.Host = set[i+1]
		} else {
			r.Header.Set(set[i], set[i+1])
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAPI(t *testing.T) {
	h := Handler(Config{Addr: "127.0.0.1:8017", MaxBytes: 1 << 20})
	photo, err := os.ReadFile("../../testdata/camera.jpg")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/", "/app.js", "/api/v1/health", "/api/v1/formats", "/api/v1/rules", "/api/v1/openapi.json"} {
		if w := do(h, "GET", p, nil); w.Code != 200 {
			t.Errorf("GET %s: %d", p, w.Code)
		}
	}
	w := do(h, "POST", "/api/v1/inspect?name=a.jpg", photo)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "privacy.location") {
		t.Errorf("inspect: %d %s", w.Code, w.Body)
	}
	w = do(h, "POST", "/api/v1/clean?name=a.jpg", photo)
	if w.Code != 200 || w.Header().Get("X-MarklessX-Verified") != "true" || bytes.Contains(w.Body.Bytes(), []byte("Alice")) {
		t.Errorf("clean: %d %v", w.Code, w.Header())
	}
	w = do(h, "POST", "/api/v1/clean?name=a.txt", []byte("a\u200bb"), "Accept", "application/json")
	var j struct{ Data []byte }
	if err := json.Unmarshal(w.Body.Bytes(), &j); err != nil || string(j.Data) != "ab" {
		t.Errorf("clean as JSON: %v %q", err, j.Data)
	}

	var form bytes.Buffer
	m := multipart.NewWriter(&form)
	part, _ := m.CreateFormFile("file", "a.txt")
	_, _ = part.Write([]byte("a\u200bb"))
	_ = m.Close()
	if w = do(h, "POST", "/api/v1/clean", form.Bytes(), "Content-Type", m.FormDataContentType()); w.Body.String() != "ab" {
		t.Errorf("multipart: %d %q", w.Code, w.Body)
	}

	for _, c := range []struct {
		code int
		path string
		body []byte
	}{
		{415, "/api/v1/clean", []byte("\x7fELF\x00\x00\x00\x00")},
		{413, "/api/v1/clean", make([]byte, 1<<20+1)},
		{400, "/api/v1/clean", nil},
		{400, "/api/v1/clean?keep=nope", []byte("a")},
	} {
		if w := do(h, "POST", c.path, c.body); w.Code != c.code {
			t.Errorf("%s: %d, want %d (%s)", c.path, w.Code, c.code, w.Body)
		}
	}
}

// TestTLS checks the temporary certificate and the redirect from plain HTTP.
func TestTLS(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	up := make(chan [2]string, 1)
	go func() {
		if err := Run(Config{Addr: addr, TLS: true}, func(u, f string) { up <- [2]string{u, f} }); err != nil {
			t.Error(err)
		}
	}()
	got := <-up
	var seen string
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		seen = fmt.Sprintf("%X", sha256.Sum256(raw[0]))
		return nil
	}}}}
	r, err := c.Get("http://" + addr + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Body.Close()
	if r.StatusCode != 200 || r.Request.URL.Scheme != "https" || seen != got[1] || got[0] != "https://"+addr {
		t.Errorf("%d %s, fingerprint %s, announced %v", r.StatusCode, r.Request.URL, seen, got)
	}
}

func TestMultipartAnswer(t *testing.T) {
	h := Handler(Config{Addr: "127.0.0.1:8017"})
	w := do(h, "POST", "/api/v1/clean?name=a.txt", []byte("a\u200bb"), "Accept", "multipart/form-data")
	_, p, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := multipart.NewReader(w.Body, p["boundary"]).ReadForm(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	x, err := f.File["file"][0].Open()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(x)
	if string(b) != "ab" || !strings.Contains(f.Value["report"][0], "text.zero-width") {
		t.Errorf("%q %v", b, f.Value)
	}
}

func TestAccess(t *testing.T) {
	h := Handler(Config{Addr: "127.0.0.1:8017", Token: "secret"})
	for _, c := range []struct {
		code int
		set  []string
	}{
		{401, nil},
		{401, []string{"Authorization", "Bearer wrong"}},
		{200, []string{"Authorization", "Bearer secret"}},
		{403, []string{"Authorization", "Bearer secret", "Origin", "https://evil.example"}},
		{403, []string{"Authorization", "Bearer secret", "Host", "evil.example"}}, // DNS rebinding
		{200, []string{"Authorization", "Bearer secret", "Origin", "http://127.0.0.1:8017"}},
		{200, []string{"Authorization", "Bearer secret", "Host", "localhost:8017"}},
	} {
		if w := do(h, "POST", "/api/v1/inspect?name=a.txt", []byte("a"), c.set...); w.Code != c.code {
			t.Errorf("%v: %d, want %d", c.set, w.Code, c.code)
		}
	}
	if err := Run(Config{Addr: "0.0.0.0:0"}, func(string, string) { t.Error("started") }); err == nil {
		t.Error("a public address without a token must be refused")
	}
}
