// Package server offers the web interface and a small HTTP API.
package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	_ "embed" // OpenAPI document
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/savagine/marklessx"
	"github.com/savagine/marklessx/internal/webui"
)

//go:embed openapi.json
var openapi []byte

// Config sets up the server.
type Config struct {
	Addr     string
	Token    string
	MaxBytes int64
	Public   bool // accept remote clients without a token
	TLS      bool // HTTPS with a certificate made at start-up
	Cert     string
	Key      string
}

type api struct {
	Config
	slots chan struct{}
	local bool
}

// Handler returns the routes for cfg.
func Handler(cfg Config) http.Handler {
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = 256 << 20
	}
	host, _, _ := net.SplitHostPort(cfg.Addr)
	a := &api{Config: cfg, slots: make(chan struct{}, runtime.NumCPU()), local: loopback(host)}
	m := http.NewServeMux()
	m.Handle("GET /", http.FileServerFS(webui.FS()))
	m.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"status": "ok", "version": marklessx.Version, "auth": cfg.Token != "", "max_bytes": cfg.MaxBytes})
	})
	m.HandleFunc("GET /api/v1/formats", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, marklessx.Formats()) })
	m.HandleFunc("GET /api/v1/rules", func(w http.ResponseWriter, _ *http.Request) { reply(w, 200, marklessx.Rules()) })
	m.HandleFunc("GET /api/v1/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(openapi)
	})
	m.HandleFunc("POST /api/v1/inspect", a.work(a.inspect))
	m.HandleFunc("POST /api/v1/clean", a.work(a.clean))
	return a.guard(m)
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// guard sets security headers and stops other websites from reaching a server
// that listens on this machine only.
func (a *api) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; font-src 'self'; img-src 'self' blob: data:; connect-src 'self'; worker-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		if a.local {
			host := r.Host
			if s, _, err := net.SplitHostPort(host); err == nil {
				host = s
			}
			if !loopback(strings.Trim(host, "[]")) {
				problem(w, 403, "unexpected Host header")
				return
			}
		}
		if o := r.Header.Get("Origin"); o != "" {
			if u, err := url.Parse(o); err != nil || u.Host != r.Host {
				problem(w, 403, "cross-origin requests are not allowed")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *api) work(fn func(http.ResponseWriter, *http.Request, []byte, string, marklessx.Options)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if a.Token != "" {
			got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			x, y := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(a.Token))
			if subtle.ConstantTimeCompare(x[:], y[:]) != 1 {
				w.Header().Set("WWW-Authenticate", "Bearer")
				problem(w, 401, "missing or wrong token")
				return
			}
		}
		select { // bound memory: one upload in progress per core
		case a.slots <- struct{}{}:
			defer func() { <-a.slots }()
		case <-r.Context().Done():
			return
		}
		q := r.URL.Query()
		name := q.Get("name")
		flag := func(k string) bool { v, _ := strconv.ParseBool(q.Get(k)); return v }
		opt := marklessx.Options{Deep: flag("deep"), Strict: flag("strict"), Typography: flag("typography"), Disclose: q.Get("disclose")}
		for _, k := range q["keep"] {
			for _, v := range strings.Split(k, ",") {
				if v != "" {
					opt.Keep = append(opt.Keep, v)
				}
			}
		}
		if err := opt.Validate(); err != nil {
			problem(w, 400, err.Error())
			return
		}
		body := http.MaxBytesReader(w, r.Body, a.MaxBytes)
		var data []byte
		var err error
		if t, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); t == "multipart/form-data" {
			r.Body = body
			mr, e := r.MultipartReader()
			for err = e; err == nil; {
				p, e := mr.NextPart()
				if e != nil {
					err = errors.New("no file part in the form")
					break
				}
				if p.FileName() != "" {
					if name == "" {
						name = p.FileName()
					}
					data, err = io.ReadAll(p)
					break
				}
			}
		} else {
			data, err = io.ReadAll(body)
		}
		if err != nil {
			var big *http.MaxBytesError
			if errors.As(err, &big) {
				problem(w, 413, "the file is larger than this server accepts")
			} else {
				problem(w, 400, err.Error())
			}
			return
		}
		if len(data) == 0 {
			problem(w, 400, "the request has no file")
			return
		}
		fn(w, r, data, path.Base("/"+strings.ReplaceAll(name, "\\", "/")), opt)
	}
}

func (a *api) inspect(w http.ResponseWriter, _ *http.Request, data []byte, name string, opt marklessx.Options) {
	rep, err := marklessx.Inspect(data, name, opt)
	if err != nil {
		problem(w, status(err), err.Error())
		return
	}
	reply(w, 200, rep)
}

func (a *api) clean(w http.ResponseWriter, r *http.Request, data []byte, name string, opt marklessx.Options) {
	out, rep, err := marklessx.Clean(data, name, opt)
	if err != nil {
		problem(w, status(err), err.Error())
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "multipart/form-data") { // both parts without base64
		m := multipart.NewWriter(w)
		w.Header().Set("Content-Type", m.FormDataContentType())
		if f, err := m.CreateFormField("report"); err == nil {
			_ = json.NewEncoder(f).Encode(rep)
		}
		if f, err := m.CreateFormFile("file", "clean"); err == nil {
			_, _ = f.Write(out)
		}
		_ = m.Close()
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		reply(w, 200, map[string]any{"report": rep, "data": out})
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("X-MarklessX-Changed", strconv.FormatBool(rep.Changed))
	h.Set("X-MarklessX-Verified", strconv.FormatBool(rep.Verified))
	h.Set("X-MarklessX-Findings", strconv.Itoa(len(rep.Findings)))
	_, _ = w.Write(out)
}

func status(err error) int {
	switch {
	case errors.Is(err, marklessx.ErrUnsupported):
		return 415
	case errors.Is(err, marklessx.ErrTooLarge):
		return 413
	}
	return 422
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, code int, msg string) {
	reply(w, code, map[string]string{"error": msg})
}

// Run serves until interrupted. ready receives the address and, when the
// certificate was made on the spot, its fingerprint.
func Run(cfg Config, ready func(url, fingerprint string)) error {
	host, _, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return err
	}
	if !loopback(host) && cfg.Token == "" && !cfg.Public {
		return errors.New("refusing to listen on " + cfg.Addr + " without a token; set --token, or --public if that is intended")
	}
	if (cfg.Cert == "") != (cfg.Key == "") {
		return errors.New("--tls-cert and --tls-key go together")
	}
	var conf *tls.Config
	fingerprint, scheme := "", "http"
	if cfg.Cert != "" || cfg.TLS {
		var pair tls.Certificate
		if cfg.Cert != "" {
			pair, err = tls.LoadX509KeyPair(cfg.Cert, cfg.Key)
		} else {
			pair, fingerprint, err = temporary()
		}
		if err != nil {
			return err
		}
		scheme = "https"
		conf = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}}
	}
	l, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	s := &http.Server{
		Handler: Handler(cfg), TLSConfig: conf, ErrorLog: log.New(io.Discard, "", 0),
		// Generous for large files on slow links, finite for stalled clients.
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 10 * time.Minute, WriteTimeout: 20 * time.Minute, IdleTimeout: 2 * time.Minute,
		MaxHeaderBytes: 64 << 10,
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-ctx.Done()
		c, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_ = s.Shutdown(c)
	}()
	ready(scheme+"://"+l.Addr().String(), fingerprint)
	if conf != nil {
		err = s.ServeTLS(&upgrader{Listener: l}, "", "")
	} else {
		err = s.Serve(l)
	}
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
