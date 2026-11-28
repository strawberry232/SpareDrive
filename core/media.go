package core

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

func (e *Engine) thumb(w http.ResponseWriter, r *http.Request, public, admin bool) error {
	if e.thumbnail == nil {
		return missing
	}
	name := r.URL.Query().Get("path")
	s := e.store
	s.mu.Lock()
	if err := s.allowed(name, admin); err != nil {
		s.mu.Unlock()
		return err
	}
	info, err := s.stat(name)
	s.mu.Unlock()
	kind, _ := previewType(name)
	if err != nil || !info.Mode().IsRegular() || kind != "image" && kind != "video" {
		return missing
	}
	key := sha256.Sum256(fmt.Appendf(nil, "%s:%d:%d", name, info.Size(), info.ModTime().UnixNano()))
	dir := filepath.Join(s.base, ".thumbs")
	cached := filepath.Join(dir, hex.EncodeToString(key[:])+".webp")
	if _, err := os.Stat(cached); err != nil {
		if e.guard.Load() {
			return paused
		}
		if err := s.capacity(256 << 10); err != nil {
			return err
		}
		select {
		case e.thumbnailSlots <- struct{}{}:
			defer func() { <-e.thumbnailSlots }()
		default:
			return problem{429, "缩略图生成中"}
		}
		if _, err := os.Stat(cached); err != nil {
			temp, err := os.CreateTemp(dir, "webp-")
			if err != nil {
				return err
			}
			temp.Close()
			dest := temp.Name()
			defer os.Remove(dest)
			if !e.thumbnail(filepath.Join(s.files, filepath.FromSlash(name)), dest, kind == "video") {
				return missing
			}
			if err := os.Rename(dest, cached); err != nil {
				return err
			}
		}
	}
	s.mu.Lock()
	if err := s.allowed(name, admin); err != nil {
		s.mu.Unlock()
		return err
	}
	current, err := s.stat(name)
	s.mu.Unlock()
	if err != nil || !os.SameFile(info, current) || info.ModTime() != current.ModTime() || info.Size() != current.Size() {
		return missing
	}
	f, err := os.Open(cached)
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/webp")
	http.ServeContent(w, r, "thumb.webp", info.ModTime(), f)
	return nil
}

func (e *Engine) shared(w http.ResponseWriter, r *http.Request, public bool) error {
	id := strings.TrimPrefix(r.URL.Path, "/api/share/")
	base := "/api/share/" + id
	grant := "share:" + id
	s := e.store
	if !validToken(id, 32) {
		return missing
	}
	if r.Method == http.MethodPost {
		if !sameOrigin(r, public) {
			return problem{403, "请求来源无效"}
		}
		var body struct{ Code string }
		if err := readJSON(w, r, &body); err != nil {
			return err
		}
		e.mu.Lock()
		client := e.clientLocked(r, public)
		if client == nil || client.shares >= 12 {
			e.mu.Unlock()
			return problem{429, "尝试次数过多，请稍后再试"}
		}
		client.shares++
		e.mu.Unlock()
		s.mu.Lock()
		item, expected, file, err := s.shareFile(id)
		s.mu.Unlock()
		if err != nil {
			return err
		}
		file.Close()
		if !hmac.Equal(expected, verifier(id, body.Code)) {
			return problem{403, "提取码错误"}
		}
		e.mu.Lock()
		client.shares--
		e.mu.Unlock()
		ttl := 5 * time.Minute
		http.SetCookie(w, &http.Cookie{Name: "sparedrive_share", Value: e.sign(grant, time.Now().Add(ttl).Unix()), Path: base, HttpOnly: true, Secure: public, SameSite: http.SameSiteStrictMode, MaxAge: int(ttl.Seconds())})
		jsonReply(w, map[string]any{"Name": path.Base(item.Path), "Size": item.Size})
		return nil
	}
	cookie, err := r.Cookie("sparedrive_share")
	if err != nil || !e.validSignature(grant, cookie.Value) {
		return missing
	}
	limit, release, ok := e.downloadGate(r, public, true)
	if !ok {
		return problem{429, "当前下载过多"}
	}
	defer release()
	s.mu.Lock()
	item, _, file, err := s.shareFile(id)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	defer file.Close()
	if r.Method == http.MethodGet {
		err = s.countDownload(id)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if r.Method == http.MethodGet {
		defer e.transfer()()
	}
	setFileHeaders(w, path.Base(item.Path), "attachment", "application/octet-stream")
	r = r.Clone(r.Context())
	for _, name := range []string{"Range", "If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since", "If-Range"} {
		r.Header.Del(name)
	}
	http.ServeContent(e.writer(w, r, limit), r, path.Base(item.Path), time.Unix(0, item.Modified), file)
	return nil
}
