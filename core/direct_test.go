package core

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"syscall"
	"testing"
	"time"
)

func TestDirectHTTPS(t *testing.T) {
	e, err := Start(Options{
		Directory: t.TempDir(), Password: "direct-test-password",
		LANAddress: "127.0.0.1:0", PublicAddress: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Stop)
	for _, part := range []string{"visible", "private"} {
		if err := e.store.root.Mkdir(part, 0700); err != nil {
			t.Fatal(err)
		}
		if err := e.store.root.WriteFile(part+"/sample.txt", []byte("abcdefgh"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.store.setPublic("visible", true); err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &cert, &cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	bundle := string(certPEM) + string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	if err := CheckDirectTLS("https://wrong.example", bundle); err == nil {
		t.Fatal("accepted a certificate for a different host")
	}
	if err := CheckDirectTLS("http://127.0.0.1", bundle); err == nil {
		t.Fatal("accepted a cleartext site address")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("could not trust the test certificate")
	}
	e.SetFRPProxyKey("previous-frp-configuration")
	bearer := adminCookie + "=" + e.sign("admin", time.Now().Add(time.Hour).Unix())
	for _, tc := range []struct{ network, host, authority string }{
		{"tcp4", "127.0.0.1", "127.0.0.1:443"},
		{"tcp6", "::1", "[0:0:0:0:0:0:0:1]:443"},
	} {
		t.Run(tc.network, func(t *testing.T) {
			origin := "https://" + tc.authority
			address, err := e.StartDirect(tc.network, net.JoinHostPort(tc.host, "0"), origin, bundle)
			if tc.network == "tcp6" && (errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EAFNOSUPPORT)) {
				t.Skipf("IPv6 loopback unavailable: %v", err)
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(e.StopDirect)
			transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
			get := func(method, route, host string, status int) string {
				t.Helper()
				req, err := http.NewRequest(method, "https://"+address+route, nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Host = host
				req.Header.Set("Range", "bytes=1-3")
				req.Header.Set("Cookie", bearer)
				req.Header.Set("CF-Connecting-IP", "192.0.2.100")
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				if err != nil || resp.StatusCode != status {
					t.Fatalf("%s %s: got %d, want %d: %q, %v", method, route, resp.StatusCode, status, body, err)
				}
				return string(body)
			}
			if body := get("GET", "/api/file?path=visible/sample.txt", tc.authority, 206); body != "bcd" {
				t.Fatalf("unexpected range bytes: %q", body)
			}
			get("GET", "/api/file?path=private/sample.txt", tc.authority, 404)
			get("POST", "/api/login", tc.authority, 401)
			get("POST", "/api/upload", tc.authority, 401)
			get("GET", "/", "wrong.example", 421)
			e.mu.Lock()
			fromPeer := e.clients[tc.host] != nil
			fromHeader := e.clients["192.0.2.100"] != nil
			e.mu.Unlock()
			if !fromPeer || fromHeader {
				t.Fatal("direct access did not use the actual client address")
			}
			e.StopDirect()
			conn, err := net.DialTimeout(tc.network, address, time.Second)
			if err == nil {
				conn.Close()
				t.Fatal("direct port still accepting connections after stop")
			}
		})
	}
}
