package plagiarism

import (
	"hash/fnv"
	"math"
	"runtime"
	"sort"
	"sync"
	"unicode"
)

// SubmissionDoc represents one source submission to analyze.
type SubmissionDoc struct {
	SubmissionID int32
	UserID       int32
	Username     string
	Language     string
	Source       string
}

// Token holds a normalized source token and its 1-based source line number.
type Token struct {
	Text string
	Line int
}

// FingerprintPos holds a Winnowing hash and the 1-based line span of its k-gram.
type FingerprintPos struct {
	Hash      uint64
	LineStart int
	LineEnd   int
}

// MatchPair reports a suspiciously similar pair of submissions from distinct users.
type MatchPair struct {
	SubA               int32   `json:"sub_a"`
	UserA              string  `json:"user_a"`
	SubB               int32   `json:"sub_b"`
	UserB              string  `json:"user_b"`
	Language           string  `json:"language,omitempty"`
	Similarity         float64 `json:"similarity"`
	SharedFingerprints int     `json:"shared_fingerprints"`
	LineAStart         int     `json:"line_a_start"`
	LineAEnd           int     `json:"line_a_end"`
	LineBStart         int     `json:"line_b_start"`
	LineBEnd           int     `json:"line_b_end"`
}

// Options tunes K-gram size, Winnowing window, similarity threshold, and worker count.
type Options struct {
	KGram         int     `json:"k_gram"`
	Window        int     `json:"window"`
	MinSimilarity float64 `json:"min_similarity"`
	MaxPairs      int     `json:"max_pairs"`
	MaxPostings   int     `json:"max_postings,omitempty"`
	Workers       int     `json:"workers,omitempty"`
}

func DefaultOptions() Options {
	return Options{
		KGram:         5,
		Window:        4,
		MinSimilarity: 0.35,
		MaxPairs:      100,
		MaxPostings:   50,
		Workers:       0,
	}
}

// Tokenize normalizes source code by stripping comments/whitespace, mapping
// identifiers to "ID", numbers to "NUM", and strings to "STR".
func Tokenize(src string) []string {
	raw := TokenizeWithLines(src)
	out := make([]string, len(raw))
	for i, t := range raw {
		out[i] = t.Text
	}
	return out
}

// TokenizeWithLines normalizes source code while recording 1-based line numbers.
func TokenizeWithLines(src string) []Token {
	tokens := make([]Token, 0, len(src)/4)
	n := len(src)
	i := 0
	line := 1
	for i < n {
		ch := src[i]
		// Skip whitespace
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			if ch == '\n' {
				line++
			}
			i++
			continue
		}
		// Line comments // or #
		if (ch == '/' && i+1 < n && src[i+1] == '/') || ch == '#' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		// Block comments /* ... */
		if ch == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			continue
		}
		// String/char literals
		if ch == '"' || ch == '\'' {
			startLine := line
			q := ch
			i++
			for i < n && src[i] != q {
				if src[i] == '\n' {
					line++
				}
				if src[i] == '\\' && i+1 < n {
					if src[i+1] == '\n' {
						line++
					}
					i++
				}
				i++
			}
			if i < n {
				i++
			}
			tokens = append(tokens, Token{Text: "STR", Line: startLine})
			continue
		}
		// Numbers
		if ch >= '0' && ch <= '9' {
			for i < n && (isAlnumASCII(src[i]) || src[i] == '.') {
				i++
			}
			tokens = append(tokens, Token{Text: "NUM", Line: line})
			continue
		}
		// Identifiers & keywords
		if isIdentStart(ch) {
			start := i
			for i < n && isIdentPart(src[i]) {
				i++
			}
			word := src[start:i]
			if isStructuralKeyword(word) {
				tokens = append(tokens, Token{Text: word, Line: line})
			} else {
				tokens = append(tokens, Token{Text: "ID", Line: line})
			}
			continue
		}
		// Multi-char operators
		if i+1 < n {
			two := src[i : i+2]
			switch two {
			case "==", "!=", "<=", ">=", "&&", "||", "<<", ">>", "++", "--", "+=", "-=", "*=", "/=", "->":
				tokens = append(tokens, Token{Text: two, Line: line})
				i += 2
				continue
			}
		}
		if unicode.IsPrint(rune(ch)) {
			tokens = append(tokens, Token{Text: src[i : i+1], Line: line})
		}
		i++
	}
	return tokens
}

func isAlnumASCII(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}
func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}
func isIdentPart(b byte) bool { return isAlnumASCII(b) }

func isStructuralKeyword(w string) bool {
	switch w {
	case "if", "else", "for", "while", "do", "switch", "case", "break", "continue",
		"return", "def", "class", "import", "from", "elif", "try", "except",
		"struct", "int", "long", "double", "float", "char", "bool", "void",
		"vector", "map", "set", "sort", "auto", "const", "func", "range", "fn", "let", "mut":
		return true
	}
	return false
}

// Fingerprints computes the deduplicated set of Winnowing hashes for tokens.
func Fingerprints(tokens []string, k, w int) map[uint64]struct{} {
	withLines := make([]Token, len(tokens))
	for i, t := range tokens {
		withLines[i] = Token{Text: t, Line: 1}
	}
	pos := FingerprintsWithLines(withLines, k, w)
	out := make(map[uint64]struct{}, len(pos))
	for _, p := range pos {
		out[p.Hash] = struct{}{}
	}
	return out
}

// FingerprintsWithLines computes Winnowing hashes with their 1-based line spans.
func FingerprintsWithLines(tokens []Token, k, w int) []FingerprintPos {
	if k <= 0 {
		k = 5
	}
	if w <= 0 {
		w = 4
	}
	if len(tokens) == 0 {
		return nil
	}
	if len(tokens) < k {
		return []FingerprintPos{{
			Hash:      hashTokens(tokens),
			LineStart: tokens[0].Line,
			LineEnd:   tokens[len(tokens)-1].Line,
		}}
	}

	kCount := len(tokens) - k + 1
	hashes := make([]uint64, kCount)
	for i := 0; i < kCount; i++ {
		hashes[i] = hashTokens(tokens[i : i+k])
	}

	out := make([]FingerprintPos, 0, kCount/w+1)
	if kCount <= w {
		minPos := 0
		minH := hashes[0]
		for i := 1; i < len(hashes); i++ {
			if hashes[i] < minH {
				minH = hashes[i]
				minPos = i
			}
		}
		out = append(out, FingerprintPos{
			Hash:      minH,
			LineStart: tokens[minPos].Line,
			LineEnd:   tokens[minPos+k-1].Line,
		})
		return out
	}

	prevMinPos := -1
	for i := 0; i <= kCount-w; i++ {
		minPos := i
		minVal := hashes[i]
		for j := i + 1; j < i+w; j++ {
			if hashes[j] <= minVal {
				minVal = hashes[j]
				minPos = j
			}
		}
		if minPos != prevMinPos {
			out = append(out, FingerprintPos{
				Hash:      minVal,
				LineStart: tokens[minPos].Line,
				LineEnd:   tokens[minPos+k-1].Line,
			})
			prevMinPos = minPos
		}
	}
	return out
}

func hashTokens(tokens []Token) uint64 {
	h := fnv.New64a()
	for _, t := range tokens {
		_, _ = h.Write([]byte(t.Text))
		_, _ = h.Write([]byte{0})
	}
	return h.Sum64()
}

type lineSpan struct {
	start int
	end   int
}

func (s *lineSpan) expand(start, end int) {
	if start <= 0 {
		return
	}
	if end < start {
		end = start
	}
	if s.start == 0 || start < s.start {
		s.start = start
	}
	if end > s.end {
		s.end = end
	}
}

// Compare runs inverted-index Winnowing detection across docs from distinct users
// using a bounded worker pool for tokenization and fingerprinting.
func Compare(docs []SubmissionDoc, opts Options) []MatchPair {
	if len(docs) < 2 {
		return []MatchPair{}
	}
	if opts.KGram <= 0 {
		opts.KGram = 5
	}
	if opts.Window <= 0 {
		opts.Window = 4
	}
	if opts.MinSimilarity <= 0 {
		opts.MinSimilarity = 0.35
	}
	if opts.MaxPairs <= 0 {
		opts.MaxPairs = 100
	}
	if opts.MaxPostings <= 0 {
		opts.MaxPostings = 50
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers > len(docs) {
		workers = len(docs)
	}
	if workers < 1 {
		workers = 1
	}

	// Parallel tokenization & fingerprinting per document.
	docFPs := make([]map[uint64]lineSpan, len(docs))
	if workers == 1 {
		for idx, doc := range docs {
			docFPs[idx] = buildDocFingerprintMap(doc.Source, opts.KGram, opts.Window)
		}
	} else {
		jobs := make(chan int, len(docs))
		for i := range docs {
			jobs <- i
		}
		close(jobs)

		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					docFPs[idx] = buildDocFingerprintMap(docs[idx].Source, opts.KGram, opts.Window)
				}
			}()
		}
		wg.Wait()
	}

	inverted := make(map[uint64][]int)
	for idx, fpMap := range docFPs {
		for h := range fpMap {
			inverted[h] = append(inverted[h], idx)
		}
	}

	type pairKey struct{ a, b int }
	type pairStat struct {
		count int
		spanA lineSpan
		spanB lineSpan
	}
	shared := make(map[pairKey]*pairStat)
	for h, postings := range inverted {
		// Skip overly common boilerplate fingerprints appearing in too many solutions.
		if len(postings) > opts.MaxPostings {
			continue
		}
		for i := 0; i < len(postings); i++ {
			for j := i + 1; j < len(postings); j++ {
				a, b := postings[i], postings[j]
				if docs[a].UserID == docs[b].UserID {
					continue
				}
				if a > b {
					a, b = b, a
				}
				pk := pairKey{a, b}
				st := shared[pk]
				if st == nil {
					st = &pairStat{}
					shared[pk] = st
				}
				st.count++
				sa := docFPs[a][h]
				sb := docFPs[b][h]
				st.spanA.expand(sa.start, sa.end)
				st.spanB.expand(sb.start, sb.end)
			}
		}
	}

	pairs := make([]MatchPair, 0, len(shared))
	for pk, st := range shared {
		union := len(docFPs[pk.a]) + len(docFPs[pk.b]) - st.count
		if union <= 0 {
			continue
		}
		sim := float64(st.count) / float64(union)
		if sim < opts.MinSimilarity {
			continue
		}
		lang := docs[pk.a].Language
		if lang == "" {
			lang = docs[pk.b].Language
		}
		pairs = append(pairs, MatchPair{
			SubA:               docs[pk.a].SubmissionID,
			UserA:              docs[pk.a].Username,
			SubB:               docs[pk.b].SubmissionID,
			UserB:              docs[pk.b].Username,
			Language:           lang,
			Similarity:         math.Round(sim*1000) / 1000,
			SharedFingerprints: st.count,
			LineAStart:         st.spanA.start,
			LineAEnd:           st.spanA.end,
			LineBStart:         st.spanB.start,
			LineBEnd:           st.spanB.end,
		})
	}

	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].Similarity != pairs[j].Similarity {
			return pairs[i].Similarity > pairs[j].Similarity
		}
		if pairs[i].SharedFingerprints != pairs[j].SharedFingerprints {
			return pairs[i].SharedFingerprints > pairs[j].SharedFingerprints
		}
		if pairs[i].SubA != pairs[j].SubA {
			return pairs[i].SubA < pairs[j].SubA
		}
		return pairs[i].SubB < pairs[j].SubB
	})
	if len(pairs) > opts.MaxPairs {
		pairs = pairs[:opts.MaxPairs]
	}
	return pairs
}

func buildDocFingerprintMap(src string, k, w int) map[uint64]lineSpan {
	tokens := TokenizeWithLines(src)
	pos := FingerprintsWithLines(tokens, k, w)
	m := make(map[uint64]lineSpan, len(pos))
	for _, p := range pos {
		sp := m[p.Hash]
		sp.expand(p.LineStart, p.LineEnd)
		m[p.Hash] = sp
	}
	return m
}
