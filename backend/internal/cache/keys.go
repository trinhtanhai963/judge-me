package cache

import (
	"fmt"
	"time"
)

// Cache lifetimes, kept together so the trade-off for each one is visible.
const (
	// Scoreboards are the hottest read during a contest: one grading finishes
	// and every participant refetches. A few seconds of staleness is invisible
	// to users but collapses N concurrent ranking queries into one.
	TTLScoreboard = 5 * time.Second

	// Statements change only when an editor saves, and that path invalidates
	// explicitly, so this can be generous.
	TTLProblemDetail = 30 * time.Minute

	// The problem list is paginated and filterable; only the common case is
	// worth caching, and briefly, since ac_rate moves after every grading.
	TTLProblemList = 60 * time.Second

	// Languages change when an admin edits the judge config — rare.
	TTLLanguages = 6 * time.Hour

	// Profiles show points that shift after each grading.
	TTLUserProfile = 2 * time.Minute

	// Lookup tables for problem filters.
	TTLProblemMeta = 1 * time.Hour
)

// Key builders. Every key goes through one of these so a typo cannot silently
// create a second, never-invalidated namespace.

func KeyScoreboard(contestKey string, page, perPage int32) string {
	return fmt.Sprintf("scoreboard:%s:%d:%d", contestKey, page, perPage)
}

// ScoreboardPrefix covers every page of one contest, for invalidation after a
// score changes.
func ScoreboardPrefix(contestKey string) string {
	return fmt.Sprintf("scoreboard:%s:", contestKey)
}

func KeyContestProblems(contestKey string) string {
	return "contest:problems:" + contestKey
}

func KeyContest(contestKey string) string {
	return "contest:" + contestKey
}

// KeyProblemDetail is per-language because the response embeds a translation.
func KeyProblemDetail(code, lang string) string {
	if lang == "" {
		lang = "-"
	}
	return fmt.Sprintf("problem:%s:%s", code, lang)
}

func ProblemDetailPrefix(code string) string {
	return "problem:" + code + ":"
}

func KeyProblemList(hash string) string {
	return "problems:list:" + hash
}

const ProblemListPrefix = "problems:list:"

func KeyLanguages() string { return "languages" }

func KeyProblemGroups() string { return "problem-groups" }

func KeyProblemTypes() string { return "problem-types" }

func KeyUserProfile(username string) string {
	return "user:" + username
}

// KeySubmitRate is the sliding-window key for submission spam control.
func KeySubmitRate(userID int32) string {
	return fmt.Sprintf("rate:submit:%d", userID)
}

// KeyPending2FA stages a user's unverified TOTP secret and scratch codes.
func KeyPending2FA(userID int32) string {
	return fmt.Sprintf("2fa:pending:%d", userID)
}
