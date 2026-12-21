package middleware

import (
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/internal/repositories"
	"vnoj-refresh/pkg/participation"
)

// LocalParticipation holds *CurrentParticipation for the request, or nil.
const LocalParticipation = "participation"

// CurrentParticipation is the contest the requester is sitting in. It is the Go
// equivalent of Django's `request.participation` / `request.in_contest`
// (judge/middleware.py:131-144): resolved once per request so every handler and
// every page agrees, instead of each endpoint deciding for itself.
type CurrentParticipation struct {
	ID               int32     `json:"id"`
	ContestID        int32     `json:"contest_id"`
	ContestKey       string    `json:"key"`
	ContestName      string    `json:"name"`
	Virtual          int32     `json:"virtual"`
	RealStart        time.Time `json:"real_start"`
	EndTime          time.Time `json:"end_time"`
	SecondsRemaining int64     `json:"seconds_remaining"`
}

// ContestMiddleware attaches the current participation and, like Django's
// Profile.update_contest() (judge/models/profile.py:476), drops it once the
// participant's own window has closed. Without this the user stays "in" a
// contest forever and submissions keep being attributed to it.
func ContestMiddleware(db *sql.DB, logger *slog.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		c.Locals(LocalParticipation, (*CurrentParticipation)(nil))

		userID := UserID(c)
		if userID == 0 {
			return c.Next()
		}

		if user, _ := c.Locals(LocalUser).(*repositories.User); user != nil && user.CurrentContestID == nil {
			return c.Next()
		}

		var cur CurrentParticipation
		var window participation.Window
		err := db.QueryRowContext(c.Context(), `
			SELECT cp.id, c.id, c.key, c.name, c.start_time, c.end_time,
			       (EXTRACT(EPOCH FROM c.time_limit) * 1000000)::bigint, cp.real_start, COALESCE(cp.virtual, 0)
			FROM users u
			JOIN contest_participations cp ON cp.id = u.current_contest_id AND cp.user_id = u.id
			JOIN contests c ON c.id = cp.contest_id
			WHERE u.id = $1 AND cp.is_disqualified = FALSE`, userID).Scan(
			&cur.ID, &cur.ContestID, &cur.ContestKey, &cur.ContestName, &window.ContestStart,
			&window.ContestEnd, &window.TimeLimitMicros, &window.RealStart, &window.Virtual)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				logger.Warn("failed to resolve current participation", "user_id", userID, "err", err)
				c.Locals("participation_lookup_failed", true)
			}
			return c.Next()
		}

		now := time.Now()
		if window.Ended(now) {
			// Django removes the contest from the profile here, so the user is no
			// longer "in contest" on any page. Logged because it silently stops
			// submissions counting — if this fires unexpectedly, the window maths
			// is wrong, not the user.
			logger.Info("participation window closed; leaving contest",
				"user_id", userID, "contest", cur.ContestKey, "virtual", window.Virtual,
				"real_start", window.RealStart, "window_end", window.End(), "now", now)
			if _, err := db.ExecContext(c.Context(), `UPDATE users SET current_contest_id = NULL
				WHERE id = $1 AND current_contest_id = $2`, userID, cur.ID); err != nil {
				logger.Warn("failed to clear expired participation", "user_id", userID, "err", err)
			}
			return c.Next()
		}

		if window.Started(now) {
			cur.Virtual = window.Virtual
			cur.RealStart = window.RealStart
			cur.EndTime = window.End()
			cur.SecondsRemaining = int64(window.Remaining(now).Seconds())
			c.Locals(LocalParticipation, &cur)
		}
		return c.Next()
	}
}

// ParticipationLookupFailed distinguishes an unavailable scope from a standalone request.
func ParticipationLookupFailed(c *fiber.Ctx) bool {
	return c.Locals("participation_lookup_failed") == true
}

// Participation returns the contest the requester is in, or nil.
func Participation(c *fiber.Ctx) *CurrentParticipation {
	if p, ok := c.Locals(LocalParticipation).(*CurrentParticipation); ok {
		return p
	}
	return nil
}

// InContest reports whether the requester is sitting in any contest.
func InContest(c *fiber.Ctx) bool { return Participation(c) != nil }
