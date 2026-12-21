package services

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"time"

	"vnoj-refresh/internal/cache"
	"vnoj-refresh/internal/repositories"
)

type rescoreStub struct {
	svcStubConn
	cache.Store
	commit, rollback, invalidated bool
	fail, partial                 bool
	ids, points                   string
	score, frozen                 float64
}

func (s *rescoreStub) Connect(context.Context) (driver.Conn, error) { return s, nil }
func (s *rescoreStub) Driver() driver.Driver                        { return svcStubDriver{} }
func (s *rescoreStub) Begin() (driver.Tx, error)                    { return s, nil }
func (s *rescoreStub) Commit() error                                { s.commit = true; return nil }
func (s *rescoreStub) Rollback() error                              { s.rollback = true; return nil }
func (s *rescoreStub) Del(context.Context, string) error            { return nil }
func (s *rescoreStub) DelByPrefix(_ context.Context, k string) error {
	s.invalidated = s.commit && k == cache.ScoreboardPrefix("abc")
	return nil
}

func (s *rescoreStub) QueryContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	start := time.Unix(0, 0)
	one := func(values ...driver.Value) driver.Rows {
		return &svcStubRows{cols: make([]string, len(values)), rows: [][]driver.Value{values}}
	}
	switch {
	case strings.Contains(q, "FROM contests WHERE key = $1 FOR UPDATE"):
		return one(1), nil
	case strings.Contains(q, "GetContestByID"), strings.Contains(q, "UpdateContest :one"):
		v := make([]driver.Value, 31)
		v[0], v[1], v[2], v[5], v[6], v[10], v[18] = 1, "abc", "ABC", start, start.Add(time.Hour), 10, "icpc"
		return one(v...), nil
	case strings.Contains(q, "FROM contest_problems WHERE contest_id"):
		return one(1, 10, 100.0, true), nil
	case strings.Contains(q, "GetProblemIDByCode"):
		return one(10), nil
	case strings.Contains(q, "ORDER BY id FOR UPDATE"):
		return one(7), nil
	case strings.Contains(q, "GetContestParticipationByID"):
		return one(7, 1, 2, 0, start, nil, nil, nil, false, nil), nil
	case strings.Contains(q, "cs.id, s.case_points, s.case_total"):
		return &svcStubRows{cols: make([]string, 14), rows: [][]driver.Value{
			{1, 10, 100.0, 1, start, "D", "AC", false, 11, 10.0, 10.0, 200.0, true, true},
			{2, 20, 50.0, 2, start.Add(51 * time.Minute), "D", "PAC", false, 12, 5.0, 10.0, 200.0, s.partial, true},
			{3, 30, 50.0, 3, start, "D", "PAC", false, 13, 5.0, 10.0, 200.0, true, false},
			{4, 40, 20.0, 4, start, "D", "AC", false, 14, nil, 0.0, 200.0, true, true},
			{5, 50, 0.0, 5, start, "G", "", false, 15, 5.0, 10.0, 200.0, true, true},
		}}, nil
	}
	return nil, errors.New("unexpected query: " + q)
}

func (s *rescoreStub) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	switch {
	case strings.Contains(q, "UPDATE contest_problems"):
	case strings.Contains(q, "DELETE FROM contest_problems") && strings.Contains(q, "NOT EXISTS"):
		return driver.RowsAffected(0), nil
	case strings.Contains(q, "UPDATE contest_submissions"):
		s.ids, s.points = args[0].Value.(string), args[1].Value.(string)
	case strings.Contains(q, "UPDATE contest_participations"):
		s.score, s.frozen = args[1].Value.(float64), args[5].Value.(float64)
		if s.fail {
			return nil, errors.New("score write failed")
		}
	default:
		return nil, errors.New("unexpected exec: " + q)
	}
	return driver.RowsAffected(1), nil
}

func TestContestRescore(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		manual, partial, fail bool
	}{
		{"manual", true, true, false},
		{"auto", false, false, false},
		{"manual rollback", true, false, true},
		{"auto rollback", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &rescoreStub{partial: tc.partial, fail: tc.fail}
			db := sql.OpenDB(s)
			defer db.Close()
			svc := NewContestService(repositories.New(db), db, nil, s, nil)
			var err error
			if tc.manual {
				_, err = svc.RecomputeContest(context.Background(), "abc")
			} else {
				_, err = svc.UpdateContest(context.Background(), "abc", ContestInput{Name: "ABC", StartTime: time.Unix(0, 0), EndTime: time.Unix(3600, 0), Problems: []ContestProblemInput{{ProblemCode: "a", Points: 200}}})
			}
			if (err != nil) != tc.fail || s.commit == tc.fail || s.rollback != tc.fail || s.invalidated == tc.fail {
				t.Fatalf("commit=%t rollback=%t invalidation=%t err=%v", s.commit, s.rollback, s.invalidated, err)
			}
			points, score := "{200,0,0}", 220.0
			if tc.partial {
				points, score = "{200,100,0}", 320
			}
			if s.ids != "{11,12,13}" || s.points != points || s.score != score || s.frozen != 220 {
				t.Fatalf("rescore %s => %s totals %v/%v err=%v", s.ids, s.points, s.score, s.frozen, err)
			}
		})
	}
}
