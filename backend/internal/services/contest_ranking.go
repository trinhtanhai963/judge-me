package services

import (
	"context"
	"encoding/json"

	"github.com/lib/pq"
)

type RankingFilter struct {
	Organizations []string
	HideVirtual   bool
}

// Use the same primary organization for display, filtering and counts.
const rankingOrganization = `COALESCE((SELECT o.name FROM organizations o
	JOIN organization_members om ON om.organization_id = o.id
	WHERE om.user_id = cp.user_id ORDER BY o.id LIMIT 1), '')::text`

// Apply after RANK() to preserve global ranks, before LIMIT to fill each page.
const rankingPredicate = `(NOT $2 OR COALESCE(cp.virtual, 0) = 0)
	AND (COALESCE(cardinality($3::text[]), 0) = 0 OR cp.organization = ANY($3::text[]))`

// Match the visible is_full flags: hidden post-freeze solves must not affect totals.
const rankingTotalsSQL = `
	WITH participants AS (
		SELECT cp.virtual, cp.format_data, ` + rankingOrganization + ` AS organization
		FROM contest_participations cp
		WHERE cp.contest_id = $1 AND cp.is_disqualified = FALSE
	), filtered AS (
		SELECT * FROM participants cp WHERE ` + rankingPredicate + `
	), solves AS (
		SELECT p.code, COUNT(*) AS solved
		FROM filtered f
		CROSS JOIN LATERAL jsonb_each(CASE WHEN jsonb_typeof(f.format_data) = 'object' THEN f.format_data ELSE '{}' END) cell
		JOIN contest_problems pr ON pr.contest_id = $1 AND pr.id::text = cell.key
		JOIN problems p ON p.id = pr.problem_id
		WHERE pr.points > 0 AND (cell.value->>'points')::float8 >= pr.points
		  AND NOT ($4 AND COALESCE(f.virtual, 0) = 0
		    AND (COALESCE((cell.value->>'is_frozen')::boolean, FALSE) OR COALESCE((cell.value->>'pending')::int, 0) > 0)
		    AND COALESCE((cell.value->>'frozen_points')::float8, 0) < pr.points)
		GROUP BY p.code
	)
	SELECT (SELECT COUNT(*) FROM filtered),
	       ARRAY(SELECT DISTINCT organization FROM participants WHERE organization <> '' ORDER BY organization),
	       COALESCE((SELECT jsonb_object_agg(code, solved) FROM solves), '{}'::jsonb)`

func (s *contestService) setRankingTotals(ctx context.Context, result *RankingResult, filter RankingFilter) error {
	var totals []byte
	err := s.db.QueryRowContext(ctx, rankingTotalsSQL, result.Contest.ID, filter.HideVirtual,
		pq.Array(filter.Organizations), result.IsFrozen).Scan(&result.Total, pq.Array(&result.AvailableOrganizations), &totals)
	if err != nil {
		return err
	}
	return json.Unmarshal(totals, &result.TotalAC)
}
