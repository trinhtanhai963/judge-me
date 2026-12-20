package storage

import (
	"io"
	"strings"
	"testing"
)

func TestBuildInitYML_StandaloneAndBatched(t *testing.T) {
	prefix := int32(512)
	limit := int32(4096)

	out := BuildInitYML(InitYMLConfig{
		Checker:      "floats",
		OutputPrefix: &prefix,
		OutputLimit:  &limit,
		Generator:    "gen.cpp",
		TestCases: []InitYMLTestCase{
			{Type: "C", In: "01.in", Out: "01.out", Points: 10, IsPretest: true},
			{Type: "S", Points: 30},
			{Type: "C", In: "batch/1.inp", Out: "batch/1.out", Checker: "identical", GeneratorArgs: "10 20"},
			{Type: "C", In: "batch/2.inp", Out: "batch/2.out"},
			{Type: "E"},
			{Type: "C", In: "03:special.in", Out: "03:special.out", Points: 60},
		},
	})

	wants := []string{
		"checker: floats\n",
		"output_prefix_length: 512\n",
		"output_limit_length: 4096\n",
		"generator: gen.cpp\n",
		"test_cases:\n",
		"- in: 01.in\n  out: 01.out\n  points: 10\n  is_pretest: true\n",
		"- points: 30\n  batched:\n",
		"  - in: batch/1.inp\n    out: batch/1.out\n    checker: identical\n    generator_args: 10 20\n",
		"  - in: batch/2.inp\n    out: batch/2.out\n",
		"- in: \"03:special.in\"\n  out: \"03:special.out\"\n  points: 60\n",
	}

	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("BuildInitYML output missing %q\nGot:\n%s", w, out)
		}
	}
}

func TestAutoDetectTestCases_NaturalOrderAndNested(t *testing.T) {
	files := []string{
		"aplusb/init.yml",
		"aplusb/__MACOSX/._1.INP",
		"aplusb/.DS_Store",
		"aplusb/10.INP",
		"aplusb/10.OUT",
		"aplusb/2.INP",
		"aplusb/2.ANS",
		"aplusb/1.INP",
		"aplusb/1.OUT",
		"aplusb/001/GIAIMA.INP",
		"aplusb/001/GIAIMA.OUT",
		"aplusb/002/GIAIMA.INP",
		"aplusb/002/GIAIMA.OUT",
		"aplusb/unpaired.in",
	}

	cases := AutoDetectTestCases(files, "aplusb")
	if len(cases) != 5 {
		t.Fatalf("got %d cases, want 5: %+v", len(cases), cases)
	}

	wantIns := []string{"1.INP", "2.INP", "10.INP", "001/GIAIMA.INP", "002/GIAIMA.INP"}
	wantOuts := []string{"1.OUT", "2.ANS", "10.OUT", "001/GIAIMA.OUT", "002/GIAIMA.OUT"}
	for i := range cases {
		if cases[i].In != wantIns[i] || cases[i].Out != wantOuts[i] {
			t.Errorf("case[%d] = (%s, %s), want (%s, %s)", i, cases[i].In, cases[i].Out, wantIns[i], wantOuts[i])
		}
		if cases[i].Points != 10 || cases[i].Type != "C" {
			t.Errorf("case[%d] defaults = (%s, %v), want (C, 10)", i, cases[i].Type, cases[i].Points)
		}
	}
}

func TestWriteInitYML_Roundtrip(t *testing.T) {
	s := newTestStore(t)
	err := WriteInitYML(s, "aplusb", InitYMLConfig{
		Checker: "standard",
		TestCases: []InitYMLTestCase{
			{Type: "C", In: "1.in", Out: "1.out", Points: 100},
		},
	})
	if err != nil {
		t.Fatalf("WriteInitYML: %v", err)
	}

	rc, err := s.Open("aplusb/init.yml")
	if err != nil {
		t.Fatalf("Open init.yml: %v", err)
	}
	defer rc.Close()

	raw, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	got := string(raw)
	if !strings.Contains(got, "checker: standard") || !strings.Contains(got, "in: 1.in") || !strings.Contains(got, "points: 100") {
		t.Errorf("unexpected init.yml contents:\n%s", got)
	}
}
