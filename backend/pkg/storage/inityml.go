package storage

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

// InitYMLTestCase describes a single test case or batch boundary when
// generating a DMOJ judge init.yml manifest.
type InitYMLTestCase struct {
	Type          string
	In            string
	Out           string
	Points        float64
	IsPretest     bool
	Checker       string
	OutputPrefix  *int32
	OutputLimit   *int32
	GeneratorArgs string
}

// InitYMLConfig holds problem-level settings and ordered test cases for init.yml.
type InitYMLConfig struct {
	Checker      string
	OutputPrefix *int32
	OutputLimit  *int32
	Generator    string
	TestCases    []InitYMLTestCase
}

// BuildInitYML renders a DMOJ-compatible init.yml document from the given
// configuration and ordered test cases (including S..E batch sections).
func BuildInitYML(cfg InitYMLConfig) string {
	var b strings.Builder

	checker := strings.TrimSpace(cfg.Checker)
	if checker == "" {
		checker = "standard"
	}
	b.WriteString("checker: ")
	b.WriteString(yamlQuote(checker))
	b.WriteByte('\n')

	if cfg.OutputPrefix != nil && *cfg.OutputPrefix > 0 {
		fmt.Fprintf(&b, "output_prefix_length: %d\n", *cfg.OutputPrefix)
	}
	if cfg.OutputLimit != nil && *cfg.OutputLimit > 0 {
		fmt.Fprintf(&b, "output_limit_length: %d\n", *cfg.OutputLimit)
	}
	if gen := strings.TrimSpace(cfg.Generator); gen != "" {
		b.WriteString("generator: ")
		b.WriteString(yamlQuote(gen))
		b.WriteByte('\n')
	}

	b.WriteString("test_cases:\n")

	inBatch := false
	for _, tc := range cfg.TestCases {
		kind := strings.ToUpper(strings.TrimSpace(tc.Type))
		if kind == "" {
			kind = "C"
		}
		switch kind {
		case "S":
			// Close an unclosed batch defensively if another S appears.
			inBatch = true
			fmt.Fprintf(&b, "- points: %s\n", formatPoints(tc.Points))
			if tc.IsPretest {
				b.WriteString("  is_pretest: true\n")
			}
			b.WriteString("  batched:\n")
		case "E":
			inBatch = false
		default:
			indent := ""
			if inBatch {
				indent = "  "
			}
			b.WriteString(indent)
			b.WriteString("- ")
			writtenField := false
			writeField := func(k, v string) {
				if writtenField {
					b.WriteString(indent)
					b.WriteString("  ")
				}
				b.WriteString(k)
				b.WriteString(": ")
				b.WriteString(v)
				b.WriteByte('\n')
				writtenField = true
			}

			if inFile := strings.TrimSpace(tc.In); inFile != "" {
				writeField("in", yamlQuote(inFile))
			}
			if outFile := strings.TrimSpace(tc.Out); outFile != "" {
				writeField("out", yamlQuote(outFile))
			}
			if !inBatch {
				writeField("points", formatPoints(tc.Points))
				if tc.IsPretest {
					writeField("is_pretest", "true")
				}
			}
			if c := strings.TrimSpace(tc.Checker); c != "" {
				writeField("checker", yamlQuote(c))
			}
			if tc.OutputPrefix != nil && *tc.OutputPrefix > 0 {
				writeField("output_prefix_length", strconv.Itoa(int(*tc.OutputPrefix)))
			}
			if tc.OutputLimit != nil && *tc.OutputLimit > 0 {
				writeField("output_limit_length", strconv.Itoa(int(*tc.OutputLimit)))
			}
			if ga := strings.TrimSpace(tc.GeneratorArgs); ga != "" {
				writeField("generator_args", yamlQuote(ga))
			}
			if !writtenField {
				b.WriteString("points: 0\n")
			}
		}
	}

	return b.String()
}

// WriteInitYML generates init.yml and writes it to "<problemCode>/init.yml".
func WriteInitYML(store Storage, problemCode string, cfg InitYMLConfig) error {
	content := BuildInitYML(cfg)
	target := ProblemPrefix(problemCode) + "/init.yml"
	_, err := store.Save(target, strings.NewReader(content))
	return err
}

// AutoDetectTestCases pairs input (.in, .inp) and output (.out, .ans, .sol, .ok)
// files sharing the same directory and stem, sorted in natural numeric order.
func AutoDetectTestCases(files []string, prefix string) []InitYMLTestCase {
	trimPrefix := strings.TrimSuffix(prefix, "/") + "/"

	type stemEntry struct {
		inPath  string
		outPath string
		outRank int
	}

	entries := make(map[string]*stemEntry)
	ensure := func(key string) *stemEntry {
		if e, ok := entries[key]; ok {
			return e
		}
		e := &stemEntry{}
		entries[key] = e
		return e
	}

	outPriority := map[string]int{
		".out": 1,
		".ans": 2,
		".sol": 3,
		".ok":  4,
	}

	for _, raw := range files {
		rel := strings.TrimPrefix(strings.ReplaceAll(raw, "\\", "/"), trimPrefix)
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" || strings.HasPrefix(rel, "__MACOSX/") {
			continue
		}
		base := path.Base(rel)
		if strings.HasPrefix(base, ".") || strings.EqualFold(rel, "init.yml") {
			continue
		}

		ext := path.Ext(base)
		lowerExt := strings.ToLower(ext)
		stem := strings.TrimSuffix(base, ext)
		dir := path.Dir(rel)
		key := stem
		if dir != "." && dir != "" {
			key = dir + "/" + stem
		}

		if lowerExt == ".in" || lowerExt == ".inp" {
			e := ensure(key)
			// Prefer .in over .inp only if empty, otherwise keep first deterministic pick.
			if e.inPath == "" || lowerExt == ".in" {
				e.inPath = rel
			}
			continue
		}
		if rank, ok := outPriority[lowerExt]; ok {
			e := ensure(key)
			if e.outPath == "" || rank < e.outRank {
				e.outPath = rel
				e.outRank = rank
			}
		}
	}

	var detected []InitYMLTestCase
	for _, e := range entries {
		if e.inPath == "" || e.outPath == "" {
			continue
		}
		detected = append(detected, InitYMLTestCase{
			Type:   "C",
			In:     e.inPath,
			Out:    e.outPath,
			Points: 10,
		})
	}

	sort.Slice(detected, func(i, j int) bool {
		di, dj := path.Dir(detected[i].In), path.Dir(detected[j].In)
		if di == "." {
			di = ""
		}
		if dj == "." {
			dj = ""
		}
		if di != dj {
			return naturalLess(di, dj)
		}
		return naturalLess(path.Base(detected[i].In), path.Base(detected[j].In))
	})

	return detected
}

func formatPoints(p float64) string {
	return strconv.FormatFloat(p, 'f', -1, 64)
}

func yamlQuote(s string) string {
	needsQuote := s == ""
	if !needsQuote {
		for _, r := range s {
			switch r {
			case ':', '#', '{', '}', '[', ']', ',', '&', '*', '!', '|', '>', '\'', '"', '%', '@', '`', '\n', '\r', '\t':
				needsQuote = true
			}
			if needsQuote {
				break
			}
		}
		if !needsQuote && (strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "?")) {
			needsQuote = true
		}
	}
	if !needsQuote {
		return s
	}
	return strconv.Quote(s)
}

// naturalLess compares two paths so "2.INP" < "10.INP" and "001/a.in" < "002/a.in".
func naturalLess(a, b string) bool {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		ca, cb := a[ia], b[ib]
		da, db := isDigit(ca), isDigit(cb)
		if da && db {
			ea, eb := ia, ib
			for ea < len(a) && isDigit(a[ea]) {
				ea++
			}
			for eb < len(b) && isDigit(b[eb]) {
				eb++
			}
			na, _ := strconv.ParseUint(a[ia:ea], 10, 64)
			nb, _ := strconv.ParseUint(b[ib:eb], 10, 64)
			if na != nb {
				return na < nb
			}
			if ea-ia != eb-ib {
				return (ea - ia) < (eb - ib)
			}
			ia, ib = ea, eb
			continue
		}
		if ca != cb {
			la, lb := toLowerASCII(ca), toLowerASCII(cb)
			if la != lb {
				return la < lb
			}
			return ca < cb
		}
		ia++
		ib++
	}
	return len(a) < len(b)
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func toLowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}
