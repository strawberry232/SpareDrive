package core

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"
)

const ownerLifetime = 60 * time.Second

var sharedAddressRange = netip.MustParsePrefix("100.64.0.0/10")

func (e *Engine) NewOwnerCode() (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.draining {
		return "", errors.New("请先启动云盘服务")
	}
	code := token(32)
	e.ownerDigest = sha256.Sum256([]byte(code))
	e.ownerExpires = time.Now().Add(ownerLifetime)
	return code, nil
}

func (e *Engine) ownerLogin(w http.ResponseWriter, r *http.Request) error {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	address, _ := netip.ParseAddr(host)
	address = address.Unmap()
	if !sameOrigin(r, false) || !(address.IsPrivate() || address.IsLoopback() || sharedAddressRange.Contains(address)) {
		return problem{403, "请在局域网或私网使用主人二维码"}
	}
	var body struct{ Code string }
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	invalidCode := problem{401, "二维码已过期或已使用，请在手机上重新生成"}
	if !validToken(body.Code, 43) {
		return invalidCode
	}
	digest := sha256.Sum256([]byte(body.Code))
	e.mu.Lock()
	if !time.Now().Before(e.ownerExpires) || subtle.ConstantTimeCompare(e.ownerDigest[:], digest[:]) != 1 {
		e.mu.Unlock()
		return invalidCode
	}
	e.ownerExpires = time.Time{}
	e.ownerDigest = [sha256.Size]byte{}
	e.mu.Unlock()
	e.setAdminSession(w)
	return nil
}
