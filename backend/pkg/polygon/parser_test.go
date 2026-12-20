package polygon

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeTestZipFile(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "pkg.zip")
	if err := os.WriteFile(p, buildTestZip(t, files), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseZipGeneratesInitYMLAndHashes(t *testing.T) {
	raw := buildTestZip(t, map[string]string{
		"problem.xml": `<?xml version="1.0" encoding="utf-8"?>
<problem short-name="sumab">
  <names>
    <name language="english" value="A Plus B"/>
    <name language="vietnamese" value="Cong A va B"/>
  </names>
  <judging>
    <testset name="tests">
      <time-limit>1500</time-limit>
      <memory-limit>268435456</memory-limit>
      <input-path-pattern>tests/%02d</input-path-pattern>
      <answer-path-pattern>tests/%02d.a</answer-path-pattern>
      <tests>
        <test method="manual" sample="true" group="g1"/>
        <test method="manual" group="g2"/>
      </tests>
      <groups>
        <group name="g1" points="40"/>
        <group name="g2" points="60"/>
      </groups>
    </testset>
  </judging>
  <assets>
    <checker><source path="files/check.cpp"/></checker>
  </assets>
</problem>`,
		"tests/01":        "2 3\n",
		"tests/01.a":      "5\n",
		"tests/02":        "10 20\n",
		"tests/02.a":      "30\n",
		"files/check.cpp": "int main(){return 0;}",
	})

	pkg, err := ParseZipBytes(raw)
	if err != nil {
		t.Fatalf("ParseZipBytes: %v", err)
	}
	if pkg.ShortName != "sumab" || pkg.Title != "Cong A va B" {
		t.Errorf("unexpected metadata: %+v", pkg)
	}
	if pkg.TimeLimitSec != 1.5 || pkg.MemoryLimitKB != 262144 {
		t.Errorf("limits = %.2fs / %dKB", pkg.TimeLimitSec, pkg.MemoryLimitKB)
	}
	if pkg.TestCount != 2 {
		t.Errorf("TestCount = %d, want 2", pkg.TestCount)
	}
	if !strings.Contains(pkg.InitYML, "custom_checker: files/check.cpp") {
		t.Errorf("missing custom_checker in init.yml:\n%s", pkg.InitYML)
	}
	if !strings.Contains(pkg.InitYML, "- points: 40") || !strings.Contains(pkg.InitYML, "batched:") {
		t.Errorf("missing grouped batches in init.yml:\n%s", pkg.InitYML)
	}
	for _, f := range pkg.Files {
		if len(f.SHA256) != 64 {
			t.Errorf("bad sha256 for %s: %q", f.RelPath, f.SHA256)
		}
	}
}

func TestParseZipFileSubtasksTestlibStatementAndImages(t *testing.T) {
	zipPath := writeTestZipFile(t, map[string]string{
		"problem.xml": `<?xml version="1.0" encoding="utf-8"?>
<problem short-name="graph_subtask">
  <names>
    <name language="english" value="Graph Subtasks"/>
  </names>
  <statements>
    <statement language="english" type="application/x-tex" path="statements/english/problem.tex"/>
  </statements>
  <judging>
    <testset name="tests">
      <time-limit>2000</time-limit>
      <memory-limit>536870912</memory-limit>
      <input-path-pattern>tests/%02d</input-path-pattern>
      <answer-path-pattern>tests/%02d.a</answer-path-pattern>
      <tests>
        <test method="manual" sample="true" group="sub1"/>
        <test method="generator" group="sub1"/>
        <test method="generator" group="sub2"/>
      </tests>
      <groups>
        <group name="sub1" points="30" feedback-policy="complete"/>
        <group name="sub2" points="70" feedback-policy="icpc">
          <dependencies>
            <dependency group="sub1"/>
          </dependencies>
        </group>
      </groups>
    </testset>
  </judging>
  <assets>
    <checker><source path="files/check.cpp" type="cpp.g++17"/></checker>
    <interactor><source path="files/interactor.cpp" type="cpp.g++17"/></interactor>
  </assets>
</problem>`,
		"files/testlib.h":                "// testlib header",
		"files/check.cpp":                "#include \"testlib.h\"\nint main(){return 0;}",
		"files/interactor.cpp":           "#include \"testlib.h\"\nint main(){return 0;}",
		"statements/english/problem.tex": "Given a graph with $n$ nodes and \\textbf{m} edges.\n\\includegraphics[width=0.5\\textwidth]{fig1}\n\\begin{itemize}\\item $1 \\le n \\le 10^5$\\end{itemize}\n",
		"statements/english/fig1.png":    "\x89PNG\r\n\x1a\nfake",
		"tests/01":                       "3 2\n1 2\n2 3\n",
		"tests/01.a":                     "2\n",
		"tests/02":                       "4 3\n1 2\n2 3\n3 4\n",
		"tests/02.a":                     "3\n",
		"tests/03":                       "5 4\n1 2\n2 3\n3 4\n4 5\n",
		"tests/03.a":                     "4\n",
	})

	pkg, err := ParseZipFile(zipPath)
	if err != nil {
		t.Fatalf("ParseZipFile: %v", err)
	}
	if !pkg.HasTestlib || pkg.TestlibPath != "files/testlib.h" {
		t.Errorf("expected testlib detection, got HasTestlib=%v path=%q", pkg.HasTestlib, pkg.TestlibPath)
	}
	if pkg.CheckerPath != "files/check.cpp" || pkg.Interactor != "files/interactor.cpp" {
		t.Errorf("unexpected checker/interactor: %q / %q", pkg.CheckerPath, pkg.Interactor)
	}
	if !strings.Contains(pkg.InitYML, "interactor: files/interactor.cpp") {
		t.Errorf("missing interactor in init.yml:\n%s", pkg.InitYML)
	}
	if len(pkg.Groups) != 2 || len(pkg.Groups[1].Dependencies) != 1 || pkg.Groups[1].Dependencies[0] != "sub1" {
		t.Errorf("unexpected groups/dependencies: %+v", pkg.Groups)
	}
	if len(pkg.Samples) != 1 || strings.TrimSpace(pkg.Samples[0].Output) != "2" {
		t.Errorf("unexpected samples: %+v", pkg.Samples)
	}
	if !strings.Contains(pkg.Statement.Markdown, "$n$ nodes") || !strings.Contains(pkg.Statement.Markdown, "m edges") {
		t.Errorf("unexpected statement markdown: %q", pkg.Statement.Markdown)
	}
	if len(pkg.StatementImages) != 1 || pkg.StatementImages[0] != "statements/english/fig1.png" {
		t.Errorf("unexpected statement images: %+v", pkg.StatementImages)
	}

	// Test streaming StageZipToDir leaves Content nil and commits init.yml atomically.
	destDir := filepath.Join(t.TempDir(), "staged_prob")
	staged, err := StageZipToDir(zipPath, destDir, ParseOptions{Workers: 2})
	if err != nil {
		t.Fatalf("StageZipToDir: %v", err)
	}
	for _, f := range staged.Files {
		if f.Content != nil {
			t.Errorf("expected streamed file %s Content=nil", f.RelPath)
		}
	}
	if _, err := os.Stat(filepath.Join(destDir, "init.yml")); err != nil {
		t.Errorf("missing staged init.yml: %v", err)
	}
	if _, err := os.Stat(filepath.Join(destDir, "statements/english/fig1.png")); err != nil {
		t.Errorf("missing staged image: %v", err)
	}
}

func TestParseZipRejectsZipSlip(t *testing.T) {
	cases := []struct {
		name string
		path string
	}{
		{"parent traversal", "../escape.sh"},
		{"nested traversal", "tests/../../escape.sh"},
		{"collapsed traversal", "tests/../secret.txt"},
		{"absolute path", "/etc/passwd"},
		{"backslash", `tests\..\escape.sh`},
		{"backslash plain", `tests\01`},
		{"drive letter", `C:/Windows/win.ini`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := buildTestZip(t, map[string]string{
				"problem.xml": `<problem short-name="bad"/>`,
				tc.path:       "echo oops",
			})
			_, err := ParseZipBytes(raw)
			if err == nil || !errors.Is(err, ErrUnsafePath) {
				t.Fatalf("expected ErrUnsafePath for %q, got %v", tc.path, err)
			}
		})
	}
}

func TestParseZipRejectsDuplicateEntries(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, entry := range []struct{ name, body string }{
		{"problem.xml", `<problem short-name="dup"/>`},
		{"tests/01", "1\n"},
		{"tests/01", "2\n"},
	} {
		w, err := zw.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(entry.body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_, err := ParseZipBytes(buf.Bytes())
	if !errors.Is(err, ErrDuplicateEntry) {
		t.Fatalf("expected ErrDuplicateEntry, got %v", err)
	}
}

func TestParseZipRejectsExpansionCapsAndEntryLimit(t *testing.T) {
	// Single-file cap test using ParseZipFileWithOptions.
	big := strings.Repeat("A", 8*1024)
	zipPath := writeTestZipFile(t, map[string]string{
		"problem.xml": `<problem short-name="bomb"/>`,
		"tests/01":    big,
	})
	if _, err := ParseZipFileWithOptions(zipPath, ParseOptions{MaxFileBytes: 4 * 1024}); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge, got %v", err)
	}

	// Total package cap test.
	zipPath2 := writeTestZipFile(t, map[string]string{
		"problem.xml": `<problem short-name="bomb2"/>`,
		"tests/01":    strings.Repeat("B", 3*1024),
		"tests/02":    strings.Repeat("C", 3*1024),
	})
	if _, err := ParseZipFileWithOptions(zipPath2, ParseOptions{MaxFileBytes: 4 * 1024, MaxTotalBytes: 4 * 1024}); !errors.Is(err, ErrPackageTooLarge) {
		t.Fatalf("expected ErrPackageTooLarge, got %v", err)
	}

	// Entry count cap test.
	files := map[string]string{"problem.xml": `<problem short-name="many"/>`}
	for i := 0; i < 10; i++ {
		files[fmt.Sprintf("tests/%02d", i+1)] = "1\n"
	}
	zipPath3 := writeTestZipFile(t, files)
	if _, err := ParseZipFileWithOptions(zipPath3, ParseOptions{MaxEntries: 5}); !errors.Is(err, ErrTooManyEntries) {
		t.Fatalf("expected ErrTooManyEntries, got %v", err)
	}
}

func TestParseZipRejectsMalformedAndMissingXML(t *testing.T) {
	rawMalformed := buildTestZip(t, map[string]string{
		"problem.xml": `<problem short-name="broken"><unclosed>`,
	})
	if _, err := ParseZipBytes(rawMalformed); !errors.Is(err, ErrMalformedXML) {
		t.Fatalf("expected ErrMalformedXML, got %v", err)
	}

	rawMissing := buildTestZip(t, map[string]string{
		"tests/01": "1\n",
	})
	if _, err := ParseZipBytes(rawMissing); !errors.Is(err, ErrMissingProblemXML) {
		t.Fatalf("expected ErrMissingProblemXML, got %v", err)
	}
}
