package core

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "github.com/ncruces/go-sqlite3/driver"
)

const (
	chunkSize     = 1 << 20
	reserve       = 12 << 30
	chunkLifetime = 24 * time.Hour
)

type problem struct {
	code    int
	message string
}

func (p problem) Error() string { return p.message }

var (
	missing  = problem{404, "文件或分区不存在"}
	conflict = problem{409, "同名项目已存在"}
	invalid  = problem{400, "路径或参数无效"}
	full     = problem{507, "可用空间不足，需保留 12 GiB"}
	paused   = problem{503, "设备保护已暂停上传"}
)

type store struct {
	root           *os.Root
	db             *sql.DB
	base           string
	files          string
	trashRetention time.Duration
	mu             sync.Mutex
}

func openStore(base string) (*store, error) {
	return openStoreAt(base, "")
}

func openStoreAt(base, files string) (*store, error) {
	base, err := filepath.Abs(base)
	if err != nil {
		return nil, err
	}
	if files == "" {
		files = filepath.Join(base, "files")
	}
	files, err = filepath.Abs(files)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{filepath.Join(files, ".trash"), filepath.Join(files, ".chunks"), filepath.Join(base, ".thumbs")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(files)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", filepath.Join(base, "state.sqlite"))
	if err != nil {
		root.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &store{root: root, db: db, base: base, files: files}
	for _, stmt := range []string{
		"CREATE TABLE IF NOT EXISTS partitions (name TEXT PRIMARY KEY, public INTEGER NOT NULL DEFAULT 0)",
		"CREATE TABLE IF NOT EXISTS trash (id TEXT PRIMARY KEY, path TEXT NOT NULL, removed INTEGER NOT NULL)",
		"CREATE TABLE IF NOT EXISTS uploads (id TEXT PRIMARY KEY, target TEXT NOT NULL UNIQUE, size INTEGER NOT NULL, offset INTEGER NOT NULL DEFAULT 0, touched INTEGER NOT NULL, digest TEXT NOT NULL, complete INTEGER NOT NULL DEFAULT 0)",
		"CREATE TABLE IF NOT EXISTS shares (id TEXT PRIMARY KEY, path TEXT NOT NULL, verifier BLOB NOT NULL, expires INTEGER NOT NULL, remaining INTEGER NOT NULL, size INTEGER NOT NULL, modified INTEGER NOT NULL)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			s.close()
			return nil, err
		}
	}
	return s, nil
}

func (s *store) close() { s.db.Close(); s.root.Close() }

func validName(name string) bool {
	if !utf8.ValidString(name) || len(name) == 0 || len(name) > 240 || strings.HasPrefix(name, ".") ||
		strings.TrimSpace(name) != name || strings.HasSuffix(name, ".") ||
		strings.ContainsAny(name, "\\/:*?\"<>|") {
		return false
	}
	for _, c := range name {
		if c < 32 || c == 127 {
			return false
		}
	}
	first := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	switch first {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return false
	}
	return true
}

func validPath(name string) bool {
	if len(name) == 0 || len(name) > 2048 {
		return false
	}
	for _, segment := range strings.Split(name, "/") {
		if !validName(segment) {
			return false
		}
	}
	return true
}

func (s *store) stat(name string) (fs.FileInfo, error) {
	if !validPath(name) {
		return nil, missing
	}
	// Check each component for symlinks. os.Root also confines the actual open
	// to the storage root if a filesystem entry changes concurrently.
	prefix := ""
	var info fs.FileInfo
	for _, segment := range strings.Split(name, "/") {
		prefix = path.Join(prefix, segment)
		next, err := s.root.Lstat(prefix)
		if err != nil || next.Mode()&fs.ModeSymlink != 0 {
			return nil, missing
		}
		info = next
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, missing
	}
	return info, nil
}

func (s *store) allowed(name string, admin bool) error {
	if !validPath(name) {
		return missing
	}
	part := strings.SplitN(name, "/", 2)[0]
	info, err := s.root.Lstat(part)
	if err != nil || !info.IsDir() {
		return missing
	}
	if admin {
		return nil
	}
	var public bool
	err = s.db.QueryRow("SELECT public FROM partitions WHERE name=?", part).Scan(&public)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !public {
		return missing
	}
	return err
}

type partition struct {
	Name   string
	Public bool
}

func (s *store) partitions(admin bool) ([]partition, error) {
	items := []partition{}
	dirs, err := fs.ReadDir(s.root.FS(), ".")
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query("SELECT name FROM partitions WHERE public=1")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	visibility := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		visibility[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, item := range dirs {
		name := item.Name()
		if validName(name) && item.IsDir() && (admin || visibility[name]) {
			items = append(items, partition{name, visibility[name]})
		}
	}
	return items, nil
}

type entry struct {
	Name     string
	Path     string
	Dir      bool
	Size     int64
	Modified time.Time
	Preview  string
	Thumb    bool
}

func record(name string, info fs.FileInfo, thumbs bool) entry {
	kind, _ := previewType(name)
	if info.IsDir() {
		kind = ""
	}
	return entry{path.Base(name), name, info.IsDir(), info.Size(), info.ModTime(), kind, thumbs && (kind == "image" || kind == "video")}
}

func (s *store) list(name, query string, admin, thumbs bool) ([]entry, error) {
	result := []entry{}
	if name != "" {
		if err := s.allowed(name, admin); err != nil {
			return nil, err
		}
		info, err := s.stat(name)
		if err != nil || !info.IsDir() {
			return nil, missing
		}
	}
	if name != "" && query == "" {
		items, err := fs.ReadDir(s.root.FS(), name)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if !validName(item.Name()) {
				continue
			}
			itemPath := path.Join(name, item.Name())
			if info, err := s.stat(itemPath); err == nil {
				result = append(result, record(itemPath, info, thumbs))
			}
		}
		return result, nil
	}
	if query == "" {
		return result, nil
	}
	var roots []string
	if name == "" {
		parts, err := s.partitions(admin)
		if err != nil {
			return nil, err
		}
		for _, p := range parts {
			roots = append(roots, p.Name)
		}
	} else {
		roots = []string{name}
	}
	query = strings.ToLower(query)
	visited := 0
	for _, dir := range roots {
		err := fs.WalkDir(s.root.FS(), dir, func(name string, item fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			visited++
			if visited > 50000 || len(result) >= 1000 {
				return fs.SkipAll
			}
			if !validName(item.Name()) {
				if item.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if strings.Contains(strings.ToLower(name), query) {
				if info, err := s.stat(name); err == nil {
					result = append(result, record(name, info, thumbs))
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if visited > 50000 || len(result) >= 1000 {
			break
		}
	}
	return result, nil
}

func absent(root *os.Root, name string) error {
	_, err := root.Lstat(name)
	if err == nil {
		return conflict
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (s *store) capacity(need int64) error {
	free, err := freeBytes(s.files)
	if err != nil {
		return err
	}
	if free < reserve || need > free-reserve {
		return full
	}
	return nil
}

func (s *store) mkdir(name string) error {
	if !validPath(name) {
		return invalid
	}
	if parent := path.Dir(name); parent != "." {
		info, err := s.stat(parent)
		if err != nil || !info.IsDir() {
			return missing
		}
	} else {
		if err := absent(s.root, name); err != nil {
			return err
		}
		// Clear any legacy state before creating a new partition.
		if _, err := s.db.Exec("DELETE FROM partitions WHERE name=?", name); err != nil {
			return err
		}
	}
	if err := s.capacity(4096); err != nil {
		return err
	}
	err := s.root.Mkdir(name, 0700)
	if errors.Is(err, fs.ErrExist) {
		return conflict
	}
	return err
}

func (s *store) setPublic(name string, public bool) error {
	if !validName(name) {
		return invalid
	}
	info, err := s.stat(name)
	if err != nil || !info.IsDir() {
		return missing
	}
	_, err = s.db.Exec("INSERT INTO partitions(name,public) VALUES(?,?) ON CONFLICT(name) DO UPDATE SET public=excluded.public", name, public)
	return err
}

func (s *store) revokeUnder(name string) error {
	_, err := s.db.Exec("DELETE FROM shares WHERE path=? OR substr(path,1,length(?)+1)=? || '/'", name, name, name)
	return err
}

func (s *store) move(name, newName string) error {
	if !validName(newName) {
		return invalid
	}
	if _, err := s.stat(name); err != nil {
		return err
	}
	dest := path.Join(path.Dir(name), newName)
	if name == dest {
		return nil
	}
	if err := absent(s.root, dest); err != nil {
		return err
	}
	if err := s.revokeUnder(name); err != nil {
		return err
	}
	if path.Dir(name) == "." {
		var wasPublic bool
		if err := s.db.QueryRow("SELECT public FROM partitions WHERE name=?", name).Scan(&wasPublic); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := s.db.Exec("DELETE FROM partitions WHERE name IN (?,?)", name, dest); err != nil {
			return err
		}
		if err := s.root.Rename(name, dest); err != nil {
			return err
		}
		return s.setPublic(dest, wasPublic)
	}
	return s.root.Rename(name, dest)
}

type deleted struct {
	ID      string
	Path    string
	Removed int64
}

func (s *store) recycle(name string) error {
	if _, err := s.stat(name); err != nil {
		return err
	}
	if err := s.revokeUnder(name); err != nil {
		return err
	}
	if path.Dir(name) == "." {
		if _, err := s.db.Exec("DELETE FROM partitions WHERE name=?", name); err != nil {
			return err
		}
	}
	id := token(18)
	if _, err := s.db.Exec("INSERT INTO trash(id,path,removed) VALUES(?,?,?)", id, name, time.Now().Unix()); err != nil {
		return err
	}
	if err := s.root.Rename(name, ".trash/"+id); err != nil {
		s.db.Exec("DELETE FROM trash WHERE id=?", id)
		return err
	}
	return nil
}

func (s *store) trash() ([]deleted, error) {
	items := []deleted{}
	rows, err := s.db.Query("SELECT id,path,removed FROM trash ORDER BY removed DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d deleted
		if err := rows.Scan(&d.ID, &d.Path, &d.Removed); err != nil {
			return nil, err
		}
		if _, err := s.root.Lstat(".trash/" + d.ID); err == nil {
			items = append(items, d)
		}
	}
	return items, rows.Err()
}

func (s *store) recover(id string, permanent bool) error {
	if !validToken(id, 24) {
		return missing
	}
	var name string
	err := s.db.QueryRow("SELECT path FROM trash WHERE id=?", id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return missing
	}
	if err != nil {
		return err
	}
	if permanent {
		if err := s.root.RemoveAll(".trash/" + id); err != nil {
			return err
		}
	} else {
		if !validPath(name) {
			return invalid
		}
		if parent := path.Dir(name); parent != "." {
			info, err := s.stat(parent)
			if err != nil || !info.IsDir() {
				return problem{409, "原文件夹已不存在"}
			}
		}
		if err := absent(s.root, name); err != nil {
			return err
		}
		if path.Dir(name) == "." {
			if _, err := s.db.Exec("DELETE FROM partitions WHERE name=?", name); err != nil {
				return err
			}
		}
		if err := s.root.Rename(".trash/"+id, name); err != nil {
			return err
		}
	}
	_, err = s.db.Exec("DELETE FROM trash WHERE id=?", id)
	return err
}

func (s *store) clean() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	threshold := time.Now().Add(-chunkLifetime).Unix()
	if _, err := s.db.Exec("DELETE FROM uploads WHERE touched<?", threshold); err != nil {
		return err
	}
	items, err := fs.ReadDir(s.root.FS(), ".chunks")
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.IsDir() {
			continue
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Unix() < threshold {
			var active int
			id := strings.TrimSuffix(item.Name(), ".part")
			if err := s.db.QueryRow("SELECT count(*) FROM uploads WHERE id=? AND complete=0", id).Scan(&active); err != nil {
				return err
			}
			if active != 0 {
				continue
			}
			if err := s.root.Remove(".chunks/" + item.Name()); err != nil {
				return err
			}
		}
	}
	if _, err := s.db.Exec("DELETE FROM shares WHERE expires<=?", time.Now().Unix()); err != nil {
		return err
	}
	if err := s.cleanTrash(); err != nil {
		return err
	}
	return s.cleanThumbnails()
}

func (s *store) cleanTrash() error {
	if s.trashRetention == 0 {
		return nil
	}
	rows, err := s.db.Query("SELECT id FROM trash WHERE removed<=?", time.Now().Add(-s.trashRetention).Unix())
	if err != nil {
		return err
	}
	var expired []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if validToken(id, 24) {
			expired = append(expired, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range expired {
		if err := s.recover(id, true); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) cleanThumbnails() error {
	dir := filepath.Join(s.base, ".thumbs")
	items, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var thumbnails []fs.FileInfo
	for _, item := range items {
		if item.IsDir() {
			continue
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		thumbnails = append(thumbnails, info)
	}
	sort.Slice(thumbnails, func(i, j int) bool {
		return thumbnails[i].ModTime().After(thumbnails[j].ModTime())
	})
	for i, info := range thumbnails {
		if i >= 1024 || time.Since(info.ModTime()) > 30*24*time.Hour || !strings.HasSuffix(info.Name(), ".webp") {
			if err := os.Remove(filepath.Join(dir, info.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func report(err error) problem {
	var p problem
	if errors.As(err, &p) {
		return p
	}
	if errors.Is(err, fs.ErrNotExist) {
		return missing
	}
	fmt.Fprintln(os.Stderr, "SpareDrive:", err)
	return problem{500, "存储操作失败"}
}
