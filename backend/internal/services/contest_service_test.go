package services

import (
	"testing"
	"time"
)

func TestContestInputValidate(t *testing.T) {
	now := time.Now()
	validFormat := "icpc"
	badFormat := "unknown_format"

	cases := []struct {
		name     string
		in       ContestInput
		isCreate bool
		wantErr  bool
	}{
		{
			name: "valid icpc contest",
			in: ContestInput{
				Key:        "icpc-2026",
				Name:       "ICPC Regional",
				StartTime:  now,
				EndTime:    now.Add(5 * time.Hour),
				FormatName: &validFormat,
				Problems:   []ContestProblemInput{{ProblemCode: "A", Points: 1}},
			},
			isCreate: true,
		},
		{
			name: "duplicate problem in contest",
			in: ContestInput{
				Key:       "dup-prob",
				Name:      "Test",
				StartTime: now,
				EndTime:   now.Add(time.Hour),
				Problems:  []ContestProblemInput{{ProblemCode: "A", Points: 100}, {ProblemCode: "A", Points: 100}},
			},
			isCreate: true,
			wantErr:  true,
		},
		{
			name: "invalid format rejected",
			in: ContestInput{
				Key:        "bad-fmt",
				Name:       "Test",
				StartTime:  now,
				EndTime:    now.Add(time.Hour),
				FormatName: &badFormat,
			},
			isCreate: true,
			wantErr:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.in.validate(tc.isCreate)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validate() err = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
}

func TestComputeTieRanks(t *testing.T) {
	entries := []RankingEntry{
		{Username: "u1", Score: 200, TimeTaken: 100, IsVirtual: false},
		{Username: "u2", Score: 200, TimeTaken: 100, IsVirtual: false},
		{Username: "later", Score: 200, TimeTaken: 100, Tiebreaker: 30},
		{Username: "u3", Score: 200, TimeTaken: 150, IsVirtual: false},
		{Username: "u4", Score: 200, TimeTaken: 100, IsVirtual: true},
	}

	ComputeTieRanks(entries, 0)

	want := []int{1, 1, 3, 4, 5}
	for i, w := range want {
		if entries[i].Rank != w {
			t.Errorf("entries[%d].Rank = %d, want %d", i, entries[i].Rank, w)
		}
	}
}
