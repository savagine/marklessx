package server

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"time"
)

// temporary makes a self-signed certificate that lives in memory only.
func temporary() (pair tls.Certificate, fingerprint string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return pair, "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return pair, "", err
	}
	t := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "MarklessX temporary certificate"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(0, 3, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	if a, err := net.InterfaceAddrs(); err == nil {
		for _, x := range a {
			if n, ok := x.(*net.IPNet); ok {
				t.IPAddresses = append(t.IPAddresses, n.IP)
			}
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return pair, "", err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, fmt.Sprintf("%X", sha256.Sum256(der)), nil
}

// upgrader lets one port serve HTTPS and send plain HTTP visitors to it.
type upgrader struct{ net.Listener }

func (u *upgrader) Accept() (net.Conn, error) {
	c, err := u.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &sniffed{Conn: c}, nil
}

type sniffed struct {
	net.Conn
	r *bufio.Reader
}

// Read looks at the first byte: 0x16 starts a TLS handshake.
func (s *sniffed) Read(b []byte) (int, error) {
	if s.r != nil {
		return s.r.Read(b)
	}
	r := bufio.NewReader(s.Conn)
	first, err := r.Peek(1)
	if err != nil {
		return 0, err
	}
	s.r = r
	if first[0] != 0x16 {
		if q, err := http.ReadRequest(r); err == nil && q.Host != "" {
			fmt.Fprintf(s.Conn, "HTTP/1.1 307 Temporary Redirect\r\nLocation: https://%s%s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", q.Host, q.URL.RequestURI())
		}
		_ = s.Conn.Close()
		return 0, net.ErrClosed
	}
	return r.Read(b)
}
