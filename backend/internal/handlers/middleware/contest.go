package middleware

import (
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
func ContestMiddleware(repo *repositories.Queries, logger *slog.Logger) fiber.Handler {
	return func(c *fiber.Ctx) error {
		c.Locals(LocalParticipation, (*CurrentParticipation)(nil))

		userID := UserID(c)
		if userID == 0 {
			return c.Next()
		}

		var user *repositories.User
		if cached, ok := c.Locals(LocalUser).(*repositories.User); ok && cached != nil {
			user = cached
		} else {
			u, err := repo.GetUserByID(c.Context(), userID)
			if err != nil {
				return c.Next()
			}
			user = &u
		}
		if user.CurrentContestID == nil {
			return c.Next()
		}

		cur, err := repo.GetCurrentContestForUser(c.Context(), *user.CurrentContestID)
		if err != nil {
			// Participation vanished (contest deleted): clear the stale pointer.
			_ = repo.SetUserCurrentContest(c.Context(), repositories.SetUserCurrentContestParams{
				ID:               userID,
				CurrentContestID: nil,
			})
			return c.Next()
		}

		var virtual int32
		if cur.Virtual != nil {
			virtual = *cur.Virtual
		}

		window := participation.Window{
			ContestStart:    cur.StartTime,
			ContestEnd:      cur.EndTime,
			TimeLimitMicros: cur.TimeLimit,
			RealStart:       cur.RealStart,
			Virtual:         virtual,
		}

		now := time.Now()
		if window.Ended(now) {
			// Django removes the contest from the profile here, so the user is no
			// longer "in contest" on any page. Logged because it silently stops
			// submissions counting — if this fires unexpectedly, the window maths
			// is wrong, not the user.
			logger.Info("participation window closed; leaving contest",
				"user_id", userID, "contest", cur.Key, "virtual", virtual,
				"real_start", cur.RealStart, "window_end", window.End(), "now", now)
			_ = repo.SetUserCurrentContest(c.Context(), repositories.SetUserCurrentContestParams{
				ID:               userID,
				CurrentContestID: nil,
			})
			return c.Next()
		}

		c.Locals(LocalParticipation, &CurrentParticipation{
			ID:               *user.CurrentContestID,
			ContestID:        cur.ID,
			ContestKey:       cur.Key,
			ContestName:      cur.Name,
			Virtual:          virtual,
			RealStart:        cur.RealStart,
			EndTime:          window.End(),
			SecondsRemaining: int64(window.Remaining(now).Seconds()),
		})
		return c.Next()
	}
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
