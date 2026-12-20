package storage

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestStore(t *testing.T) *LocalStorage {
	t.Helper()
	s, err := NewLocalStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStorage: %v", err)
	}
	return s
}

func TestSaveOpenRoundtrip(t *testing.T) {
	s := newTestStore(t)

	n, err := s.Save("aplusb/01.in", strings.NewReader("1 2\n"))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if n != 4 {
		t.Errorf("wrote %d bytes, want 4", n)
	}

	rc, err := s.Open("aplusb/01.in")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rc.Close()

	got, _ := io.ReadAll(rc)
	if string(got) != "1 2\n" {
		t.Errorf("read %q, want %q", got, "1 2\n")
	}
}

// TestPathTraversalRejected is the security regression test: no request-supplied
// path may write or read outside the storage root.
func TestPathTraversalRejected(t *testing.T) {
	s := newTestStore(t)

	bad := []string{
		"../escape.txt",
		"../../etc/passwd",
		"aplusb/../../escape.txt",
		"/etc/passwd",
		"",
	}
	for _, path := range bad {
		if _, err := s.Save(path, strings.NewReader("x")); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("Save(%q) error = %v, want ErrUnsafePath", path, err)
		}
		if _, err := s.Open(path); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("Open(%q) error = %v, want ErrUnsafePath", path, err)
		}
		if err := s.Delete(path); !errors.Is(err, ErrUnsafePath) {
			t.Errorf("Delete(%q) error = %v, want ErrUnsafePath", path, err)
		}
	}
}

func TestNestedPathStaysInside(t *testing.T) {
	s := newTestStore(t)

	// "a/b/../c.txt" cleans to "a/c.txt", which is still inside the root.
	if _, err := s.Save("a/b/../c.txt", strings.NewReader("ok")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	exists, err := s.Exists("a/c.txt")
	if err != nil || !exists {
		t.Errorf("Exists(a/c.txt) = %v, %v; want true, nil", exists, err)
	}
}

func TestExistsDeleteSize(t *testing.T) {
	s := newTestStore(t)
	_, _ = s.Save("p/data.txt", strings.NewReader("hello"))

	if size, err := s.Size("p/data.txt"); err != nil || size != 5 {
		t.Errorf("Size = %d, %v; want 5, nil", size, err)
	}
	if exists, _ := s.Exists("p/missing.txt"); exists {
		t.Error("missing file should not exist")
	}
	if _, err := s.Open("p/missing.txt"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Open(missing) error = %v, want ErrNotFound", err)
	}
	if _, err := s.Size("p/missing.txt"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Size(missing) error = %v, want ErrNotFound", err)
	}

	// Deleting a nonexistent file is not an error.
	if err := s.Delete("p/missing.txt"); err != nil {
		t.Errorf("Delete(missing) = %v, want nil", err)
	}
	if err := s.Delete("p/data.txt"); err != nil {
		t.Errorf("Delete: %v", err)
	}
	if exists, _ := s.Exists("p/data.txt"); exists {
		t.Error("file should be gone after Delete")
	}
}

func TestListAndDeleteDir(t *testing.T) {
	s := newTestStore(t)
	_, _ = s.Save("prob/01.in", strings.NewReader("a"))
	_, _ = s.Save("prob/01.out", strings.NewReader("b"))
	_, _ = s.Save("other/x.txt", strings.NewReader("c"))

	files, err := s.List("prob")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(files) != 2 {
		t.Errorf("List returned %v, want 2 entries", files)
	}
	for _, f := range files {
		if !strings.HasPrefix(f, "prob/") {
			t.Errorf("unexpected entry %q outside the prefix", f)
		}
	}

	// Listing a missing prefix is empty, not an error.
	if got, err := s.List("nope"); err != nil || len(got) != 0 {
		t.Errorf("List(missing) = %v, %v; want empty, nil", got, err)
	}

	if err := s.DeleteDir("prob"); err != nil {
		t.Fatalf("DeleteDir: %v", err)
	}
	if got, _ := s.List("prob"); len(got) != 0 {
		t.Errorf("prefix should be empty after DeleteDir, got %v", got)
	}
	if exists, _ := s.Exists("other/x.txt"); !exists {
		t.Error("DeleteDir removed files outside its prefix")
	}
}

// writeZip builds a temporary archive from name→content pairs.
func writeZip(t *testing.T, entries map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip entry %s: %v", name, err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatalf("write entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return path
}

func TestExtractZip(t *testing.T) {
	s := newTestStore(t)
	zipPath := writeZip(t, map[string]string{
		"01.in":  "1 2",
		"01.out": "3",
	})

	extracted, err := ExtractZip(s, "aplusb", zipPath)
	if err != nil {
		t.Fatalf("ExtractZip: %v", err)
	}
	if len(extracted) != 2 {
		t.Fatalf("extracted %v, want 2 files", extracted)
	}

	rc, err := s.Open("aplusb/01.in")
	if err != nil {
		t.Fatalf("Open extracted: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "1 2" {
		t.Errorf("content = %q, want %q", got, "1 2")
	}
}

// TestExtractZipRejectsTraversal covers the zip-slip attack: an archive entry
// naming ../ must fail the whole extraction rather than escape the root.
func TestExtractZipRejectsTraversal(t *testing.T) {
	s := newTestStore(t)
	zipPath := writeZip(t, map[string]string{"../evil.txt": "pwned"})

	if _, err := ExtractZip(s, "aplusb", zipPath); !errors.Is(err, ErrUnsafePath) {
		t.Errorf("ExtractZip error = %v, want ErrUnsafePath", err)
	}
	if exists, _ := s.Exists("evil.txt"); exists {
		t.Error("traversal entry was written despite the error")
	}
}

func TestProblemPrefix(t *testing.T) {
	if got := ProblemPrefix("aplusb"); got != "aplusb" {
		t.Errorf("ProblemPrefix = %q, want %q", got, "aplusb")
	}
}

type failSecondSaveStorage struct {
	*LocalStorage
	calls int
	fail  error
}

func (f *failSecondSaveStorage) Save(path string, r io.Reader) (int64, error) {
	f.calls++
	if f.calls == 2 {
		return 0, f.fail
	}
	return f.LocalStorage.Save(path, r)
}

func TestExtractZipRollsBackOnSaveFailure(t *testing.T) {
	base := newTestStore(t)
	if _, err := base.Save("p/01.in", strings.NewReader("ORIG")); err != nil {
		t.Fatalf("seed 01.in: %v", err)
	}
	zipPath := writeZip(t, map[string]string{
		"01.in": "NEW_ONE",
		"02.in": "NEW_TWO",
	})
	wrapped := &failSecondSaveStorage{LocalStorage: base, fail: errors.New("disk full")}

	if _, err := ExtractZip(wrapped, "p", zipPath); err == nil {
		t.Fatal("expected error from failing second Save")
	}

	rc, err := base.Open("p/01.in")
	if err != nil {
		t.Fatalf("Open 01.in after rollback: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "ORIG" {
		t.Errorf("01.in = %q after rollback, want %q", got, "ORIG")
	}
	if exists, _ := base.Exists("p/02.in"); exists {
		t.Error("02.in should not exist after rollback")
	}
}

func TestExtractZipRejectsTraversalWithoutMutatingLive(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Save("p/01.in", strings.NewReader("ORIG")); err != nil {
		t.Fatalf("seed: %v", err)
	}

	zipPath := filepath.Join(t.TempDir(), "mixed.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	w1, _ := zw.Create("01.in")
	_, _ = w1.Write([]byte("CHANGED"))
	w2, _ := zw.Create("../escape.txt")
	_, _ = w2.Write([]byte("BAD"))
	_ = zw.Close()
	_ = f.Close()

	if _, err := ExtractZip(s, "p", zipPath); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("ExtractZip err = %v, want ErrUnsafePath", err)
	}
	rc, err := s.Open("p/01.in")
	if err != nil {
		t.Fatalf("Open 01.in: %v", err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "ORIG" {
		t.Errorf("live file mutated to %q, want %q", got, "ORIG")
	}
}
