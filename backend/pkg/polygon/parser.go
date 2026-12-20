package polygon

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// MaxTotalDecompressedBytes caps the total uncompressed payload of a Polygon archive (256 MiB).
	MaxTotalDecompressedBytes int64 = 256 * 1024 * 1024
	// MaxSingleFileBytes caps a single extracted file (64 MiB).
	MaxSingleFileBytes int64 = 64 * 1024 * 1024
	// MaxArchiveEntries caps the number of entries in a Polygon ZIP archive.
	MaxArchiveEntries = 5000
	// DefaultWorkers bounds concurrent hashing/extraction workers.
	DefaultWorkers = 4

	maxSamplePreviewBytes = 16 * 1024
	streamChunkSize       = 64 * 1024
)

var (
	ErrUnsafePath        = errors.New("polygon: unsafe zip entry path")
	ErrDuplicateEntry    = errors.New("polygon: duplicate zip entry")
	ErrTooManyEntries    = errors.New("polygon: archive exceeds maximum entry count")
	ErrFileTooLarge      = errors.New("polygon: archive entry exceeds maximum file size")
	ErrPackageTooLarge   = errors.New("polygon: package exceeds maximum decompressed size")
	ErrMissingProblemXML = errors.New("polygon: missing problem.xml in archive")
	ErrMalformedXML      = errors.New("polygon: malformed problem.xml")
)

var reIntFormatVerb = regexp.MustCompile(`%[#0+\- ]*[0-9]*[diu]`)

// ParseOptions configures safety limits and worker concurrency.
type ParseOptions struct {
	MaxTotalBytes int64
	MaxFileBytes  int64
	MaxEntries    int
	Workers       int
}

func (o ParseOptions) withDefaults() ParseOptions {
	if o.MaxTotalBytes <= 0 {
		o.MaxTotalBytes = MaxTotalDecompressedBytes
	}
	if o.MaxFileBytes <= 0 {
		o.MaxFileBytes = MaxSingleFileBytes
	}
	if o.MaxEntries <= 0 {
		o.MaxEntries = MaxArchiveEntries
	}
	if o.Workers <= 0 {
		o.Workers = DefaultWorkers
	}
	return o
}

type polygonProblemXML struct {
	ShortName string `xml:"short-name,attr"`
	Names     []struct {
		Language string `xml:"language,attr"`
		Value    string `xml:"value,attr"`
	} `xml:"names>name"`
	Statements []struct {
		Language string `xml:"language,attr"`
		Type     string `xml:"type,attr"`
		Path     string `xml:"path,attr"`
	} `xml:"statements>statement"`
	Judging struct {
		TestSets []struct {
			Name             string `xml:"name,attr"`
			TimeLimitMs      int64  `xml:"time-limit"`
			MemoryLimitBytes int64  `xml:"memory-limit"`
			InputPattern     string `xml:"input-path-pattern"`
			AnswerPattern    string `xml:"answer-path-pattern"`
			Tests            []struct {
				Method string `xml:"method,attr"`
				Sample bool   `xml:"sample,attr"`
				Group  string `xml:"group,attr"`
				Points string `xml:"points,attr"`
			} `xml:"tests>test"`
			Groups []struct {
				Name           string `xml:"name,attr"`
				Points         string `xml:"points,attr"`
				FeedbackPolicy string `xml:"feedback-policy,attr"`
				Dependencies   []struct {
					Group string `xml:"group,attr"`
				} `xml:"dependencies>dependency"`
			} `xml:"groups>group"`
		} `xml:"testset"`
	} `xml:"judging"`
	Assets struct {
		Checker struct {
			Source struct {
				Path string `xml:"path,attr"`
				Type string `xml:"type,attr"`
			} `xml:"source"`
		} `xml:"checker"`
		Interactor struct {
			Source struct {
				Path string `xml:"path,attr"`
				Type string `xml:"type,attr"`
			} `xml:"source"`
		} `xml:"interactor"`
	} `xml:"assets"`
}

// PackageFile holds one extracted Polygon asset along with its SHA-256 digest
// so incremental updates skip unchanged files.
type PackageFile struct {
	RelPath string
	Content []byte
	SHA256  string
	Size    int64
}

// GroupInfo represents one Polygon subtask/group with points and dependencies.
type GroupInfo struct {
	Name           string   `json:"name"`
	Points         float64  `json:"points"`
	FeedbackPolicy string   `json:"feedback_policy,omitempty"`
	Dependencies   []string `json:"dependencies,omitempty"`
}

// SampleCase holds sample input/output extracted from a sample-marked test.
type SampleCase struct {
	Index      int    `json:"index"`
	InputPath  string `json:"input_path"`
	OutputPath string `json:"output_path"`
	Input      string `json:"input"`
	Output     string `json:"output"`
}

// StatementInfo holds a parsed problem statement and its archive image refs.
type StatementInfo struct {
	Language string   `json:"language"`
	Type     string   `json:"type"`
	Path     string   `json:"path"`
	Markdown string   `json:"markdown"`
	Images   []string `json:"images,omitempty"`
}

// ParsedPackage holds metadata, extracted files, statement content, and generated init.yml.
type ParsedPackage struct {
	ShortName       string
	Title           string
	TimeLimitSec    float64
	MemoryLimitKB   int
	CheckerPath     string
	CheckerType     string
	Interactor      string
	InteractorType  string
	HasTestlib      bool
	TestlibPath     string
	InitYML         string
	Files           []PackageFile
	TestCount       int
	Groups          []GroupInfo
	Samples         []SampleCase
	Statement       StatementInfo
	Statements      []StatementInfo
	StatementImages []string
	TotalBytes      int64
}

// safeRelPath validates a ZIP entry path strictly rejecting traversal segments,
// absolute paths, backslashes, null bytes, and Windows drive prefixes.
func safeRelPath(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, name)
	}
	// Strictly reject backslashes instead of normalizing them.
	if strings.Contains(name, "\\") {
		return "", fmt.Errorf("%w: backslash rejected in %q", ErrUnsafePath, name)
	}
	if strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("%w: absolute path rejected in %q", ErrUnsafePath, name)
	}
	if len(name) >= 2 && name[1] == ':' &&
		((name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z')) {
		return "", fmt.Errorf("%w: drive prefix rejected in %q", ErrUnsafePath, name)
	}
	// Reject any raw ".." segment even if cleaning would collapse it (e.g. "a/../b").
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: parent traversal in %q", ErrUnsafePath, name)
		}
	}
	norm := strings.TrimPrefix(name, "./")
	clean := path.Clean(norm)
	if clean == "." || clean == "" || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") || strings.Contains(clean, "/../") {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, name)
	}
	return clean, nil
}

type validatedEntry struct {
	file    *zip.File
	relPath string
}

func validateArchiveEntries(files []*zip.File, opts ParseOptions) ([]validatedEntry, error) {
	if len(files) > opts.MaxEntries {
		return nil, fmt.Errorf("%w: %d > %d", ErrTooManyEntries, len(files), opts.MaxEntries)
	}
	seen := make(map[string]struct{}, len(files))
	entries := make([]validatedEntry, 0, len(files))
	for _, f := range files {
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: symlink entry rejected: %q", ErrUnsafePath, f.Name)
		}
		if f.FileInfo().IsDir() {
			// Still validate directory path names so malicious directory entries fail loudly.
			trimmed := strings.TrimSuffix(f.Name, "/")
			if trimmed != "" {
				if _, err := safeRelPath(trimmed); err != nil {
					return nil, err
				}
			}
			continue
		}
		clean, err := safeRelPath(f.Name)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[clean]; dup {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateEntry, clean)
		}
		seen[clean] = struct{}{}
		if f.UncompressedSize64 > uint64(opts.MaxFileBytes) {
			return nil, fmt.Errorf("%w: %s (%d bytes > %d)", ErrFileTooLarge, clean, f.UncompressedSize64, opts.MaxFileBytes)
		}
		entries = append(entries, validatedEntry{file: f, relPath: clean})
	}
	return entries, nil
}

// ParseZipFile streams and parses a Codeforces Polygon ZIP archive from disk using zip.OpenReader.
func ParseZipFile(zipPath string) (*ParsedPackage, error) {
	return ParseZipFileWithOptions(zipPath, ParseOptions{})
}

// ParseZipFileWithOptions streams and parses a Polygon ZIP archive from disk with custom limits.
func ParseZipFileWithOptions(zipPath string, opts ParseOptions) (*ParsedPackage, error) {
	opts = opts.withDefaults()
	rc, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("open polygon zip: %w", err)
	}
	defer rc.Close()
	return parseZipReader(&rc.Reader, opts)
}

// ParseZip parses a Codeforces Polygon ZIP archive from an io.ReaderAt with strict protections.
func ParseZip(r io.ReaderAt, size int64) (*ParsedPackage, error) {
	return ParseZipWithOptions(r, size, ParseOptions{})
}

// ParseZipWithOptions parses a Polygon ZIP archive from an io.ReaderAt with custom limits.
func ParseZipWithOptions(r io.ReaderAt, size int64, opts ParseOptions) (*ParsedPackage, error) {
	opts = opts.withDefaults()
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("open polygon zip: %w", err)
	}
	return parseZipReader(zr, opts)
}

// ParseZipBytes parses a Polygon package from an in-memory byte slice (thin wrapper for tests/compat).
func ParseZipBytes(data []byte) (*ParsedPackage, error) {
	return ParseZip(bytes.NewReader(data), int64(len(data)))
}

func parseZipReader(zr *zip.Reader, opts ParseOptions) (*ParsedPackage, error) {
	entries, err := validateArchiveEntries(zr.File, opts)
	if err != nil {
		return nil, err
	}

	results := make([]PackageFile, len(entries))
	var totalBytes atomic.Int64
	var firstErr error
	var errOnce sync.Once
	setErr := func(e error) {
		errOnce.Do(func() { firstErr = e })
	}

	workers := opts.Workers
	if workers > len(entries) {
		workers = len(entries)
	}
	if workers < 1 {
		workers = 1
	}

	jobs := make(chan int, len(entries))
	for i := range entries {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, streamChunkSize)
			for idx := range jobs {
				if firstErr != nil {
					return
				}
				ent := entries[idx]
				data, digest, err := readZipEntryBounded(ent.file, ent.relPath, opts, &totalBytes, buf)
				if err != nil {
					setErr(err)
					return
				}
				results[idx] = PackageFile{
					RelPath: ent.relPath,
					Content: data,
					SHA256:  digest,
					Size:    int64(len(data)),
				}
			}
		}()
	}
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	fileMap := make(map[string]PackageFile, len(results))
	fileSet := make(map[string]struct{}, len(results))
	for _, pf := range results {
		fileMap[pf.RelPath] = pf
		fileSet[pf.RelPath] = struct{}{}
	}

	pkg, err := buildParsedPackage(fileSet, func(rel string) ([]byte, bool) {
		pf, ok := fileMap[rel]
		return pf.Content, ok
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(results, func(i, j int) bool {
		return results[i].RelPath < results[j].RelPath
	})
	pkg.Files = results
	pkg.TotalBytes = totalBytes.Load()
	return pkg, nil
}

func readZipEntryBounded(f *zip.File, clean string, opts ParseOptions, totalBytes *atomic.Int64, buf []byte) ([]byte, string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, "", fmt.Errorf("open entry %s: %w", clean, err)
	}
	defer rc.Close()

	hasher := sha256.New()
	var out bytes.Buffer
	var fileSize int64
	for {
		n, rerr := rc.Read(buf)
		if n > 0 {
			fileSize += int64(n)
			if fileSize > opts.MaxFileBytes {
				return nil, "", fmt.Errorf("%w: %s exceeds %d bytes", ErrFileTooLarge, clean, opts.MaxFileBytes)
			}
			newTotal := totalBytes.Add(int64(n))
			if newTotal > opts.MaxTotalBytes {
				return nil, "", fmt.Errorf("%w: exceeds %d bytes", ErrPackageTooLarge, opts.MaxTotalBytes)
			}
			_, _ = hasher.Write(buf[:n])
			_, _ = out.Write(buf[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, "", fmt.Errorf("read entry %s: %w", clean, rerr)
		}
	}
	return out.Bytes(), hex.EncodeToString(hasher.Sum(nil)), nil
}

// StageZipToDir streams a Polygon ZIP directly onto disk inside a staging directory
// using a bounded worker pool (never buffering all file contents in RAM), writes
// init.yml, and atomically replaces destDir with rollback on failure.
// On success, pkg.Files has RelPath, SHA256, and Size populated (Content is nil to keep RAM flat).
func StageZipToDir(zipPath, destDir string, opts ParseOptions) (*ParsedPackage, error) {
	opts = opts.withDefaults()
	rc, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("open polygon zip: %w", err)
	}
	defer rc.Close()

	entries, err := validateArchiveEntries(rc.File, opts)
	if err != nil {
		return nil, err
	}

	parentDir := filepath.Dir(destDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return nil, fmt.Errorf("prepare staging parent: %w", err)
	}
	stageDir, err := os.MkdirTemp(parentDir, ".polygon-stage-*")
	if err != nil {
		return nil, fmt.Errorf("create staging dir: %w", err)
	}
	keepStage := false
	defer func() {
		if !keepStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	// Pre-create all parent directories to avoid concurrent MkdirAll contention.
	dirSet := make(map[string]struct{})
	for _, ent := range entries {
		dir := path.Dir(ent.relPath)
		if dir != "." && dir != "" {
			if _, ok := dirSet[dir]; !ok {
				dirSet[dir] = struct{}{}
				if err := os.MkdirAll(filepath.Join(stageDir, filepath.FromSlash(dir)), 0o755); err != nil {
					return nil, fmt.Errorf("create staging subdir %s: %w", dir, err)
				}
			}
		}
	}

	results := make([]PackageFile, len(entries))
	var totalBytes atomic.Int64
	var firstErr error
	var errOnce sync.Once
	setErr := func(e error) {
		errOnce.Do(func() { firstErr = e })
	}

	workers := opts.Workers
	if workers > len(entries) {
		workers = len(entries)
	}
	if workers < 1 {
		workers = 1
	}

	jobs := make(chan int, len(entries))
	for i := range entries {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, streamChunkSize)
			for idx := range jobs {
				if firstErr != nil {
					return
				}
				ent := entries[idx]
				dstPath := filepath.Join(stageDir, filepath.FromSlash(ent.relPath))
				size, digest, err := streamZipEntryToFile(ent.file, ent.relPath, dstPath, opts, &totalBytes, buf)
				if err != nil {
					setErr(err)
					return
				}
				results[idx] = PackageFile{
					RelPath: ent.relPath,
					SHA256:  digest,
					Size:    size,
				}
			}
		}()
	}
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	fileSet := make(map[string]struct{}, len(results))
	for _, pf := range results {
		fileSet[pf.RelPath] = struct{}{}
	}

	pkg, err := buildParsedPackage(fileSet, func(rel string) ([]byte, bool) {
		if _, ok := fileSet[rel]; !ok {
			return nil, false
		}
		full := filepath.Join(stageDir, filepath.FromSlash(rel))
		data, rerr := readFileBounded(full, opts.MaxFileBytes)
		if rerr != nil {
			return nil, false
		}
		return data, true
	})
	if err != nil {
		return nil, err
	}

	if err := os.WriteFile(filepath.Join(stageDir, "init.yml"), []byte(pkg.InitYML), 0o644); err != nil {
		return nil, fmt.Errorf("write staged init.yml: %w", err)
	}

	if err := atomicReplaceDir(stageDir, destDir); err != nil {
		return nil, err
	}
	keepStage = true

	sort.Slice(results, func(i, j int) bool {
		return results[i].RelPath < results[j].RelPath
	})
	pkg.Files = results
	pkg.TotalBytes = totalBytes.Load()
	return pkg, nil
}

// StageFilesAtomic writes in-memory PackageFile entries and init.yml to a staging
// directory and atomically swaps it into destDir, rolling back on error.
func StageFilesAtomic(destDir string, files []PackageFile, initYML string) error {
	parentDir := filepath.Dir(destDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return fmt.Errorf("prepare staging parent: %w", err)
	}
	stageDir, err := os.MkdirTemp(parentDir, ".polygon-stage-*")
	if err != nil {
		return fmt.Errorf("create staging dir: %w", err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(stageDir)
		}
	}()

	for _, pf := range files {
		clean, err := safeRelPath(pf.RelPath)
		if err != nil {
			return err
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(clean))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, pf.Content, 0o644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(stageDir, "init.yml"), []byte(initYML), 0o644); err != nil {
		return err
	}
	if err := atomicReplaceDir(stageDir, destDir); err != nil {
		return err
	}
	keep = true
	return nil
}

func atomicReplaceDir(stageDir, destDir string) error {
	backupDir := destDir + ".rollback-" + strconv.Itoa(os.Getpid())
	_ = os.RemoveAll(backupDir)

	hadExisting := false
	if _, err := os.Stat(destDir); err == nil {
		if err := os.Rename(destDir, backupDir); err != nil {
			return fmt.Errorf("move existing dir to backup: %w", err)
		}
		hadExisting = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat dest dir: %w", err)
	}

	if err := os.Rename(stageDir, destDir); err != nil {
		if hadExisting {
			_ = os.Rename(backupDir, destDir)
		}
		return fmt.Errorf("commit staged dir: %w", err)
	}
	if hadExisting {
		_ = os.RemoveAll(backupDir)
	}
	return nil
}

func streamZipEntryToFile(f *zip.File, clean, dstPath string, opts ParseOptions, totalBytes *atomic.Int64, buf []byte) (int64, string, error) {
	rc, err := f.Open()
	if err != nil {
		return 0, "", fmt.Errorf("open entry %s: %w", clean, err)
	}
	defer rc.Close()

	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, "", fmt.Errorf("create staged file %s: %w", clean, err)
	}
	hasher := sha256.New()
	var fileSize int64
	for {
		n, rerr := rc.Read(buf)
		if n > 0 {
			fileSize += int64(n)
			if fileSize > opts.MaxFileBytes {
				_ = out.Close()
				return 0, "", fmt.Errorf("%w: %s exceeds %d bytes", ErrFileTooLarge, clean, opts.MaxFileBytes)
			}
			newTotal := totalBytes.Add(int64(n))
			if newTotal > opts.MaxTotalBytes {
				_ = out.Close()
				return 0, "", fmt.Errorf("%w: exceeds %d bytes", ErrPackageTooLarge, opts.MaxTotalBytes)
			}
			if _, werr := out.Write(buf[:n]); werr != nil {
				_ = out.Close()
				return 0, "", fmt.Errorf("write staged file %s: %w", clean, werr)
			}
			_, _ = hasher.Write(buf[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = out.Close()
			return 0, "", fmt.Errorf("read entry %s: %w", clean, rerr)
		}
	}
	if err := out.Close(); err != nil {
		return 0, "", fmt.Errorf("close staged file %s: %w", clean, err)
	}
	return fileSize, hex.EncodeToString(hasher.Sum(nil)), nil
}

func readFileBounded(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrFileTooLarge
	}
	return data, nil
}

func buildParsedPackage(fileSet map[string]struct{}, readFile func(rel string) ([]byte, bool)) (*ParsedPackage, error) {
	xmlBytes, ok := readFile("problem.xml")
	if !ok {
		return nil, ErrMissingProblemXML
	}

	var px polygonProblemXML
	if err := xml.Unmarshal(xmlBytes, &px); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformedXML, err)
	}

	pkg := &ParsedPackage{
		ShortName:      strings.TrimSpace(px.ShortName),
		TimeLimitSec:   1.0,
		MemoryLimitKB:  262144,
		CheckerPath:    strings.TrimSpace(px.Assets.Checker.Source.Path),
		CheckerType:    strings.TrimSpace(px.Assets.Checker.Source.Type),
		Interactor:     strings.TrimSpace(px.Assets.Interactor.Source.Path),
		InteractorType: strings.TrimSpace(px.Assets.Interactor.Source.Type),
	}

	// Detect testlib.h presence anywhere in the archive.
	for rel := range fileSet {
		if strings.EqualFold(path.Base(rel), "testlib.h") {
			pkg.HasTestlib = true
			if pkg.TestlibPath == "" || rel < pkg.TestlibPath {
				pkg.TestlibPath = rel
			}
		}
	}

	for _, n := range px.Names {
		val := strings.TrimSpace(n.Value)
		if val == "" {
			continue
		}
		if pkg.Title == "" || strings.EqualFold(n.Language, "vietnamese") || strings.EqualFold(n.Language, "english") {
			pkg.Title = val
			if strings.EqualFold(n.Language, "vietnamese") {
				break
			}
		}
	}
	if pkg.Title == "" {
		pkg.Title = pkg.ShortName
	}

	var yml strings.Builder
	if pkg.CheckerPath != "" {
		if clean, err := safeRelPath(pkg.CheckerPath); err == nil {
			if _, exists := fileSet[clean]; exists {
				pkg.CheckerPath = clean
				fmt.Fprintf(&yml, "custom_checker: %s\n", clean)
			}
		}
	}
	if pkg.Interactor != "" {
		if clean, err := safeRelPath(pkg.Interactor); err == nil {
			if _, exists := fileSet[clean]; exists {
				pkg.Interactor = clean
				fmt.Fprintf(&yml, "interactor: %s\n", clean)
			}
		}
	}

	var testLines []string
	if len(px.Judging.TestSets) > 0 {
		ts := px.Judging.TestSets[0]
		for _, candidate := range px.Judging.TestSets {
			if strings.EqualFold(candidate.Name, "tests") {
				ts = candidate
				break
			}
		}
		if ts.TimeLimitMs > 0 {
			pkg.TimeLimitSec = float64(ts.TimeLimitMs) / 1000.0
		}
		if ts.MemoryLimitBytes > 0 {
			pkg.MemoryLimitKB = int(ts.MemoryLimitBytes / 1024)
		}
		inPat := strings.TrimSpace(ts.InputPattern)
		ansPat := strings.TrimSpace(ts.AnswerPattern)
		if inPat == "" {
			inPat = "tests/%02d"
		}
		if ansPat == "" {
			ansPat = "tests/%02d.a"
		}
		if err := validatePathPattern(inPat); err != nil {
			return nil, fmt.Errorf("invalid input-path-pattern %q: %w", inPat, err)
		}
		if err := validatePathPattern(ansPat); err != nil {
			return nil, fmt.Errorf("invalid answer-path-pattern %q: %w", ansPat, err)
		}

		groupPts := make(map[string]float64, len(ts.Groups))
		pkg.Groups = make([]GroupInfo, 0, len(ts.Groups))
		for _, g := range ts.Groups {
			name := strings.TrimSpace(g.Name)
			if name == "" {
				continue
			}
			pts := 0.0
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(g.Points), 64); err == nil && parsed >= 0 {
				pts = parsed
				groupPts[name] = pts
			}
			var deps []string
			for _, d := range g.Dependencies {
				if dn := strings.TrimSpace(d.Group); dn != "" {
					deps = append(deps, dn)
				}
			}
			pkg.Groups = append(pkg.Groups, GroupInfo{
				Name:           name,
				Points:         pts,
				FeedbackPolicy: strings.TrimSpace(g.FeedbackPolicy),
				Dependencies:   deps,
			})
		}

		type testRef struct {
			inFile, outFile string
			sample          bool
			group           string
			points          float64
			hasPoints       bool
		}
		refs := make([]testRef, 0, len(ts.Tests))
		for i, t := range ts.Tests {
			inPath, err := safeRelPath(fmt.Sprintf(inPat, i+1))
			if err != nil {
				return nil, fmt.Errorf("unsafe generated input path: %w", err)
			}
			ansPath, err := safeRelPath(fmt.Sprintf(ansPat, i+1))
			if err != nil {
				return nil, fmt.Errorf("unsafe generated answer path: %w", err)
			}
			ref := testRef{
				inFile:  inPath,
				outFile: ansPath,
				sample:  t.Sample,
				group:   strings.TrimSpace(t.Group),
			}
			if p, err := strconv.ParseFloat(strings.TrimSpace(t.Points), 64); err == nil && p >= 0 {
				ref.points = p
				ref.hasPoints = true
			}
			refs = append(refs, ref)

			if t.Sample {
				sc := SampleCase{
					Index:      len(pkg.Samples) + 1,
					InputPath:  inPath,
					OutputPath: ansPath,
				}
				if b, ok := readFile(inPath); ok {
					sc.Input = truncateUTF8(string(b), maxSamplePreviewBytes)
				}
				if b, ok := readFile(ansPath); ok {
					sc.Output = truncateUTF8(string(b), maxSamplePreviewBytes)
				}
				pkg.Samples = append(pkg.Samples, sc)
			}
		}
		pkg.TestCount = len(refs)

		if len(groupPts) > 0 {
			byGroup := make(map[string][]testRef)
			order := make([]string, 0, len(groupPts))
			for _, ref := range refs {
				if _, seen := byGroup[ref.group]; !seen {
					order = append(order, ref.group)
				}
				byGroup[ref.group] = append(byGroup[ref.group], ref)
			}
			for _, gName := range order {
				pts := groupPts[gName]
				testLines = append(testLines, fmt.Sprintf("- points: %g", pts))
				testLines = append(testLines, "  batched:")
				for _, ref := range byGroup[gName] {
					testLines = append(testLines, fmt.Sprintf("  - {in: %s, out: %s}", ref.inFile, ref.outFile))
				}
			}
		} else if len(refs) > 0 {
			per := 100.0 / float64(len(refs))
			for _, ref := range refs {
				pts := per
				if ref.hasPoints {
					pts = ref.points
				}
				pre := ""
				if ref.sample {
					pre = ", is_pretest: true"
				}
				testLines = append(testLines, fmt.Sprintf("- {in: %s, out: %s, points: %.2f%s}", ref.inFile, ref.outFile, pts, pre))
			}
		}
	}

	yml.WriteString("test_cases:\n")
	for _, line := range testLines {
		yml.WriteString(line)
		yml.WriteByte('\n')
	}
	pkg.InitYML = yml.String()

	// Extract statements declared in problem.xml.
	seenStmt := make(map[string]struct{})
	for _, st := range px.Statements {
		rawPath := strings.TrimSpace(st.Path)
		if rawPath == "" {
			continue
		}
		clean, err := safeRelPath(rawPath)
		if err != nil {
			continue
		}
		raw, exists := readFile(clean)
		if !exists {
			continue
		}
		if _, dup := seenStmt[clean]; dup {
			continue
		}
		seenStmt[clean] = struct{}{}
		info := extractStatement(clean, strings.TrimSpace(st.Language), strings.TrimSpace(st.Type), raw, fileSet)
		pkg.Statements = append(pkg.Statements, info)
	}

	// Fallback discovery of statements when not declared in problem.xml.
	if len(pkg.Statements) == 0 {
		var candidates []string
		for rel := range fileSet {
			lower := strings.ToLower(rel)
			base := path.Base(lower)
			if strings.HasPrefix(lower, "statements/") &&
				(base == "problem.html" || base == "problem.tex" || base == "problem.md" || base == "statement.tex" || base == "statement.html") {
				candidates = append(candidates, rel)
			} else if base == "statement.tex" || base == "statement.html" || base == "statement.md" {
				candidates = append(candidates, rel)
			}
		}
		sort.Strings(candidates)
		for _, rel := range candidates {
			if raw, ok := readFile(rel); ok {
				info := extractStatement(rel, guessLangFromPath(rel), "", raw, fileSet)
				pkg.Statements = append(pkg.Statements, info)
			}
		}
	}

	if len(pkg.Statements) > 0 {
		pkg.Statement = pickPreferredStatement(pkg.Statements)
		imgSet := make(map[string]struct{})
		for _, s := range pkg.Statements {
			for _, img := range s.Images {
				imgSet[img] = struct{}{}
			}
		}
		for img := range imgSet {
			pkg.StatementImages = append(pkg.StatementImages, img)
		}
		sort.Strings(pkg.StatementImages)
	}

	return pkg, nil
}

func validatePathPattern(pat string) error {
	if pat == "" || strings.Contains(pat, "\\") || strings.HasPrefix(pat, "/") {
		return ErrUnsafePath
	}
	for _, seg := range strings.Split(pat, "/") {
		if seg == ".." {
			return ErrUnsafePath
		}
	}
	stripped := strings.ReplaceAll(pat, "%%", "")
	matches := reIntFormatVerb.FindAllString(stripped, -1)
	if len(matches) != 1 {
		return fmt.Errorf("expected exactly 1 integer format verb")
	}
	if strings.Count(stripped, "%") != 1 {
		return fmt.Errorf("unsupported format verb")
	}
	return nil
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes]
}
