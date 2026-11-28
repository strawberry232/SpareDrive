package core

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestSelectionAndOwnerLogin(t *testing.T) {
	e, err := Start(Options{Directory: t.TempDir(), Password: "test-selection-password",
		LANAddress: "127.0.0.1:0", PublicAddress: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Stop)
	for name, content := range map[string]string{"visible/a.txt": "A", "visible/folder/b.txt": "B", "private/c.txt": "C"} {
		if err := e.store.root.MkdirAll(filepath.Dir(filepath.FromSlash(name)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := e.store.root.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.store.setPublic("visible", true); err != nil {
		t.Fatal(err)
	}
	var cookie *http.Cookie
	call := func(public bool, method, route, body, kind, origin string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://localhost"+route, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("X-SpareDrive", "1")
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", kind)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		e.serve(w, req, public, false)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, route, w.Code, status, w.Body)
		}
		return w
	}
	const jsonType = "application/json"
	const formType = "application/x-www-form-urlencoded"
	code, err := e.NewOwnerCode()
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]string{"Code": code})
	call(true, "POST", "/api/owner-login", string(payload), jsonType, "https://localhost", 401)
	call(false, "POST", "/api/owner-login", string(payload), jsonType, "http://elsewhere.example", 403)
	w := call(false, "POST", "/api/owner-login", string(payload), jsonType, "http://localhost", 200)
	cookie = w.Result().Cookies()[0]
	call(false, "POST", "/api/owner-login", string(payload), jsonType, "http://localhost", 401)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("invalid owner cookie")
	}
	expired, err := e.NewOwnerCode()
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.ownerExpires = time.Now().Add(-time.Second)
	e.mu.Unlock()
	payload, _ = json.Marshal(map[string]string{"Code": expired})
	call(false, "POST", "/api/owner-login", string(payload), jsonType, "http://localhost", 401)
	archiveForm := func(names string) string { return url.Values{"paths": {names}}.Encode() }
	call(true, "POST", "/api/archive", archiveForm(`["visible/a.txt"]`), formType, "https://other.example", 403)
	call(true, "POST", "/api/archive", archiveForm(`["private/c.txt","visible/a.txt"]`), formType, "https://localhost", 404)
	w = call(true, "POST", "/api/archive", archiveForm(`["visible/a.txt","visible/folder","visible/folder/b.txt"]`), formType, "https://localhost", 200)
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	actual := map[string]string{}
	for _, entry := range z.File {
		stream, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(stream)
		stream.Close()
		if err != nil {
			t.Fatal(err)
		}
		actual[entry.Name] = string(data)
	}
	if len(z.File) != 3 || actual["visible/a.txt"] != "A" || actual["visible/folder/b.txt"] != "B" {
		t.Fatalf("unexpected ZIP entries: %+v", actual)
	}
	const items = `{"Paths":["visible/folder","visible/folder/b.txt","visible/a.txt","visible/missing"]}`
	call(true, "DELETE", "/api/items", items, jsonType, "https://localhost", 401)
	w = call(false, "DELETE", "/api/items", items, jsonType, "http://localhost", 200)
	var result struct {
		Removed []string
		Failed  map[string]string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || len(result.Removed) != 2 || result.Failed["visible/missing"] == "" {
		t.Fatalf("unexpected recycle result: %+v, %v", result, err)
	}
	trash, err := e.store.trash()
	if err != nil || len(trash) != 2 {
		t.Fatalf("unexpected trash list: %+v, %v", trash, err)
	}
}

func TestSharedStoreAndTrashRetention(t *testing.T) {
	stateDir, shared := filepath.Join(t.TempDir(), "state"), t.TempDir()
	s, err := openStoreAt(stateDir, shared)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := os.Mkdir(filepath.Join(shared, "sample"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"old", "recent"} {
		if err := s.root.WriteFile("sample/"+name, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.recycle("sample/" + name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec("UPDATE trash SET removed=? WHERE path='sample/old'", time.Now().Add(-8*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := s.cleanTrash(); err != nil {
		t.Fatal(err)
	}
	if entries, err := s.trash(); err != nil || len(entries) != 2 {
		t.Fatalf("manual policy deleted items: %+v, %v", entries, err)
	}
	s.trashRetention = 7 * 24 * time.Hour
	if err := s.cleanTrash(); err != nil {
		t.Fatal(err)
	}
	if entries, err := s.trash(); err != nil || len(entries) != 1 || entries[0].Path != "sample/recent" {
		t.Fatalf("unexpected retained entries: %+v, %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "state.sqlite")); err != nil {
		t.Fatal(err)
	}
}

func TestStaticCompressionAndCaching(t *testing.T) {
	get := func(route, encoding, tag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, route, nil)
		req.Header.Set("Accept-Encoding", encoding)
		req.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		if err := static(w, req); err != nil {
			t.Fatal(err)
		}
		return w
	}
	home := get("/", "", "")
	match := regexp.MustCompile(`/assets/[0-9a-f]{64}/app\.js`).FindString(home.Body.String())
	if match == "" || home.Header().Get("Cache-Control") != "no-cache" {
		t.Fatal("HTML does not reference versioned scripts")
	}
	plain := get(match, "gzip;q=0, *;q=1", "")
	gzipped := get(match, "gzip", "")
	if plain.Header().Get("Content-Encoding") != "" || gzipped.Header().Get("Content-Encoding") != "gzip" ||
		gzipped.Header().Get("Vary") != "Accept-Encoding" || !strings.Contains(gzipped.Header().Get("Cache-Control"), "immutable") ||
		gzipped.Header().Get("ETag") == plain.Header().Get("ETag") {
		t.Fatal("unexpected compression or cache headers")
	}
	reader, err := gzip.NewReader(gzipped.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil || !bytes.Equal(data, plain.Body.Bytes()) {
		t.Fatal("compressed asset differs")
	}
	if response := get(match, "gzip", gzipped.Header().Get("ETag")); response.Code != 304 {
		t.Fatalf("conditional static request returned %d", response.Code)
	}
}
