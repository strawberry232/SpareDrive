package core

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type directServer struct {
	server   *http.Server
	listener net.Listener
}

func directCertificate(site, pem string) (*url.URL, tls.Certificate, error) {
	badURL := errors.New("请填写 HTTPS 域名或 IP，可带端口")
	origin, err := url.Parse(site)
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil ||
		origin.RawQuery != "" || origin.ForceQuery || strings.Contains(site, "#") ||
		(origin.EscapedPath() != "" && origin.EscapedPath() != "/") || strings.Contains(origin.Host, "%") ||
		strings.HasSuffix(origin.Host, ":") {
		return nil, tls.Certificate{}, badURL
	}
	if origin.Port() != "" {
		port, err := strconv.Atoi(origin.Port())
		if err != nil || port < 1 || port > 65535 {
			return nil, tls.Certificate{}, badURL
		}
	}
	data := []byte(pem)
	if len(data) > 128<<10 {
		return nil, tls.Certificate{}, errors.New("证书文件不可超过 128 KiB")
	}
	pair, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, tls.Certificate{}, errors.New("PEM 文件需包含证书链及匹配的未加密私钥")
	}
	if pair.Leaf == nil {
		pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return nil, tls.Certificate{}, errors.New("TLS 证书格式无效")
		}
	}
	if err := pair.Leaf.VerifyHostname(origin.Hostname()); err != nil {
		return nil, tls.Certificate{}, errors.New("HTTPS 地址与证书中的域名或 IP 不匹配")
	}
	now := time.Now()
	if now.Before(pair.Leaf.NotBefore) || !now.Before(pair.Leaf.NotAfter) {
		return nil, tls.Certificate{}, errors.New("TLS 证书不在有效期内")
	}
	return origin, pair, nil
}

func CheckDirectTLS(site, pem string) error {
	_, _, err := directCertificate(site, pem)
	return err
}

func directAuthority(authority string) string {
	host, port, err := net.SplitHostPort(authority)
	if err != nil {
		host, port = authority, ""
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		host = ip.String()
	}
	if port == "" {
		port = "443"
	}
	return strings.ToLower(net.JoinHostPort(host, port))
}

// StartDirect starts a separate HTTPS listener using the public visitor routes.
func (e *Engine) StartDirect(network, address, site, pem string) (string, error) {
	origin, pair, err := directCertificate(site, pem)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.draining || e.direct != nil {
		return "", errors.New("无法开启直连，云盘正在停机或直连已开启")
	}
	listener, err := net.Listen(network, address)
	if err != nil {
		return "", err
	}
	authority := directAuthority(origin.Host)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if directAuthority(r.Host) != authority {
			fail(w, problem{421, "请使用配置的直连 HTTPS 地址"})
			return
		}
		// Direct requests have no trusted intermediary.
		r.Header.Del("CF-Connecting-IP")
		e.serve(w, r, true, false)
	})
	server := newServer(h)
	server.TLSConfig = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	e.direct = &directServer{server, listener}
	go func() {
		defer listener.Close()
		server.ServeTLS(listener, "", "")
	}()
	return listener.Addr().String(), nil
}

func (e *Engine) StopDirect() {
	e.mu.Lock()
	direct := e.direct
	e.direct = nil
	if direct != nil {
		direct.server.Close()
		direct.listener.Close()
	}
	e.mu.Unlock()
}
