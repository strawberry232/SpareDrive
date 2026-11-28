package core

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const backupMetadataLimit = 8 << 20

var invalidBackup = errors.New("备份格式无效或文件不完整")

type backupMetadata struct {
	Version    int
	Partitions []partition
	Trash      []deleted
}

// ExportBackup reads the drive after its server has been stopped.
func ExportBackup(directory string, out io.Writer) error {
	return ExportBackupAt(directory, "", out)
}

func ExportBackupAt(directory, files string, out io.Writer) error {
	if _, err := os.Stat(filepath.Join(directory, "state.sqlite")); err != nil {
		return err
	}
	s, err := openStoreAt(directory, files)
	if err != nil {
		return err
	}
	defer s.close()
	partitions, err := s.partitions(true)
	if err != nil {
		return err
	}
	trash, err := s.trash()
	if err != nil {
		return err
	}
	meta, err := json.Marshal(backupMetadata{1, partitions, trash})
	if err != nil {
		return err
	}
	if len(meta) > backupMetadataLimit {
		return errors.New("备份索引过大")
	}
	compressed, err := gzip.NewWriterLevel(out, gzip.NoCompression)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(compressed)
	if err := archive.WriteHeader(&tar.Header{Name: "backup.json", Mode: 0600, Size: int64(len(meta))}); err != nil {
		return err
	}
	if _, err := archive.Write(meta); err != nil {
		return err
	}
	for _, part := range partitions {
		if err := archiveBackupTree(s.root, archive, part.Name); err != nil {
			return err
		}
	}
	for _, item := range trash {
		if !validToken(item.ID, 24) || !validPath(item.Path) {
			return invalidBackup
		}
		if err := archiveBackupTree(s.root, archive, ".trash/"+item.ID); err != nil {
			return err
		}
	}
	if err := archive.Close(); err != nil {
		return err
	}
	return compressed.Close()
}

func archiveBackupTree(root *os.Root, archive *tar.Writer, name string) error {
	return fs.WalkDir(root.FS(), name, func(item string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !validName(entry.Name()) || (!entry.IsDir() && !entry.Type().IsRegular()) {
			if item == name {
				return invalidBackup
			}
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return invalidBackup
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = "files/" + item
		if err := archive.WriteHeader(header); err != nil || info.IsDir() {
			return err
		}
		file, err := root.Open(item)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.CopyN(archive, file, info.Size())
		return err
	})
}

// RestoreBackup stages an entire new store before making it available to Start.
func RestoreBackup(directory string, in io.Reader) error {
	if _, err := os.Lstat(directory); err == nil {
		return errors.New("此安装已有云盘数据，请在尚未启动服务的安装中恢复")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	input := bufio.NewReader(in)
	compressed, err := gzip.NewReader(input)
	if err != nil {
		return invalidBackup
	}
	defer compressed.Close()
	compressed.Multistream(false)
	archive := tar.NewReader(compressed)
	header, err := archive.Next()
	if err != nil || header.Name != "backup.json" || header.Typeflag != tar.TypeReg || header.Size > backupMetadataLimit {
		return invalidBackup
	}
	data, err := io.ReadAll(archive)
	if err != nil {
		return invalidBackup
	}
	var metadata backupMetadata
	if err := json.Unmarshal(data, &metadata); err != nil || metadata.Version != 1 {
		return invalidBackup
	}
	roots := map[string]bool{}
	for _, part := range metadata.Partitions {
		if !validName(part.Name) || roots[part.Name] {
			return invalidBackup
		}
		roots[part.Name] = true
	}
	for _, item := range metadata.Trash {
		name := ".trash/" + item.ID
		if !validToken(item.ID, 24) || !validPath(item.Path) || roots[name] {
			return invalidBackup
		}
		roots[name] = true
	}
	// Keep the staging directory beside the final store so committing is a single rename.
	staging := directory + ".restore"
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	s, err := openStore(staging)
	if err != nil {
		return err
	}
	if err := s.restoreBackup(archive, metadata, roots); err != nil {
		s.close()
		return err
	}
	s.close()
	if _, err := io.ReadFull(compressed, make([]byte, 1)); err != io.EOF {
		return invalidBackup
	}
	if _, err := input.Peek(1); err != io.EOF {
		return invalidBackup
	}
	return os.Rename(staging, directory)
}

func (s *store) restoreBackup(archive *tar.Reader, metadata backupMetadata, roots map[string]bool) error {
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return invalidBackup
		}
		name, ok := strings.CutPrefix(header.Name, "files/")
		part, rest, _ := strings.Cut(name, "/")
		if part == ".trash" {
			id, suffix, _ := strings.Cut(rest, "/")
			part, rest = part+"/"+id, suffix
		} else if !validPath(name) {
			return invalidBackup
		}
		if !ok || !roots[part] || strings.HasSuffix(name, "/") || (rest != "" && !validPath(rest)) {
			return invalidBackup
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := s.root.Mkdir(name, 0700); err != nil {
				return err
			}
		case tar.TypeReg:
			if part == name && !strings.HasPrefix(part, ".trash/") {
				return invalidBackup
			}
			if err := s.capacity(header.Size); err != nil {
				return err
			}
			file, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(file, archive)
			if copyErr == nil {
				copyErr = file.Sync()
			}
			if err := errors.Join(copyErr, file.Close()); err != nil {
				return err
			}
			if !header.ModTime.IsZero() {
				if err := s.root.Chtimes(name, header.ModTime, header.ModTime); err != nil {
					return err
				}
			}
		default:
			return invalidBackup
		}
	}
	for name := range roots {
		if _, err := s.root.Lstat(name); err != nil {
			return invalidBackup
		}
	}
	for _, part := range metadata.Partitions {
		if _, err := s.db.Exec("INSERT INTO partitions(name,public) VALUES(?,?)", part.Name, part.Public); err != nil {
			return err
		}
	}
	for _, item := range metadata.Trash {
		if _, err := s.db.Exec("INSERT INTO trash(id,path,removed) VALUES(?,?,?)", item.ID, item.Path, item.Removed); err != nil {
			return err
		}
	}
	return nil
}
