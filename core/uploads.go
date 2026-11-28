package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"time"
)

var digestPattern = regexp.MustCompile("^[a-f0-9]{64}$")

type upload struct {
	ID       string
	Target   string
	Size     int64
	Offset   int64
	Digest   string
	Complete bool
}

const uploadFields = "id,target,size,offset,digest,complete"

func readUpload(row *sql.Row) (upload, error) {
	var u upload
	err := row.Scan(&u.ID, &u.Target, &u.Size, &u.Offset, &u.Digest, &u.Complete)
	if errors.Is(err, sql.ErrNoRows) {
		err = missing
	}
	return u, err
}

func (s *store) upload(id string) (upload, error) {
	if !validToken(id, 24) {
		return upload{}, missing
	}
	return readUpload(s.db.QueryRow("SELECT "+uploadFields+" FROM uploads WHERE id=?", id))
}

func partPath(id string) string { return ".chunks/" + id + ".part" }

func (s *store) initUpload(name, digest string, size int64) (upload, error) {
	if !validPath(name) || !digestPattern.MatchString(digest) || size < 0 || path.Dir(name) == "." {
		return upload{}, invalid
	}
	info, err := s.stat(path.Dir(name))
	if err != nil || !info.IsDir() {
		return upload{}, missing
	}
	existing, err := readUpload(s.db.QueryRow("SELECT "+uploadFields+" FROM uploads WHERE target=?", name))
	if err != nil && err != missing {
		return upload{}, err
	}
	if err == nil && !existing.Complete {
		if existing.Size != size || existing.Digest != digest {
			return upload{}, problem{409, "同名文件已有未完成的上传"}
		}
		_, err = s.db.Exec("UPDATE uploads SET touched=? WHERE id=?", time.Now().Unix(), existing.ID)
		return existing, err
	}
	if err := absent(s.root, name); err != nil {
		return upload{}, err
	}
	if err := s.capacity(size); err != nil {
		return upload{}, err
	}
	if existing.Complete {
		if _, err := s.db.Exec("DELETE FROM uploads WHERE id=?", existing.ID); err != nil {
			return upload{}, err
		}
	}
	id := token(18)
	f, err := s.root.OpenFile(partPath(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return upload{}, err
	}
	if err := f.Close(); err != nil {
		return upload{}, err
	}
	_, err = s.db.Exec("INSERT INTO uploads(id,target,size,touched,digest) VALUES(?,?,?,?,?)", id, name, size, time.Now().Unix(), digest)
	if err != nil {
		s.root.Remove(partPath(id))
		return upload{}, err
	}
	return upload{id, name, size, 0, digest, false}, nil
}

func (s *store) writeChunk(id string, offset int64, data []byte) (upload, error) {
	u, err := s.upload(id)
	if err != nil {
		return u, err
	}
	length := int64(len(data))
	if u.Complete || offset != u.Offset {
		return u, problem{409, "续传位置已变化，请重新选择文件"}
	}
	if length <= 0 || length > chunkSize || length > u.Size-offset {
		return u, invalid
	}
	if err := s.capacity(length); err != nil {
		return u, err
	}
	f, err := s.root.OpenFile(partPath(id), os.O_WRONLY, 0600)
	if err != nil {
		return u, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return u, err
	}
	if info.Size() < offset {
		return u, problem{409, "上传残片损坏，请取消后重传"}
	}
	if info.Size() > offset {
		if err := f.Truncate(offset); err != nil {
			return u, err
		}
	}
	if _, err := f.WriteAt(data, offset); err != nil {
		return u, err
	}
	if err := f.Sync(); err != nil {
		return u, err
	}
	u.Offset += length
	_, err = s.db.Exec("UPDATE uploads SET offset=?, touched=? WHERE id=?", u.Offset, time.Now().Unix(), id)
	return u, err
}

type uploadReader struct {
	ctx  context.Context
	file *os.File
}

func (r uploadReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.file.Read(data)
}

func (s *store) finishUpload(ctx context.Context, id string) (upload, error) {
	s.mu.Lock()
	u, err := s.upload(id)
	if err != nil || u.Complete {
		s.mu.Unlock()
		return u, err
	}
	if u.Offset != u.Size {
		s.mu.Unlock()
		return u, problem{409, "文件还未传输完整"}
	}
	f, err := s.root.Open(partPath(id))
	alreadyMoved := false
	if errors.Is(err, os.ErrNotExist) {
		// Recover after rename if the metadata update was interrupted.
		info, statErr := s.stat(u.Target)
		if statErr == nil && info.Mode().IsRegular() && info.Size() == u.Size {
			f, err = s.root.Open(u.Target)
			alreadyMoved = err == nil
		}
	}
	s.mu.Unlock()
	if err != nil {
		return u, err
	}

	hasher := sha256.New()
	count, err := io.CopyBuffer(hasher, uploadReader{ctx, f}, make([]byte, 256<<10))
	f.Close()
	if err != nil {
		return u, err
	}
	if count != u.Size || hex.EncodeToString(hasher.Sum(nil)) != u.Digest {
		return u, problem{422, "SHA-256 校验失败，请取消后重传"}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.upload(id)
	if err != nil || current.Complete {
		return current, err
	}
	if current != u {
		return u, conflict
	}
	if !alreadyMoved {
		info, err := s.stat(path.Dir(u.Target))
		if err != nil || !info.IsDir() {
			return u, missing
		}
		if err := absent(s.root, u.Target); err != nil {
			return u, err
		}
		if err := s.root.Rename(partPath(id), u.Target); err != nil {
			return u, err
		}
	}
	if _, err := s.db.Exec("UPDATE uploads SET complete=1,touched=? WHERE id=?", time.Now().Unix(), id); err != nil {
		return u, err
	}
	u.Complete = true
	return u, nil
}

func (s *store) removeUpload(id string) error {
	u, err := s.upload(id)
	if err != nil {
		return err
	}
	if !u.Complete {
		err := s.root.Remove(partPath(id))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_, err = s.db.Exec("DELETE FROM uploads WHERE id=?", id)
	return err
}
