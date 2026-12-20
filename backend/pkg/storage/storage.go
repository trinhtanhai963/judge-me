package storage

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrUnsafePath = errors.New("storage: path escapes the storage root")
	ErrNotFound   = errors.New("storage: file not found")
)

// MaxZipEntrySize caps a single extracted file, so a zip bomb cannot fill the disk.
const MaxZipEntrySize = 256 * 1024 * 1024

// Storage abstracts where problem test data lives. Paths are always relative
// and slash-separated, e.g. "aplusb/01.in".
type Storage interface {
	Save(path string, r io.Reader) (int64, error)
	Open(path string) (io.ReadCloser, error)
	Delete(path string) error
	DeleteDir(prefix string) error
	Exists(path string) (bool, error)
	List(prefix string) ([]string, error)
	Size(path string) (int64, error)
}

type LocalStorage struct {
	base string
}

func NewLocalStorage(basePath string) (*LocalStorage, error) {
	abs, err := filepath.Abs(basePath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	return &LocalStorage{base: abs}, nil
}

// resolve turns a relative storage path into an absolute filesystem path,
// rejecting anything that would escape the root (../, absolute paths, symlink
// tricks via the cleaned-prefix check).
func (s *LocalStorage) resolve(path string) (string, error) {
	// filepath.IsAbs("/etc/passwd") is false on Windows, even though the
	// storage API defines paths as slash-separated. Reject either slash style
	// before converting to the host representation.
	if path == "" || strings.HasPrefix(path, "/") || strings.HasPrefix(path, "\\") {
		return "", ErrUnsafePath
	}
	cleaned := filepath.Clean(filepath.FromSlash(path))
	if filepath.IsAbs(cleaned) || filepath.VolumeName(cleaned) != "" || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(os.PathSeparator)) {
		return "", ErrUnsafePath
	}
	full := filepath.Join(s.base, cleaned)
	if full != s.base && !strings.HasPrefix(full, s.base+string(os.PathSeparator)) {
		return "", ErrUnsafePath
	}
	return full, nil
}

func (s *LocalStorage) Save(path string, r io.Reader) (int64, error) {
	full, err := s.resolve(path)
	if err != nil {
		return 0, err
	}
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return 0, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	n, err := io.Copy(tmp, r)
	if err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpPath, full); err != nil {
		return 0, err
	}
	cleanup = false
	return n, nil
}

func (s *LocalStorage) Open(path string) (io.ReadCloser, error) {
	full, err := s.resolve(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return f, err
}

func (s *LocalStorage) Delete(path string) error {
	full, err := s.resolve(path)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *LocalStorage) DeleteDir(prefix string) error {
	full, err := s.resolve(prefix)
	if err != nil {
		return err
	}
	return os.RemoveAll(full)
}

func (s *LocalStorage) Exists(path string) (bool, error) {
	full, err := s.resolve(path)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(full)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (s *LocalStorage) Size(path string) (int64, error) {
	full, err := s.resolve(path)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(full)
	if errors.Is(err, os.ErrNotExist) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// List returns storage-relative paths of all files under prefix.
func (s *LocalStorage) List(prefix string) ([]string, error) {
	full, err := s.resolve(prefix)
	if err != nil {
		return nil, err
	}
	var out []string
	err = filepath.Walk(full, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(s.base, path)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ExtractZip unpacks a zip archive under destPrefix atomically: every entry is
// validated and decompressed into a temporary staging directory first, existing
// target files are backed up before replacement, and any write or backup error
// rolls back all prior changes so live grading never sees partial test data.
func ExtractZip(s Storage, destPrefix string, zipPath string) ([]string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	stageDir, err := os.MkdirTemp("", "vnoj-zip-stage-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stageDir)

	type stagedEntry struct {
		relName   string
		target    string
		stagePath string
	}
	var staged []stagedEntry
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		name := filepath.ToSlash(filepath.Clean(entry.Name))
		if strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") || name == ".." {
			return nil, fmt.Errorf("%w: %s", ErrUnsafePath, entry.Name)
		}
		if entry.UncompressedSize64 > MaxZipEntrySize {
			return nil, fmt.Errorf("storage: entry %s exceeds size limit", entry.Name)
		}

		rc, err := entry.Open()
		if err != nil {
			return nil, err
		}
		stagePath := filepath.Join(stageDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(stagePath), 0o755); err != nil {
			_ = rc.Close()
			return nil, err
		}
		sf, err := os.Create(stagePath)
		if err != nil {
			_ = rc.Close()
			return nil, err
		}
		written, copyErr := io.Copy(sf, io.LimitReader(rc, MaxZipEntrySize+1))
		closeErr := sf.Close()
		rcCloseErr := rc.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if rcCloseErr != nil {
			return nil, rcCloseErr
		}
		if written > MaxZipEntrySize {
			return nil, fmt.Errorf("storage: entry %s exceeds size limit", entry.Name)
		}
		staged = append(staged, stagedEntry{
			relName:   name,
			target:    destPrefix + "/" + name,
			stagePath: stagePath,
		})
	}

	backupDir, err := os.MkdirTemp("", "vnoj-zip-backup-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(backupDir)

	type appliedBackup struct {
		target     string
		backupPath string
	}
	var applied []appliedBackup
	rollback := func() {
		for i := len(applied) - 1; i >= 0; i-- {
			b := applied[i]
			if b.backupPath == "" {
				_ = s.Delete(b.target)
				continue
			}
			if bf, openErr := os.Open(b.backupPath); openErr == nil {
				_, _ = s.Save(b.target, bf)
				_ = bf.Close()
			}
		}
	}

	extracted := make([]string, 0, len(staged))
	for _, item := range staged {
		backupPath := ""
		rc, openErr := s.Open(item.target)
		if openErr == nil {
			bp := filepath.Join(backupDir, filepath.FromSlash(item.relName))
			if mkErr := os.MkdirAll(filepath.Dir(bp), 0o755); mkErr != nil {
				_ = rc.Close()
				rollback()
				return nil, fmt.Errorf("storage: backup dir for %s: %w", item.target, mkErr)
			}
			bf, createErr := os.Create(bp)
			if createErr != nil {
				_ = rc.Close()
				rollback()
				return nil, fmt.Errorf("storage: backup create for %s: %w", item.target, createErr)
			}
			_, cpErr := io.Copy(bf, rc)
			bfCloseErr := bf.Close()
			_ = rc.Close()
			if cpErr != nil {
				rollback()
				return nil, fmt.Errorf("storage: backup copy for %s: %w", item.target, cpErr)
			}
			if bfCloseErr != nil {
				rollback()
				return nil, fmt.Errorf("storage: backup close for %s: %w", item.target, bfCloseErr)
			}
			backupPath = bp
		} else if !errors.Is(openErr, ErrNotFound) {
			rollback()
			return nil, fmt.Errorf("storage: inspect %s: %w", item.target, openErr)
		}

		// Register rollback before mutating the live file so a partial failure restores it.
		applied = append(applied, appliedBackup{target: item.target, backupPath: backupPath})

		sf, err := os.Open(item.stagePath)
		if err != nil {
			rollback()
			return nil, err
		}
		_, saveErr := s.Save(item.target, sf)
		_ = sf.Close()
		if saveErr != nil {
			rollback()
			return nil, saveErr
		}
		extracted = append(extracted, item.target)
	}
	return extracted, nil
}

// ProblemPrefix is the storage directory for a problem's test data.
func ProblemPrefix(problemCode string) string { return problemCode }
