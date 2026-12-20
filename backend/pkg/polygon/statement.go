package polygon

import (
	"html"
	"path"
	"regexp"
	"sort"
	"strings"
)

var (
	reHTMLScriptStyle = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	reHTMLImg         = regexp.MustCompile(`(?is)<img[^>]+src\s*=\s*["']([^"']+)["'][^>]*>`)
	reHTMLTag         = regexp.MustCompile(`(?s)<[^>]+>`)
	reHTMLBlockTag    = regexp.MustCompile(`(?i)</?(p|div|br|li|tr|h[1-6]|pre|blockquote)\b[^>]*>`)

	reTexIncludeImg = regexp.MustCompile(`\\includegraphics(?:\s*\[[^\]]*\])?\s*\{([^}]+)\}`)
	reTexSection    = regexp.MustCompile(`\\(?:sub)*section\*?\s*\{([^}]*)\}`)
	reTexTextCmd    = regexp.MustCompile(`\\(?:textbf|textit|emph|texttt|underline|textsc|textsf|textrm)\s*\{([^}]*)\}`)
	reTexEnvBegin   = regexp.MustCompile(`\\begin\s*\{(?:itemize|enumerate|center|document|figure|table|tabular|quote|quotation|verbatim|lstlisting)\}(?:\[[^\]]*\])?(?:\{[^}]*\})?`)
	reTexEnvEnd     = regexp.MustCompile(`\\end\s*\{(?:itemize|enumerate|center|document|figure|table|tabular|quote|quotation|verbatim|lstlisting)\}`)
	reTexComment    = regexp.MustCompile(`(?m)(^|[^\\])%.*$`)
	reTexItem       = regexp.MustCompile(`(?m)^\s*\\item(?:\s*\[[^\]]*\])?\s*`)
	reTexHref       = regexp.MustCompile(`\\href\s*\{([^}]*)\}\s*\{([^}]*)\}`)
	reTexCaption    = regexp.MustCompile(`\\caption\s*\{([^}]*)\}`)
	reTexGenericCmd = regexp.MustCompile(`\\(?:par|newline|clearpage|newpage|noindent|centering|medskip|smallskip|bigskip|hrule|maketitle|tableofcontents)\b`)

	reMdImg      = regexp.MustCompile(`!\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	reMultiBlank = regexp.MustCompile(`\n{3,}`)
)

// extractStatement converts a Polygon statement file (HTML, LaTeX, Markdown, or
// plain text) into cleaned Markdown/text suitable for problems.description, and
// returns normalized archive-relative image references that exist in fileSet.
func extractStatement(relPath, lang, mimeType string, raw []byte, fileSet map[string]struct{}) StatementInfo {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lowerExt := strings.ToLower(path.Ext(relPath))
	lowerType := strings.ToLower(strings.TrimSpace(mimeType))

	var md string
	var imgRefs []string

	switch {
	case strings.Contains(lowerType, "html") || lowerExt == ".html" || lowerExt == ".htm":
		if lowerType == "" {
			mimeType = "text/html"
		}
		md, imgRefs = htmlToMarkdown(text)
	case strings.Contains(lowerType, "tex") || lowerExt == ".tex":
		if lowerType == "" {
			mimeType = "application/x-tex"
		}
		md, imgRefs = texToMarkdown(text)
	default:
		if mimeType == "" {
			if lowerExt == ".md" || lowerExt == ".markdown" {
				mimeType = "text/markdown"
			} else {
				mimeType = "text/plain"
			}
		}
		md = strings.TrimSpace(reMultiBlank.ReplaceAllString(text, "\n\n"))
		for _, m := range reMdImg.FindAllStringSubmatch(text, -1) {
			if len(m) > 1 {
				imgRefs = append(imgRefs, m[1])
			}
		}
	}

	resolved := resolveStatementImages(path.Dir(relPath), imgRefs, fileSet)
	return StatementInfo{
		Language: lang,
		Type:     mimeType,
		Path:     relPath,
		Markdown: md,
		Images:   resolved,
	}
}

func htmlToMarkdown(src string) (string, []string) {
	var imgs []string
	for _, m := range reHTMLImg.FindAllStringSubmatch(src, -1) {
		if len(m) > 1 {
			imgs = append(imgs, strings.TrimSpace(m[1]))
		}
	}
	cleaned := reHTMLScriptStyle.ReplaceAllString(src, "")
	cleaned = reHTMLImg.ReplaceAllStringFunc(cleaned, func(match string) string {
		sub := reHTMLImg.FindStringSubmatch(match)
		if len(sub) > 1 {
			return "\n![](" + strings.TrimSpace(sub[1]) + ")\n"
		}
		return ""
	})
	cleaned = reHTMLBlockTag.ReplaceAllString(cleaned, "\n")
	cleaned = reHTMLTag.ReplaceAllString(cleaned, "")
	cleaned = html.UnescapeString(cleaned)
	lines := strings.Split(cleaned, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	out := strings.Join(lines, "\n")
	out = strings.TrimSpace(reMultiBlank.ReplaceAllString(out, "\n\n"))
	return out, imgs
}

func texToMarkdown(src string) (string, []string) {
	var imgs []string
	// Remove unescaped LaTeX comments.
	cleaned := reTexComment.ReplaceAllString(src, "$1")

	// Extract image references and replace with markdown image syntax.
	cleaned = reTexIncludeImg.ReplaceAllStringFunc(cleaned, func(match string) string {
		sub := reTexIncludeImg.FindStringSubmatch(match)
		if len(sub) > 1 {
			ref := strings.TrimSpace(sub[1])
			imgs = append(imgs, ref)
			return "\n![](" + ref + ")\n"
		}
		return ""
	})

	// Convert common structural macros while leaving math ($...$, $$...$$, \(...\), \[...\]) intact.
	cleaned = reTexSection.ReplaceAllString(cleaned, "\n\n## $1\n\n")
	cleaned = reTexHref.ReplaceAllString(cleaned, "[$2]($1)")
	cleaned = reTexCaption.ReplaceAllString(cleaned, "\n*$1*\n")
	cleaned = reTexEnvBegin.ReplaceAllString(cleaned, "\n")
	cleaned = reTexEnvEnd.ReplaceAllString(cleaned, "\n")
	cleaned = reTexItem.ReplaceAllString(cleaned, "- ")
	cleaned = reTexGenericCmd.ReplaceAllString(cleaned, "\n")

	// Apply inline text formatting macros iteratively for nested cases (e.g. \textbf{\emph{x}}).
	for i := 0; i < 3; i++ {
		next := reTexTextCmd.ReplaceAllString(cleaned, "$1")
		if next == cleaned {
			break
		}
		cleaned = next
	}

	cleaned = strings.ReplaceAll(cleaned, `\\`, "\n")
	cleaned = strings.ReplaceAll(cleaned, `\ `, " ")
	lines := strings.Split(cleaned, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	out := strings.Join(lines, "\n")
	out = strings.TrimSpace(reMultiBlank.ReplaceAllString(out, "\n\n"))
	return out, imgs
}

func resolveStatementImages(stmtDir string, refs []string, fileSet map[string]struct{}) []string {
	if len(refs) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" || strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "data:") {
			continue
		}
		// Reject backslash / absolute / escaping refs.
		if strings.Contains(ref, "\\") || strings.HasPrefix(ref, "/") {
			continue
		}
		candidate := ref
		if stmtDir != "" && stmtDir != "." {
			candidate = path.Join(stmtDir, ref)
		}
		clean, err := safeRelPath(candidate)
		if err != nil {
			// Fall back to direct ref check only if itself is a safe relative path.
			clean, err = safeRelPath(ref)
			if err != nil {
				continue
			}
		}
		if _, exists := fileSet[clean]; exists {
			if _, dup := seen[clean]; !dup {
				seen[clean] = struct{}{}
				out = append(out, clean)
			}
			continue
		}
		// Try common raster/vector extensions for LaTeX \includegraphics{fig1}.
		if path.Ext(clean) == "" {
			for _, ext := range []string{".png", ".jpg", ".jpeg", ".svg", ".webp", ".gif"} {
				try := clean + ext
				if _, exists := fileSet[try]; exists {
					if _, dup := seen[try]; !dup {
						seen[try] = struct{}{}
						out = append(out, try)
					}
					break
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func pickPreferredStatement(stmts []StatementInfo) StatementInfo {
	if len(stmts) == 0 {
		return StatementInfo{}
	}
	score := func(s StatementInfo) int {
		pts := 0
		switch strings.ToLower(s.Language) {
		case "vietnamese", "vi":
			pts += 100
		case "english", "en":
			pts += 50
		}
		switch strings.ToLower(s.Type) {
		case "text/markdown":
			pts += 20
		case "application/x-tex":
			pts += 15
		case "text/html":
			pts += 10
		}
		return pts
	}
	best := stmts[0]
	bestScore := score(best)
	for _, s := range stmts[1:] {
		if sc := score(s); sc > bestScore {
			best = s
			bestScore = sc
		}
	}
	return best
}

func guessLangFromPath(relPath string) string {
	parts := strings.Split(relPath, "/")
	for i := 0; i < len(parts)-1; i++ {
		if strings.EqualFold(parts[i], "statements") && i+1 < len(parts) {
			next := parts[i+1]
			if next == ".html" && i+2 < len(parts) {
				return parts[i+2]
			}
			if !strings.Contains(next, ".") {
				return next
			}
		}
	}
	return "english"
}
