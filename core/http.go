package core

import (
	"crypto/hmac"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"time"
)

//go:embed web/*
var assets embed.FS

const (
	adminCookie = "sparedrive_admin"
	LocalName   = "sparedrive.local"
)

func jsonReply(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(value)
}

func fail(w http.ResponseWriter, p problem) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(p.code)
	json.NewEncoder(w).Encode(map[string]string{"error": p.message})
}

func readJSON(w http.ResponseWriter, r *http.Request, target any) error {
	return readJSONLimit(w, r, target, 8192)
}

func readJSONLimit(w http.ResponseWriter, r *http.Request, target any, limit int64) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return invalid
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return invalid
	}
	return nil
}

func (e *Engine) serve(w http.ResponseWriter, r *http.Request, public, proxied bool) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'self'; form-action 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if key := e.frpProxyKey.Load(); proxied && key != nil {
		address, ok := frpVisitor(r, key)
		if !ok {
			fail(w, problem{403, "FRP 网关验证失败"})
			return
		}
		r = r.Clone(r.Context())
		r.RemoteAddr = net.JoinHostPort(address.String(), "0")
		r.Header.Del("CF-Connecting-IP")
		r.Header.Del("X-SpareDrive-Proxy-Key")
		r.Header.Del("X-SpareDrive-Client-IP")
	}
	if !public && (!validHost(r.Host) || r.Header.Get("CF-Connecting-IP") != "" || r.Header.Get("CF-Ray") != "") {
		fail(w, problem{421, "请通过设备局域网地址打开"})
		return
	}
	if !e.serving(w, r) {
		return
	}
	defer e.endRequest()
	isRead := r.Method == http.MethodGet || r.Method == http.MethodHead
	admin := false
	if !public {
		cookie, err := r.Cookie(adminCookie)
		admin = err == nil && e.validSignature("admin", cookie.Value)
	}
	route := r.URL.Path
	var err error
	switch {
	case route == "/api/info" && isRead:
		portals := map[string]any{"Admin": admin, "Public": public}
		if admin {
			if free, err := freeBytes(e.store.files); err == nil {
				portals["Free"] = free
			}
			portals["PublicURL"], _ = e.publicURL.Load().(string)
			portals["Reserve"] = reserve
			portals["TrashDays"] = int(e.store.trashRetention / (24 * time.Hour))
		}
		jsonReply(w, portals)
	case route == "/api/partitions" && isRead:
		err = e.readPartitions(w, admin)
	case route == "/api/list" && isRead:
		err = e.readList(w, r, admin)
	case route == "/api/file" && isRead:
		err = e.file(w, r, public, admin)
	case route == "/api/archive" && r.Method == http.MethodPost:
		err = e.archive(w, r, public, admin)
	case route == "/api/thumb" && isRead:
		err = e.thumb(w, r, public, admin)
	case strings.HasPrefix(route, "/api/share/") && (isRead || r.Method == http.MethodPost):
		err = e.shared(w, r, public)
	case route == "/api/login" && !public && r.Method == http.MethodPost:
		if !sameOrigin(r, false) {
			err = problem{403, "请求来源无效"}
		} else {
			err = e.login(w, r)
		}
	case route == "/api/owner-login" && !public && r.Method == http.MethodPost:
		err = e.ownerLogin(w, r)
	case strings.HasPrefix(route, "/api/"):
		if !admin {
			err = problem{401, "请在局域网登录管理员"}
			break
		}
		if !isRead && !sameOrigin(r, false) {
			err = problem{403, "请求来源无效"}
			break
		}
		err = e.manage(w, r)
	case isRead:
		err = static(w, r)
	default:
		err = missing
	}
	if err != nil {
		fail(w, report(err))
	}
}

func frpVisitor(r *http.Request, key *[sha256.Size]byte) (netip.Addr, bool) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer, _ := netip.ParseAddr(host)
	provided := sha256.Sum256([]byte(r.Header.Get("X-SpareDrive-Proxy-Key")))
	visitor, err := netip.ParseAddr(r.Header.Get("X-SpareDrive-Client-IP"))
	return visitor.Unmap(), peer.Unmap().IsLoopback() && hmac.Equal(provided[:], key[:]) &&
		err == nil && visitor.Zone() == "" && !visitor.IsUnspecified() && !visitor.IsMulticast()
}

func validHost(authority string) bool {
	host, _, err := net.SplitHostPort(authority)
	if err != nil {
		host = authority
	}
	if strings.EqualFold(host, LocalName) || strings.EqualFold(host, "k30drive.local") || strings.EqualFold(host, "localhost") {
		return true
	}
	_, err = netip.ParseAddr(host)
	return err == nil
}

func sameOrigin(r *http.Request, public bool) bool {
	if r.Header.Get("X-SpareDrive") != "1" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	return origin == requestOrigin(r, public)
}

func requestOrigin(r *http.Request, public bool) string {
	if public {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

func (e *Engine) login(w http.ResponseWriter, r *http.Request) error {
	var body struct{ Password string }
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	e.mu.Lock()
	client := e.clientLocked(r, false)
	if client == nil || client.logins >= 6 {
		e.mu.Unlock()
		return problem{429, "尝试次数过多，请稍后再试"}
	}
	password := sha256.Sum256([]byte(body.Password))
	ok := hmac.Equal(password[:], e.password[:])
	if !ok {
		client.logins++
	} else {
		client.logins = 0
	}
	e.mu.Unlock()
	if !ok {
		return problem{401, "管理员口令错误"}
	}
	e.setAdminSession(w)
	return nil
}

func (e *Engine) setAdminSession(w http.ResponseWriter) {
	const ttl = 12 * time.Hour
	http.SetCookie(w, &http.Cookie{Name: adminCookie, Value: e.sign("admin", time.Now().Add(ttl).Unix()), Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: int(ttl.Seconds())})
	jsonReply(w, map[string]bool{"ok": true})
}

func (e *Engine) readPartitions(w http.ResponseWriter, admin bool) error {
	e.store.mu.Lock()
	data, err := e.store.partitions(admin)
	e.store.mu.Unlock()
	if err != nil {
		return err
	}
	jsonReply(w, data)
	return nil
}

func (e *Engine) readList(w http.ResponseWriter, r *http.Request, admin bool) error {
	query := r.URL.Query()
	if len(query.Get("q")) > 240 {
		return invalid
	}
	e.store.mu.Lock()
	list, err := e.store.list(query.Get("path"), query.Get("q"), admin, e.thumbnail != nil)
	e.store.mu.Unlock()
	if err != nil {
		return err
	}
	jsonReply(w, list)
	return nil
}

func previewType(name string) (string, string) {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image", "image/jpeg"
	case ".png":
		return "image", "image/png"
	case ".gif":
		return "image", "image/gif"
	case ".webp":
		return "image", "image/webp"
	case ".bmp":
		return "image", "image/bmp"
	case ".avif":
		return "image", "image/avif"
	case ".mp4", ".m4v":
		return "video", "video/mp4"
	case ".webm":
		return "video", "video/webm"
	case ".ogg", ".oga":
		return "audio", "audio/ogg"
	case ".ogv":
		return "video", "video/ogg"
	case ".m4a":
		return "audio", "audio/mp4"
	case ".mp3":
		return "audio", "audio/mpeg"
	case ".flac":
		return "audio", "audio/flac"
	case ".wav":
		return "audio", "audio/wav"
	case ".pdf":
		return "pdf", "application/pdf"
	case ".md", ".markdown":
		return "markdown", "text/plain; charset=utf-8"
	case ".txt", ".log", ".csv", ".tsv", ".json", ".yaml", ".yml", ".toml", ".xml", ".ini", ".py", ".go", ".js", ".ts", ".css", ".java", ".kt", ".c", ".cpp", ".h", ".rs", ".sh", ".sql":
		return "text", "text/plain; charset=utf-8"
	}
	return "", ""
}

func (e *Engine) file(w http.ResponseWriter, r *http.Request, public, admin bool) error {
	query := r.URL.Query()
	name := query.Get("path")
	e.store.mu.Lock()
	err := e.store.allowed(name, admin)
	if err != nil {
		e.store.mu.Unlock()
		return err
	}
	info, err := e.store.stat(name)
	if err != nil || !info.Mode().IsRegular() {
		e.store.mu.Unlock()
		return missing
	}
	f, err := e.store.root.Open(name)
	e.store.mu.Unlock()
	if err != nil {
		return err
	}
	defer f.Close()

	disposition, content := "attachment", "application/octet-stream"
	if query.Get("preview") == "1" {
		kind, mimeType := previewType(name)
		if kind == "" {
			return problem{415, "此文件类型仅支持下载"}
		}
		disposition, content = "inline", mimeType
	}
	limit, release, ok := e.downloadGate(r, public, !admin)
	if !ok {
		return problem{429, "当前下载过多"}
	}
	defer release()
	if r.Method == http.MethodGet {
		defer e.transfer()()
	}
	setFileHeaders(w, path.Base(name), disposition, content)
	w.Header().Set("ETag", strconv.Quote(strconv.FormatInt(info.ModTime().UnixNano(), 16)+"-"+strconv.FormatInt(info.Size(), 16)))
	http.ServeContent(e.writer(w, r, limit), r, path.Base(name), info.ModTime(), f)
	return nil
}

func setFileHeaders(w http.ResponseWriter, name, disposition, content string) {
	h := w.Header()
	h.Set("Content-Type", content)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'self'")
}

func (e *Engine) manage(w http.ResponseWriter, r *http.Request) error {
	method, route := r.Method, r.URL.Path
	q := r.URL.Query()
	s := e.store
	if route == "/api/upload" {
		return e.uploadRequest(w, r)
	}
	if route == "/api/items" && method == http.MethodDelete {
		return e.recycleSelection(w, r)
	}
	if route == "/api/logout" && method == http.MethodPost {
		http.SetCookie(w, &http.Cookie{Name: adminCookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		jsonReply(w, map[string]bool{"ok": true})
		return nil
	}
	var body struct {
		Path, Name   string
		Public       bool
		Hours, Count int
	}
	if method == http.MethodPatch || method == http.MethodPost && route != "/api/trash" {
		if err := readJSON(w, r, &body); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	switch {
	case route == "/api/folder" && method == http.MethodPost:
		err = s.mkdir(body.Path)
	case route == "/api/folder" && method == http.MethodPatch:
		err = s.setPublic(body.Path, body.Public)
	case route == "/api/item" && method == http.MethodPatch:
		err = s.move(body.Path, body.Name)
	case route == "/api/item" && method == http.MethodDelete:
		err = s.recycle(q.Get("path"))
	case route == "/api/trash" && method == http.MethodGet:
		var data []deleted
		data, err = s.trash()
		if err == nil {
			jsonReply(w, data)
			return nil
		}
	case route == "/api/trash" && (method == http.MethodPost || method == http.MethodDelete):
		err = s.recover(q.Get("id"), method == http.MethodDelete)
	case route == "/api/shares" && method == http.MethodGet:
		var data []share
		data, err = s.shares()
		if err == nil {
			jsonReply(w, data)
			return nil
		}
	case route == "/api/shares" && method == http.MethodPost:
		x, code, err := s.createShare(body.Path, body.Hours, body.Count)
		if err != nil {
			return err
		}
		jsonReply(w, map[string]any{"Share": x, "Code": code})
		return nil
	case route == "/api/shares" && method == http.MethodDelete:
		_, err = s.db.Exec("DELETE FROM shares WHERE id=?", q.Get("id"))
	default:
		return missing
	}
	if err != nil {
		return err
	}
	jsonReply(w, map[string]bool{"ok": true})
	return nil
}

func (e *Engine) uploadRequest(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	id := q.Get("id")
	if r.Method != http.MethodDelete && e.guard.Load() {
		return paused
	}
	select {
	case e.workSlots <- struct{}{}:
		defer func() { <-e.workSlots }()
	default:
		return problem{429, "上传任务过多，请稍后重试"}
	}
	s := e.store
	var u upload
	var err error
	switch r.Method {
	case http.MethodPost:
		if id == "" {
			var body struct {
				Path, Digest string
				Size         int64
			}
			if err := readJSON(w, r, &body); err != nil {
				return err
			}
			s.mu.Lock()
			u, err = s.initUpload(body.Path, body.Digest, body.Size)
			s.mu.Unlock()
		} else {
			defer e.transfer()()
			u, err = s.finishUpload(r.Context(), id)
		}
	case http.MethodPut:
		defer e.transfer()()
		offset, err := strconv.ParseInt(q.Get("offset"), 10, 64)
		if err != nil {
			return invalid
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, chunkSize))
		if err != nil {
			var limit *http.MaxBytesError
			if errors.As(err, &limit) {
				return problem{413, "分片不可超过 1 MiB"}
			}
			return invalid
		}
		e.up.Add(int64(len(data)))
		s.mu.Lock()
		u, err = s.writeChunk(id, offset, data)
		s.mu.Unlock()
		if err != nil {
			return err
		}
		e.touchUpload(u.ID, false)
		jsonReply(w, u)
		return nil
	case http.MethodDelete:
		s.mu.Lock()
		err = s.removeUpload(id)
		s.mu.Unlock()
		if err != nil {
			return err
		}
		e.touchUpload(id, true)
		jsonReply(w, map[string]bool{"ok": true})
		return nil
	case http.MethodGet:
		if id == "" {
			s.mu.Lock()
			rows, err := s.db.Query("SELECT " + uploadFields + " FROM uploads WHERE complete=0 ORDER BY touched DESC")
			s.mu.Unlock()
			if err != nil {
				return err
			}
			defer rows.Close()
			list := []upload{}
			for rows.Next() {
				var item upload
				if err := rows.Scan(&item.ID, &item.Target, &item.Size, &item.Offset, &item.Digest, &item.Complete); err != nil {
					return err
				}
				list = append(list, item)
			}
			if err := rows.Err(); err != nil {
				return err
			}
			jsonReply(w, list)
			return nil
		}
		u, err = s.upload(id)
	default:
		return missing
	}
	if err != nil {
		return err
	}
	if r.Method == http.MethodPost {
		e.touchUpload(u.ID, u.Complete)
	}
	jsonReply(w, u)
	return nil
}
