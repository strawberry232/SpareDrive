package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDriveWorkflow(t *testing.T) {
	dir := t.TempDir()
	if free, err := freeBytes(dir); err != nil || free < reserve+8*chunkSize {
		t.Skip("needs 12 GiB of available disk space for the upload reserve test")
	}
	options := Options{Directory: dir, Password: "test-drive-key-20", LANAddress: "127.0.0.1:0", PublicAddress: "127.0.0.1:0"}
	e, err := Start(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Stop() })
	lan, public := e.Addresses()
	session := ""
	client := &http.Client{Timeout: 5 * time.Second}
	call := func(addr, method, route string, body io.Reader, headers map[string]string, want int) ([]byte, *http.Response) {
		t.Helper()
		req, err := http.NewRequest(method, "http://"+addr+route, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-SpareDrive", "1")
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, route, resp.StatusCode, want, data)
		}
		return data, resp
	}
	request := func(method, route, body string, want int) ([]byte, *http.Response) {
		t.Helper()
		return call(lan, method, route, strings.NewReader(body), map[string]string{"Cookie": session}, want)
	}
	login := func() {
		_, resp := request("POST", "/api/login", fmt.Sprintf("{\"Password\":%q}", options.Password), 200)
		cookie := resp.Cookies()[0]
		if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
			t.Fatal("unsafe admin cookie")
		}
		session = cookie.Name + "=" + cookie.Value
	}
	decode := func(data []byte, result any) {
		t.Helper()
		if err := json.Unmarshal(data, result); err != nil {
			t.Fatal(err)
		}
	}
	file := func(name string) string { return "/api/file?path=" + url.QueryEscape(name) }
	call(public, "POST", "/api/login", nil, nil, 401)
	login()
	for _, name := range []string{"private", "visible"} {
		request("POST", "/api/folder", fmt.Sprintf("{\"Path\":%q}", name), 200)
	}
	request("POST", "/api/folder", "{\"Path\":\"private/../escape\"}", 400)
	request("PATCH", "/api/folder", "{\"Path\":\"visible\",\"Public\":true}", 200)
	data, _ := call(public, "GET", "/api/partitions", nil, map[string]string{"Cookie": session}, 200)
	if strings.Contains(string(data), "private") || !strings.Contains(string(data), "visible") {
		t.Fatal(string(data))
	}
	call(public, "GET", "/api/list?path=private", nil, map[string]string{"Cookie": session}, 404)
	call(public, "POST", "/api/folder", nil, map[string]string{"Cookie": session}, 401)
	call(public, "POST", "/api/upload", nil, map[string]string{"Cookie": session}, 401)
	call(lan, "POST", "/api/folder", nil, map[string]string{"Cookie": session, "Origin": "http://elsewhere.example"}, 403)
	call(lan, "GET", "/api/partitions", nil, map[string]string{"CF-Ray": "test"}, 421)
	for _, host := range []string{LocalName, "k30drive.local"} {
		if !validHost(host + ":9876") {
			t.Fatalf("local host %q was rejected", host)
		}
	}
	for _, name := range []string{"visible/page.html", "visible/image.svg"} {
		const contents = "sample attachment"
		if err := e.store.root.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		call(public, "GET", file(name)+"&preview=1", nil, nil, 415)
		body, resp := call(public, "GET", file(name), nil, nil, 200)
		if string(body) != contents || resp.Header.Get("Content-Type") != "application/octet-stream" ||
			!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment;") ||
			resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("unexpected download response for %q: %v", name, resp.Header)
		}
	}

	e.SetFRPProxyKey("test-frp-gateway-key")
	frp := map[string]string{
		"X-SpareDrive-Proxy-Key": "incorrect",
		"X-SpareDrive-Client-IP": "192.0.2.10",
		"CF-Connecting-IP":       "192.0.2.90",
		"Cookie":                 session,
	}
	call(public, "GET", "/api/partitions", nil, frp, 403)
	call(public, "GET", "/api/partitions", nil, nil, 403)
	frp["X-SpareDrive-Proxy-Key"] = "test-frp-gateway-key"
	call(public, "GET", "/api/list?path=private", nil, frp, 404)
	call(public, "POST", "/api/folder", nil, frp, 401)
	call(public, "GET", "/api/partitions", nil, frp, 200)
	request("GET", "/api/partitions", "", 200)

	fullFile := bytes.Repeat([]byte{1, 2, 3, 4}, chunkSize/4+12)
	hash := fmt.Sprintf("%x", sha256.Sum256(fullFile))
	init := func(name string, size int) upload {
		data, _ := request("POST", "/api/upload",
			fmt.Sprintf("{\"Path\":%q,\"Digest\":%q,\"Size\":%d}", name, hash, size), 200)
		var u upload
		decode(data, &u)
		return u
	}
	u := init("visible/sample.mp4", len(fullFile))
	where := "/api/upload?id=" + u.ID
	chunk := func(offset int, data []byte, status int) {
		call(lan, "PUT", where+fmt.Sprintf("&offset=%d", offset), bytes.NewReader(data),
			map[string]string{"Cookie": session}, status)
	}
	chunk(0, fullFile[:chunkSize], 200)
	e.Stop()
	e, err = Start(options)
	if err != nil {
		t.Fatal(err)
	}
	lan, public = e.Addresses()
	login()
	resumed := init(u.Target, len(fullFile))
	if resumed.ID != u.ID || resumed.Offset != chunkSize {
		t.Fatalf("could not resume: %+v", resumed)
	}
	chunk(0, fullFile[:32], 409)
	e.SetProtection(true)
	chunk(chunkSize, fullFile[chunkSize:], 503)
	e.SetProtection(false)
	chunk(chunkSize, fullFile[chunkSize:], 200)
	request("POST", where, "", 200)
	request("POST", where, "", 200)
	e.SetFRPProxyKey("test-frp-gateway-key")
	frp["Range"] = "bytes=1-3"
	payload, _ := call(public, "GET", file(u.Target), nil, frp, 206)
	if !bytes.Equal(payload, fullFile[1:4]) {
		t.Fatal("invalid Range through FRP")
	}
	e.mu.Lock()
	trusted := e.clients["192.0.2.10"] != nil
	spoofed := e.clients["192.0.2.90"] != nil
	e.mu.Unlock()
	if !trusted || spoofed {
		t.Fatal("FRP traffic must use the authenticated gateway's visitor IP")
	}
	e.SetFRPProxyKey("")
	for i := 0; i < 6; i++ {
		request("POST", "/api/login", `{"Password":"incorrect-password"}`, 401)
	}
	request("POST", "/api/login", fmt.Sprintf("{\"Password\":%q}", options.Password), 429)
	payload, response := call(public, "GET", file(u.Target)+"&preview=1", nil, map[string]string{"Range": "bytes=1-3"}, 206)
	if !bytes.Equal(payload, fullFile[1:4]) || response.Header.Get("Content-Type") != "video/mp4" ||
		response.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("invalid partial content")
	}
	payload, _ = call(lan, "GET", file(u.Target), nil, map[string]string{"Cookie": session}, 200)
	if !bytes.Equal(payload, fullFile) {
		t.Fatal("download contents differ")
	}
	call(public, "GET", file("visible/../private/confidential"), nil, nil, 404)

	request("PATCH", "/api/folder", "{\"Path\":\"visible\",\"Public\":false}", 200)
	call(public, "GET", file(u.Target), nil, nil, 404)
	data, _ = request("POST", "/api/shares", fmt.Sprintf("{\"Path\":%q,\"Hours\":1,\"Count\":1}", u.Target), 200)
	var grant struct {
		Share share
		Code  string
	}
	decode(data, &grant)
	link := "/api/share/" + grant.Share.ID
	call(public, "GET", link, nil, nil, 404)
	_, response = call(public, "POST", link, strings.NewReader(fmt.Sprintf("{\"Code\":%q}", grant.Code)), nil, 200)
	grantCookie := response.Cookies()[0]
	if !grantCookie.Secure || !grantCookie.HttpOnly {
		t.Fatal("unsafe public grant cookie")
	}
	headers := map[string]string{"Cookie": grantCookie.Name + "=" + grantCookie.Value}
	call(public, "HEAD", link, nil, headers, 200)
	call(public, "GET", link, nil, headers, 200)
	call(public, "GET", link, nil, headers, 404)

	request("DELETE", "/api/item?path="+url.QueryEscape(u.Target), "", 200)
	data, _ = request("GET", "/api/trash", "", 200)
	var trash []deleted
	decode(data, &trash)
	if len(trash) != 1 {
		t.Fatalf("expected one trashed item, got %v", trash)
	}
	request("POST", "/api/trash?id="+trash[0].ID, "", 200)
	request("GET", file(u.Target), "", 200)
	request("POST", "/api/upload", fmt.Sprintf("{\"Path\":\"private/too-big\",\"Digest\":%q,\"Size\":9223372036854775807}", hash), 507)

	incomplete := init("private/ongoing", len(fullFile))
	e.Drain()
	request("POST", "/api/upload", fmt.Sprintf("{\"Path\":\"private/new\",\"Digest\":%q,\"Size\":1}", hash), 503)
	call(lan, "PUT", "/api/upload?id="+incomplete.ID+"&offset=0", bytes.NewReader(fullFile[:chunkSize]),
		map[string]string{"Cookie": session}, 200)
}
