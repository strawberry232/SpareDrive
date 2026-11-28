package core

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

type webFile struct {
	data, compressed []byte
	etag, gzipETag   string
	contentType      string
	immutable        bool
}

var webFiles = sync.OnceValue(loadWebFiles)

func loadWebFiles() map[string]webFile {
	files := map[string]webFile{}
	html := string(readAsset("index.html"))
	for _, name := range []string{"style.css", "sha256.js", "app.js"} {
		resource := makeWebFile(name, readAsset(name))
		files[name] = resource
		versioned := "assets/" + strings.Trim(resource.etag, "\"") + "/" + name
		resource.immutable = true
		files[versioned] = resource
		html = strings.ReplaceAll(html, "\"/"+name+"\"", "\"/"+versioned+"\"")
	}
	files["index.html"] = makeWebFile("index.html", []byte(html))
	files["SHA256-LICENSE"] = makeWebFile("SHA256-LICENSE", readAsset("SHA256-LICENSE"))
	return files
}

func readAsset(name string) []byte {
	data, err := assets.ReadFile("web/" + name)
	if err != nil {
		panic(err)
	}
	return data
}

func makeWebFile(name string, data []byte) webFile {
	var compressed bytes.Buffer
	zip := gzip.NewWriter(&compressed)
	zip.Write(data)
	zip.Close()
	kind := mime.TypeByExtension(path.Ext(name))
	if kind == "" {
		kind = "text/plain; charset=utf-8"
	}
	return webFile{
		data: data, compressed: compressed.Bytes(), contentType: kind,
		etag:     fmt.Sprintf("\"%x\"", sha256.Sum256(data)),
		gzipETag: fmt.Sprintf("\"%x\"", sha256.Sum256(compressed.Bytes())),
	}
}

func acceptsGzip(header string) bool {
	wildcard := false
	for _, encoding := range strings.Split(header, ",") {
		name, parameters, _ := strings.Cut(encoding, ";")
		name = strings.ToLower(strings.TrimSpace(name))
		quality := 1.0
		for _, parameter := range strings.Split(parameters, ";") {
			key, value, _ := strings.Cut(parameter, "=")
			if strings.EqualFold(strings.TrimSpace(key), "q") {
				quality, _ = strconv.ParseFloat(strings.TrimSpace(value), 64)
			}
		}
		if name == "gzip" {
			return quality > 0 && quality <= 1
		}
		if name == "*" {
			wildcard = quality > 0 && quality <= 1
		}
	}
	return wildcard
}

func static(w http.ResponseWriter, r *http.Request) error {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" || strings.HasPrefix(name, "s/") {
		name = "index.html"
	}
	file, ok := webFiles()[name]
	if !ok {
		return missing
	}
	h := w.Header()
	h.Set("Cache-Control", "no-cache")
	if file.immutable {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	if name == "index.html" {
		h.Set("Referrer-Policy", "same-origin")
	}
	h.Set("Content-Type", file.contentType)
	h.Set("Vary", "Accept-Encoding")
	data, etag := file.data, file.etag
	if len(file.compressed) < len(data) && acceptsGzip(r.Header.Get("Accept-Encoding")) {
		h.Set("Content-Encoding", "gzip")
		data, etag = file.compressed, file.gzipETag
	}
	h.Set("ETag", etag)
	http.ServeContent(w, r, path.Base(name), time.Time{}, bytes.NewReader(data))
	return nil
}
