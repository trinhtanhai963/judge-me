package handlers

import (
	"fmt"
	"strings"
	"testing"
)

func countDiffTypes(lines []diffLine) (eq, del, add int) {
	for _, l := range lines {
		switch l.Type {
		case "eq":
			eq++
		case "del":
			del++
		case "add":
			add++
		}
	}
	return eq, del, add
}

func makeNumberedLines(n int) []string {
	lines := make([]string, n)
	for i := 0; i < n; i++ {
		lines[i] = fmt.Sprintf("line %d", i+1)
	}
	return lines
}

func TestDiffIdentical600Lines(t *testing.T) {
	src := strings.Join(makeNumberedLines(600), "\n")
	lines, truncated := computeLineDiffBounded(src, src, maxDiffOutputLines)
	if truncated {
		t.Fatalf("expected truncated=false for identical 600-line source")
	}
	eq, del, add := countDiffTypes(lines)
	if eq != 600 || del != 0 || add != 0 {
		t.Fatalf("unexpected counts for identical 600 lines: eq=%d del=%d add=%d", eq, del, add)
	}
}

func TestDiffSingleMiddleChange500Lines(t *testing.T) {
	aLines := makeNumberedLines(500)
	bLines := append([]string(nil), aLines...)
	bLines[250] = "line 251 modified"

	lines, truncated := computeLineDiffBounded(
		strings.Join(aLines, "\n"),
		strings.Join(bLines, "\n"),
		maxDiffOutputLines,
	)
	if truncated {
		t.Fatalf("expected truncated=false for 500-line single change")
	}
	eq, del, add := countDiffTypes(lines)
	if eq != 499 || del != 1 || add != 1 {
		t.Fatalf("unexpected counts for 500-line single change: eq=%d del=%d add=%d", eq, del, add)
	}
}

func TestDiffHugeMiddlePreservesPrefixSuffix(t *testing.T) {
	aLines := makeNumberedLines(50)
	bLines := makeNumberedLines(50)
	for i := 0; i < 450; i++ {
		aLines = append(aLines, fmt.Sprintf("a_mid_%d", i))
		bLines = append(bLines, fmt.Sprintf("b_mid_%d", i))
	}
	for i := 0; i < 40; i++ {
		tail := fmt.Sprintf("tail_%d", i)
		aLines = append(aLines, tail)
		bLines = append(bLines, tail)
	}

	lines, truncated := computeLineDiffBounded(
		strings.Join(aLines, "\n"),
		strings.Join(bLines, "\n"),
		maxDiffOutputLines,
	)
	if truncated {
		t.Fatalf("expected truncated=false for 990 output lines")
	}
	eq, del, add := countDiffTypes(lines)
	if eq != 90 || del != 450 || add != 450 {
		t.Fatalf("expected eq=90 del=450 add=450, got eq=%d del=%d add=%d", eq, del, add)
	}
}

func TestDiffTruncatesLargeOutput(t *testing.T) {
	src := strings.Join(makeNumberedLines(2500), "\n")
	lines, truncated := computeLineDiffBounded(src, src, maxDiffOutputLines)
	if !truncated {
		t.Fatalf("expected truncated=true when output exceeds %d lines", maxDiffOutputLines)
	}
	if len(lines) != maxDiffOutputLines {
		t.Fatalf("expected %d capped lines, got %d", maxDiffOutputLines, len(lines))
	}
}
