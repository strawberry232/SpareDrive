package core

import (
	"archive/zip"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

const (
	selectionLimit = 200
	selectionBytes = 2 << 20
)

func selectedPaths(names []string) ([]string, error) {
	if len(names) == 0 || len(names) > selectionLimit {
		return nil, problem{400, "每次可选择 1–200 个项目"}
	}
	all := make(map[string]bool, len(names))
	for _, name := range names {
		if !validPath(name) {
			return nil, invalid
		}
		all[name] = true
	}
	result := make([]string, 0, len(all))
	seen := make(map[string]bool, len(all))
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		covered := false
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if all[parent] {
				covered = true
				break
			}
		}
		if !covered {
			result = append(result, name)
		}
	}
	return result, nil
}

func (e *Engine) recycleSelection(w http.ResponseWriter, r *http.Request) error {
	var body struct{ Paths []string }
	if err := readJSONLimit(w, r, &body, selectionBytes); err != nil {
		return err
	}
	names, err := selectedPaths(body.Paths)
	if err != nil {
		return err
	}
	removed := make([]string, 0, len(names))
	failed := map[string]string{}
	e.store.mu.Lock()
	for _, name := range names {
		if err := e.store.recycle(name); err != nil {
			failed[name] = report(err).message
		} else {
			removed = append(removed, name)
		}
	}
	e.store.mu.Unlock()
	jsonReply(w, map[string]any{"Removed": removed, "Failed": failed})
	return nil
}

func (e *Engine) archive(w http.ResponseWriter, r *http.Request, public, admin bool) error {
	origin := r.Header.Get("Origin")
	if origin != requestOrigin(r, public) && !((origin == "" || origin == "null") && r.Header.Get("Sec-Fetch-Site") == "same-origin") {
		return problem{403, "请求来源无效"}
	}
	r.Body = http.MaxBytesReader(w, r.Body, selectionBytes)
	if err := r.ParseForm(); err != nil {
		return invalid
	}
	var selection []string
	if err := json.Unmarshal([]byte(r.PostForm.Get("paths")), &selection); err != nil {
		return invalid
	}
	names, err := selectedPaths(selection)
	if err != nil {
		return err
	}
	s := e.store
	s.mu.Lock()
	for _, name := range selection {
		if err := s.allowed(name, admin); err != nil {
			s.mu.Unlock()
			return err
		}
		if _, err := s.stat(name); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	s.mu.Unlock()
	select {
	case e.archiveSlots <- struct{}{}:
		defer func() { <-e.archiveSlots }()
	default:
		return problem{429, "打包任务过多，请稍后重试"}
	}
	limit, release, ok := e.downloadGate(r, public, !admin)
	if !ok {
		return problem{429, "当前下载过多"}
	}
	defer release()
	defer e.transfer()()
	archiveName := "SpareDrive.zip"
	prefix := ""
	if len(names) == 1 {
		archiveName = path.Base(names[0]) + ".zip"
		prefix = strings.TrimSuffix(names[0], path.Base(names[0]))
	}
	setFileHeaders(w, archiveName, "attachment", "application/zip")
	z := zip.NewWriter(e.writer(w, r, limit))
	for _, name := range names {
		err := fs.WalkDir(s.root.FS(), name, func(item string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !validName(entry.Name()) || (!entry.IsDir() && !entry.Type().IsRegular()) {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			return s.archiveEntry(r, z, item, strings.TrimPrefix(item, prefix), admin)
		})
		if err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	if err := z.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
	return nil
}

func (s *store) archiveEntry(r *http.Request, z *zip.Writer, name, entryName string, admin bool) error {
	if err := r.Context().Err(); err != nil {
		return err
	}
	s.mu.Lock()
	if err := s.allowed(name, admin); err != nil {
		s.mu.Unlock()
		return err
	}
	info, err := s.stat(name)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	var file *os.File
	if !info.IsDir() {
		file, err = s.root.Open(name)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if file != nil {
		defer file.Close()
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = entryName
	header.Method = zip.Store
	if info.IsDir() {
		header.Name += "/"
	}
	writer, err := z.CreateHeader(header)
	if err != nil || file == nil {
		return err
	}
	_, err = io.CopyN(writer, uploadReader{r.Context(), file}, info.Size())
	return err
}
