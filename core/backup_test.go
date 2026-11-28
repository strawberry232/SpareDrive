package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupRoundTrip(t *testing.T) {
	parent := t.TempDir()
	if free, err := freeBytes(parent); err != nil || free < reserve+chunkSize {
		t.Skip("needs room for the upload reserve")
	}
	source := filepath.Join(parent, "source")
	s, err := openStore(source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	for _, name := range []string{"public", "public/资料", "private"} {
		if err := s.mkdir(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.setPublic("public", true); err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{
		"public/资料/test.txt":  "public sample",
		"private/file.bin":    "private sample",
		"private/deleted.txt": "recycled sample",
		".chunks/sample.part": "incomplete sample",
	}
	for name, contents := range fixtures {
		if err := s.root.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.recycle("private/deleted.txt"); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := ExportBackup(source, &archive); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(parent, "target")
	if err := RestoreBackup(target, bytes.NewReader(archive.Bytes()[:archive.Len()-1])); err == nil {
		t.Fatal("a truncated backup was accepted")
	}
	for _, name := range []string{target, target + ".restore"} {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("failed restore left %q: %v", name, err)
		}
	}
	if err := RestoreBackup(target, bytes.NewReader(archive.Bytes())); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackup(target, bytes.NewReader(archive.Bytes())); err == nil {
		t.Fatal("restore accepted an existing drive")
	}
	restored, err := openStore(target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.close()
	visible, err := restored.partitions(false)
	if err != nil || len(visible) != 1 || visible[0].Name != "public" {
		t.Fatalf("unexpected restored visibility: %+v %v", visible, err)
	}
	trash, err := restored.trash()
	if err != nil || len(trash) != 1 || trash[0].Path != "private/deleted.txt" {
		t.Fatalf("unexpected restored trash: %+v %v", trash, err)
	}
	if err := restored.recover(trash[0].ID, false); err != nil {
		t.Fatal(err)
	}
	for name, contents := range fixtures {
		actual, err := restored.root.ReadFile(name)
		if name == ".chunks/sample.part" {
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("incomplete upload was restored: %v", err)
			}
		} else if err != nil || string(actual) != contents {
			t.Fatalf("incorrect restored file %q: %v", name, err)
		}
	}
}
