package migrate

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

func removeNullBytes(s string) string {
	return strings.ReplaceAll(s, "\x00", "")
}

// Column width limits from the Go schema. Django's equivalents are wider, so
// values must be trimmed rather than rejected.
const (
	maxFeedbackLen    = 50
	maxDisplayNameLen = 150
	maxShortNameLen   = 50
	maxAccessCodeLen  = 7
)

// Importer loads one Django dumpdata snapshot into PostgreSQL.
type Importer struct {
	db     *DB
	dump   *Dump
	logger *slog.Logger

	// languageKeys maps a Django language PK to its text key. users.language_id
	// stores the key, not the FK, so this lookup is mandatory.
	languageKeys map[int32]string

	// problemDataIDs maps a problem PK to its problem_data row id, since
	// problem_test_cases points at problem_data rather than at the problem.
	problemDataIDs map[int32]int32

	warnings []string
}

func NewImporter(db *DB, dump *Dump, logger *slog.Logger) *Importer {
	return &Importer{
		db:             db,
		dump:           dump,
		logger:         logger,
		languageKeys:   make(map[int32]string),
		problemDataIDs: make(map[int32]int32),
	}
}

func (im *Importer) warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	im.warnings = append(im.warnings, msg)
	im.logger.Warn(msg)
}

func (im *Importer) Warnings() []string { return im.warnings }

// Run imports everything in foreign-key order.
func (im *Importer) Run(ctx context.Context) error {
	steps := []struct {
		name string
		fn   func(context.Context) error
	}{
		// Languages first: users and problems both reference them.
		{"languages", im.importLanguages},
		{"problem groups", im.importProblemGroups},
		{"problem types", im.importProblemTypes},
		{"organizations", im.importOrganizations},
		{"users", im.importUsers},
		{"organization memberships", im.importOrganizationMembers},
		{"judges", im.importJudges},
		{"runtime versions", im.importRuntimeVersions},
		{"problems", im.importProblems},
		{"problem m2m", im.importProblemM2M},
		{"problem data", im.importProblemData},
		{"problem test cases", im.importProblemTestCases},
		{"solutions", im.importSolutions},
		{"contests", im.importContests},
		{"contest problems", im.importContestProblems},
		{"contest participations", im.importContestParticipations},
		{"submissions", im.importSubmissions},
		{"submission sources", im.importSubmissionSources},
		{"submission test cases", im.importSubmissionTestCases},
		{"contest submissions", im.importContestSubmissions},
	}

	for _, step := range steps {
		if err := step.fn(ctx); err != nil {
			return fmt.Errorf("import %s: %w", step.name, err)
		}
	}

	// Imported rows keep their Django ids, so every sequence is now behind.
	return im.db.ResetSequences(ctx)
}

func (im *Importer) importLanguages(ctx context.Context) error {
	recs := im.dump.Models("judge.language")
	rows := make([][]any, 0, len(recs))

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoLanguage
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		im.languageKeys[id] = f.Key

		rows = append(rows, []any{
			id, f.Key, f.Name, f.ShortName, f.CommonName,
			f.Ace, f.Pygments, StringOrEmpty(f.Template), StringOrEmpty(f.Info),
			StringOrEmpty(f.Description), f.Extension,
			f.FileOnly, f.FileSizeLimit, f.IncludeInProblem,
		})
	}

	_, err := im.db.CopyInto(ctx, "languages", []string{
		"id", "key", "name", "short_name", "common_name",
		"ace_mode", "pygments_name", "template", "info",
		"description", "extension", "file_only", "file_size_limit", "include_in_problem",
	}, rows)
	return err
}

func (im *Importer) importProblemGroups(ctx context.Context) error {
	return im.importNamedGroups(ctx, "judge.problemgroup", "problem_groups")
}

func (im *Importer) importProblemTypes(ctx context.Context) error {
	return im.importNamedGroups(ctx, "judge.problemtype", "problem_types")
}

func (im *Importer) importNamedGroups(ctx context.Context, model, table string) error {
	recs := im.dump.Models(model)
	rows := make([][]any, 0, len(recs))
	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoNamedGroup
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		rows = append(rows, []any{id, f.Name, f.FullName})
	}
	_, err := im.db.CopyInto(ctx, table, []string{"id", "name", "full_name"}, rows)
	return err
}

func (im *Importer) importOrganizations(ctx context.Context) error {
	recs := im.dump.Models("judge.organization")
	rows := make([][]any, 0, len(recs))

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoOrganization
		if err := decodeFields(rec, &f); err != nil {
			return err
		}

		created, ok := DjangoTime(f.CreationDate)
		if !ok {
			created = time.Now()
		}
		slots := int32(0)
		if f.Slots != nil {
			slots = *f.Slots
		}
		accessCode, _ := NullableString(f.AccessCode, true)
		var accessCodePtr *string
		if accessCode != "" {
			trimmed := Truncate(accessCode, maxAccessCodeLen)
			accessCodePtr = &trimmed
		}

		rows = append(rows, []any{
			id, f.Name, f.Slug,
			truncPtr(f.ShortName, maxShortNameLen),
			StringOrEmpty(f.About), StringOrEmpty(f.LogoOverrideImage),
			f.IsOpen, f.IsUnlisted, slots, accessCodePtr,
			f.PerformancePoints, f.MemberCount,
			f.CurrentConsumedCredit, f.PaidCredit, f.FreeCredit, f.MonthlyFreeCreditLimit,
			created,
		})
	}

	_, err := im.db.CopyInto(ctx, "organizations", []string{
		"id", "name", "slug", "short_name", "about", "logo_override_image",
		"is_open", "is_unlisted", "slots", "access_code",
		"performance_points", "member_count",
		"current_consumed_credit", "paid_credit", "free_credit", "monthly_free_credit_limit",
		"created_at",
	}, rows)
	return err
}

// importUsers joins auth.user with judge.profile, which the Go schema keeps in
// a single table.
func (im *Importer) importUsers(ctx context.Context) error {
	profiles := make(map[int32]djangoProfile)
	for _, rec := range im.dump.Models("judge.profile") {
		var f djangoProfile
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		profiles[f.User] = f
	}

	recs := im.dump.Models("auth.user")
	rows := make([][]any, 0, len(recs))
	seenEmails := make(map[string]bool, len(recs))

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var u djangoUser
		if err := decodeFields(rec, &u); err != nil {
			return err
		}
		p, hasProfile := profiles[id]
		if !hasProfile {
			im.warn("user %q (id=%d) has no judge.profile; importing with defaults", u.Username, id)
		}

		// email is NOT NULL UNIQUE in the Go schema but optional in Django.
		email := strings.TrimSpace(u.Email)
		if email == "" || seenEmails[strings.ToLower(email)] {
			if email != "" {
				im.warn("duplicate email %q on user %q; substituting a placeholder", email, u.Username)
			}
			email = placeholderEmail(id)
		}
		seenEmails[strings.ToLower(email)] = true

		displayName := strings.TrimSpace(u.FirstName + " " + u.LastName)
		var displayNamePtr *string
		if displayName != "" {
			trimmed := Truncate(displayName, maxDisplayNameLen)
			displayNamePtr = &trimmed
		}

		// Django stores the language as a numeric FK; this column wants the key.
		var languageKey *string
		if p.Language != nil {
			if key, ok := im.languageKeys[*p.Language]; ok {
				languageKey = &key
			} else {
				im.warn("user %q references unknown language id %d", u.Username, *p.Language)
			}
		}

		createdAt, ok := DjangoTime(u.DateJoined)
		if !ok {
			createdAt = time.Now()
		}
		var lastAccess *time.Time
		if t, ok := DjangoTime(p.LastAccess); ok {
			lastAccess = &t
		}
		var ip *string
		if v, ok := ParseINET(p.IP); ok {
			ip = &v
		}

		rows = append(rows, []any{
			id, u.Username, email, u.Password, displayNamePtr,
			StringOrEmpty(p.About), defaultStr(p.Timezone, "UTC"), languageKey,
			defaultStr(p.AceTheme, "github"), defaultStr(p.SiteTheme, "light"),
			defaultStr(p.MathEngine, "auto"),
			u.IsActive, u.IsStaff, u.IsSuperuser, p.IsUnlisted,
			p.Points, p.PerformancePoints, p.ProblemCount,
			p.Rating, p.Rating, // max_rating seeded from the current rating
			// current_contest_id is set in a later pass: contest_participations
			// does not exist yet at this point.
			nil,
			ip, lastAccess,
			p.IsTOTPEnabled, p.TOTPKey, p.ScratchCodes,
			createdAt, createdAt,
		})
	}

	_, err := im.db.CopyInto(ctx, "users", []string{
		"id", "username", "email", "password_hash", "display_name",
		"about", "timezone", "language_id",
		"ace_theme", "site_theme", "math_engine",
		"is_active", "is_staff", "is_superuser", "is_unlisted",
		"points", "performance_points", "problem_count",
		"rating", "max_rating", "current_contest_id",
		"ip", "last_access",
		"mfa_enabled", "totp_key", "scratch_codes",
		"created_at", "updated_at",
	}, rows)
	return err
}

func (im *Importer) importOrganizationMembers(ctx context.Context) error {
	var memberRows [][]any
	for _, rec := range im.dump.Models("judge.profile") {
		var f djangoProfile
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		for _, orgID := range f.Organizations {
			memberRows = append(memberRows, []any{orgID, f.User, time.Now()})
		}
	}
	if _, err := im.db.CopyInto(ctx, "organization_members",
		[]string{"organization_id", "user_id", "joined_at"}, memberRows); err != nil {
		return err
	}

	var adminRows [][]any
	for _, rec := range im.dump.Models("judge.organization") {
		orgID, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoOrganization
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		for _, userID := range f.Admins {
			adminRows = append(adminRows, []any{orgID, userID})
		}
	}
	_, err := im.db.CopyInto(ctx, "organization_admins",
		[]string{"organization_id", "user_id"}, adminRows)
	return err
}

func (im *Importer) importJudges(ctx context.Context) error {
	recs := im.dump.Models("judge.judge")
	rows := make([][]any, 0, len(recs))

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoJudge
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		if f.Online {
			im.warn("judge %q was online in the dump; importing as offline", f.Name)
		}

		created, ok := DjangoTime(f.Created)
		if !ok {
			created = time.Now()
		}
		var startTime *time.Time
		if t, ok := DjangoTime(f.StartTime); ok {
			startTime = &t
		}
		var lastIP *string
		if v, ok := ParseINET(f.LastIP); ok {
			lastIP = &v
		}
		tier := f.Tier
		if tier < 1 {
			tier = 1 // the column has CHECK(tier > 0)
		}

		rows = append(rows, []any{
			id, f.Name, f.AuthKey, f.IsBlocked, f.IsDisabled, tier,
			// online is forced false: no judge is connected to the new bridge,
			// and a stale true would make the dispatcher target a ghost.
			false,
			startTime, f.Ping, f.Load, StringOrEmpty(f.Description), lastIP, created,
		})
	}

	if _, err := im.db.CopyInto(ctx, "judges", []string{
		"id", "name", "auth_key", "is_blocked", "is_disabled", "tier",
		"online", "start_time", "ping", "load", "description", "last_ip", "created_at",
	}, rows); err != nil {
		return err
	}

	// judge_runtimes is a plain M2M; judge_problems is deferred until problems exist.
	var runtimeRows [][]any
	for _, rec := range recs {
		id, _ := rec.IntPK()
		var f djangoJudge
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		for _, langID := range f.Runtimes {
			runtimeRows = append(runtimeRows, []any{id, langID})
		}
	}
	_, err := im.db.CopyInto(ctx, "judge_runtimes", []string{"judge_id", "language_id"}, runtimeRows)
	return err
}

func (im *Importer) importRuntimeVersions(ctx context.Context) error {
	recs := im.dump.Models("judge.runtimeversion")
	rows := make([][]any, 0, len(recs))
	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoRuntimeVersion
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		rows = append(rows, []any{id, f.Language, f.Judge, f.Name, f.Version, f.Priority})
	}
	_, err := im.db.CopyInto(ctx, "runtime_versions",
		[]string{"id", "language_id", "judge_id", "name", "version", "priority"}, rows)
	return err
}

func (im *Importer) importProblems(ctx context.Context) error {
	recs := im.dump.Models("judge.problem")
	rows := make([][]any, 0, len(recs))

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoProblem
		if err := decodeFields(rec, &f); err != nil {
			return err
		}

		var date, deletedAt *time.Time
		if t, ok := DjangoTime(f.Date); ok {
			date = &t
		}
		if t, ok := DjangoTime(f.DeletedAt); ok {
			deletedAt = &t
		}
		createdAt := time.Now()
		if date != nil {
			createdAt = *date
		}

		rows = append(rows, []any{
			id, f.Code, f.Name, StringOrEmpty(f.Description),
			StringOrEmpty(f.PdfURL), StringOrEmpty(f.Source),
			f.TimeLimit, f.MemoryLimit, f.Points, f.Partial, f.ShortCircuit,
			f.IsPublic, f.IsOrganizationPrivate, f.Organization,
			f.IsManuallyManaged, f.IsFullMarkup,
			defaultStr(f.SubmissionSourceVisibilityMode, "F"),
			defaultStr(f.TestcaseVisibilityMode, "O"),
			defaultStr(f.TestcaseResultVisibilityMode, "A"),
			f.AllowViewFeedback, f.Group, f.License,
			StringOrEmpty(f.OgImage), StringOrEmpty(f.Summary),
			f.UserCount, f.AcRate, date, deletedAt, createdAt, createdAt,
		})
	}

	_, err := im.db.CopyInto(ctx, "problems", []string{
		"id", "code", "name", "description", "pdf_url", "source",
		"time_limit", "memory_limit", "points", "partial", "short_circuit",
		"is_public", "is_organization_private", "organization_id",
		"is_manually_managed", "is_full_markup",
		"submission_source_visibility_mode", "testcase_visibility_mode",
		"testcase_result_visibility_mode", "allow_view_feedback",
		"group_id", "license_id", "og_image", "summary",
		"user_count", "ac_rate", "date", "deleted_at", "created_at", "updated_at",
	}, rows)
	return err
}

func (im *Importer) importProblemM2M(ctx context.Context) error {
	var authors, curators, testers, types, languages, banned [][]any

	for _, rec := range im.dump.Models("judge.problem") {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoProblem
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		for _, v := range f.Authors {
			authors = append(authors, []any{id, v})
		}
		for _, v := range f.Curators {
			curators = append(curators, []any{id, v})
		}
		for _, v := range f.Testers {
			testers = append(testers, []any{id, v})
		}
		for _, v := range f.Types {
			types = append(types, []any{id, v})
		}
		for _, v := range f.AllowedLanguages {
			languages = append(languages, []any{id, v})
		}
		for _, v := range f.BannedUsers {
			banned = append(banned, []any{id, v})
		}
	}

	pairs := []struct {
		table string
		cols  []string
		rows  [][]any
	}{
		{"problem_authors", []string{"problem_id", "user_id"}, authors},
		{"problem_curators", []string{"problem_id", "user_id"}, curators},
		{"problem_testers", []string{"problem_id", "user_id"}, testers},
		{"problem_type_mappings", []string{"problem_id", "type_id"}, types},
		{"problem_allowed_languages", []string{"problem_id", "language_id"}, languages},
		{"problem_banned_users", []string{"problem_id", "user_id"}, banned},
	}
	for _, p := range pairs {
		if _, err := im.db.CopyInto(ctx, p.table, p.cols, p.rows); err != nil {
			return err
		}
	}

	// judge_problems waits until here because its FK to problems is added in
	// migration 000010, after the judges table already exists.
	var judgeProblems [][]any
	for _, rec := range im.dump.Models("judge.judge") {
		judgeID, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoJudge
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		for _, problemID := range f.Problems {
			judgeProblems = append(judgeProblems, []any{judgeID, problemID})
		}
	}
	_, err := im.db.CopyInto(ctx, "judge_problems", []string{"judge_id", "problem_id"}, judgeProblems)
	return err
}

func (im *Importer) importProblemData(ctx context.Context) error {
	recs := im.dump.Models("judge.problemdata")
	rows := make([][]any, 0, len(recs))

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoProblemData
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		im.problemDataIDs[f.Problem] = id

		rows = append(rows, []any{
			id, f.Problem,
			StringOrEmpty(f.Zipfile), StringOrEmpty(f.Generator),
			f.OutputPrefix, f.OutputLimit, StringOrEmpty(f.Feedback),
			defaultStr(f.Grader, "standard"), StringOrEmpty(f.GraderArgs),
			defaultStr(f.Checker, "standard"), StringOrEmpty(f.CheckerArgs),
			StringOrEmpty(f.CustomChecker),
			// custom_validator and interactive_judge have no Django counterpart.
			"", "",
			BoolOrFalse(f.Unicode), BoolOrFalse(f.Nobigmath),
			6, // precision: Django has no equivalent, use the schema default
		})
	}

	if len(recs) > 0 {
		im.warn("problem_data: dropped Django-only fields custom_grader, custom_header, zipfile_size (%d rows)", len(recs))
	}

	_, err := im.db.CopyInto(ctx, "problem_data", []string{
		"id", "problem_id", "zipfile", "generator", "output_prefix", "output_limit",
		"feedback", "grader", "grader_args", "checker", "checker_args",
		"custom_checker", "custom_validator", "interactive_judge",
		"unicode", "nobigmath", "precision",
	}, rows)
	return err
}

func (im *Importer) importProblemTestCases(ctx context.Context) error {
	// problem_data rows must already be loaded so orphans can be spotted.
	validDataIDs := make(map[int32]bool, len(im.problemDataIDs))
	for _, dataID := range im.problemDataIDs {
		validDataIDs[dataID] = true
	}

	recs := im.dump.Models("judge.problemtestcase")
	rows := make([][]any, 0, len(recs))
	orphansByDataset := make(map[int32]int)

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoProblemTestCase
		if err := decodeFields(rec, &f); err != nil {
			return err
		}

		// Real exports contain test cases whose problem_data row was deleted.
		// Copying them would abort the whole load on a foreign key violation.
		if !validDataIDs[f.Dataset] {
			orphansByDataset[f.Dataset]++
			continue
		}

		points, _ := f.Points.Float64()
		rows = append(rows, []any{
			id, f.Dataset, f.Order, defaultStr(f.Type, "C"),
			StringOrEmpty(f.InputFile), StringOrEmpty(f.OutputFile),
			points, f.IsPretest, f.OutputPrefix, f.OutputLimit,
			StringOrEmpty(f.Checker), StringOrEmpty(f.CheckerArgs),
			StringOrEmpty(f.GeneratorArgs),
		})
	}

	for dataset, count := range orphansByDataset {
		im.warn("skipped %d problem test cases pointing at missing problem_data %d", count, dataset)
	}

	_, err := im.db.CopyInto(ctx, "problem_test_cases", []string{
		"id", "problem_data_id", "order", "type", "input_file", "output_file",
		"points", "is_pretest", "output_prefix", "output_limit",
		"checker", "checker_args", "generator_args",
	}, rows)
	return err
}

func (im *Importer) importSolutions(ctx context.Context) error {
	recs := im.dump.Models("judge.solution")
	rows := make([][]any, 0, len(recs))
	var authors [][]any

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoSolution
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		var publishOn *time.Time
		if t, ok := DjangoTime(f.PublishOn); ok {
			publishOn = &t
		}
		rows = append(rows, []any{id, f.Problem, f.IsPublic, publishOn, StringOrEmpty(f.Content)})
		for _, userID := range f.Authors {
			authors = append(authors, []any{id, userID})
		}
	}

	if _, err := im.db.CopyInto(ctx, "solutions",
		[]string{"id", "problem_id", "is_public", "publish_on", "content"}, rows); err != nil {
		return err
	}
	_, err := im.db.CopyInto(ctx, "solution_authors",
		[]string{"solution_id", "user_id"}, authors)
	return err
}

func (im *Importer) importContests(ctx context.Context) error {
	recs := im.dump.Models("judge.contest")
	rows := make([][]any, 0, len(recs))
	var authors [][]any

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoContest
		if err := decodeFields(rec, &f); err != nil {
			return err
		}

		start, okStart := DjangoTime(f.StartTime)
		end, okEnd := DjangoTime(f.EndTime)
		if !okStart || !okEnd {
			im.warn("contest %q has an unparseable start/end time; skipping", f.Key)
			continue
		}
		var regStart, regEnd *time.Time
		if t, ok := DjangoTime(f.RegistrationStart); ok {
			regStart = &t
		}
		if t, ok := DjangoTime(f.RegistrationEnd); ok {
			regEnd = &t
		}

		formatConfig := "{}"
		if f.FormatConfig != nil && strings.TrimSpace(*f.FormatConfig) != "" {
			formatConfig = *f.FormatConfig
		}

		rows = append(rows, []any{
			id, f.Key, f.Name, StringOrEmpty(f.Description), StringOrEmpty(f.Terms),
			start, end, regStart, regEnd,
			f.TimeLimit, f.FrozenLastMinutes,
			f.IsVisible, f.IsRated, f.IsOrganizationPrivate, f.HideProblemTags,
			defaultStr(f.ScoreboardVisibility, "V"),
			f.RunPretestsOnly, f.UseClarifications,
			defaultStr(f.Format, "default"), formatConfig,
			StringOrEmpty(f.OgImage), StringOrEmpty(f.Summary),
			f.AccessCode, f.PointsPrecision, f.RateAll, f.Organization,
			start,
		})
		for _, userID := range f.Authors {
			authors = append(authors, []any{id, userID})
		}
	}

	if _, err := im.db.CopyInto(ctx, "contests", []string{
		"id", "key", "name", "description", "terms",
		"start_time", "end_time", "registration_start", "registration_end",
		"time_limit", "frozen_last_minutes",
		"is_visible", "is_rated", "is_organization_private", "hide_problem_tags",
		"scoreboard_visibility", "run_pretests_only", "use_clarifications",
		"format_name", "format_config", "og_image", "summary",
		"access_code", "points_precision", "rate_all", "organization_id", "created_at",
	}, rows); err != nil {
		return err
	}
	_, err := im.db.CopyInto(ctx, "contest_authors", []string{"contest_id", "user_id"}, authors)
	return err
}

func (im *Importer) importContestProblems(ctx context.Context) error {
	recs := im.dump.Models("judge.contestproblem")
	rows := make([][]any, 0, len(recs))
	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoContestProblem
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		rows = append(rows, []any{id, f.Contest, f.Problem, f.Points, f.Partial, f.Order, nil})
	}
	_, err := im.db.CopyInto(ctx, "contest_problems", []string{
		"id", "contest_id", "problem_id", "points", "partial", "order", "short_name",
	}, rows)
	return err
}

func (im *Importer) importContestParticipations(ctx context.Context) error {
	recs := im.dump.Models("judge.contestparticipation")
	rows := make([][]any, 0, len(recs))
	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoContestParticipation
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		realStart, ok := DjangoTime(f.RealStart)
		if !ok {
			im.warn("participation %d has no real_start; skipping", id)
			continue
		}
		rows = append(rows, []any{
			id, f.Contest, f.User, f.Virtual, realStart,
			f.Score, f.Cumtime, f.Tiebreaker, f.IsDisqualified,
		})
	}
	_, err := im.db.CopyInto(ctx, "contest_participations", []string{
		"id", "contest_id", "user_id", "virtual", "real_start",
		"score", "cumtime", "tiebreaker", "is_disqualified",
	}, rows)
	return err
}

func (im *Importer) importSubmissions(ctx context.Context) error {
	recs := im.dump.Models("judge.submission")
	rows := make([][]any, 0, len(recs))

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoSubmission
		if err := decodeFields(rec, &f); err != nil {
			return err
		}

		date, ok := DjangoTime(f.Date)
		if !ok {
			date = time.Now()
		}
		var judgedDate, rejudgedDate, lockedAfter *time.Time
		if t, ok := DjangoTime(f.JudgedDate); ok {
			judgedDate = &t
		}
		if t, ok := DjangoTime(f.RejudgedDate); ok {
			rejudgedDate = &t
		}
		if t, ok := DjangoTime(f.LockedAfter); ok {
			lockedAfter = &t
		}

		rows = append(rows, []any{
			id, f.User, f.Problem, f.Language, date,
			f.Time, f.Memory, f.Points, f.CasePoints, f.CaseTotal,
			Truncate(f.Status, 2), truncPtr(f.Result, 3), f.Error,
			f.CurrentTestcase, f.Batch, f.JudgedOn, judgedDate, rejudgedDate,
			f.IsPretested, f.ContestObject, lockedAfter,
		})
	}

	_, err := im.db.CopyInto(ctx, "submissions", []string{
		"id", "user_id", "problem_id", "language_id", "date",
		"time", "memory", "points", "case_points", "case_total",
		"status", "result", "error",
		"current_testcase", "batch", "judged_on_id", "judged_date", "rejudged_date",
		"is_pretested", "contest_object_id", "locked_after",
	}, rows)
	return err
}

func (im *Importer) importSubmissionSources(ctx context.Context) error {
	recs := im.dump.Models("judge.submissionsource")
	rows := make([][]any, 0, len(recs))
	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoSubmissionSource
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		rows = append(rows, []any{id, f.Submission, f.Source})
	}
	_, err := im.db.CopyInto(ctx, "submission_sources",
		[]string{"id", "submission_id", "source"}, rows)
	return err
}

func (im *Importer) importSubmissionTestCases(ctx context.Context) error {
	recs := im.dump.Models("judge.submissiontestcase")
	rows := make([][]any, 0, len(recs))
	truncated := 0

	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoSubmissionTestCase
		if err := decodeFields(rec, &f); err != nil {
			return err
		}

		feedback := removeNullBytes(StringOrEmpty(f.Feedback))
		if len(feedback) > maxFeedbackLen {
			feedback = Truncate(feedback, maxFeedbackLen)
			truncated++
		}

		rows = append(rows, []any{
			id, f.Submission, f.Case, Truncate(f.Status, 3),
			f.Time, f.Memory, f.Points, f.Total, f.Batch,
			feedback, removeNullBytes(StringOrEmpty(f.ExtendedFeedback)), removeNullBytes(StringOrEmpty(f.Output)),
		})
	}
	if truncated > 0 {
		im.warn("truncated feedback on %d submission test cases to %d characters", truncated, maxFeedbackLen)
	}

	_, err := im.db.CopyInto(ctx, "submission_test_cases", []string{
		"id", "submission_id", "case", "status",
		"time", "memory", "points", "total", "batch",
		"feedback", "extended_feedback", "output",
	}, rows)
	return err
}

func (im *Importer) importContestSubmissions(ctx context.Context) error {
	recs := im.dump.Models("judge.contestsubmission")
	rows := make([][]any, 0, len(recs))
	for _, rec := range recs {
		id, err := rec.IntPK()
		if err != nil {
			return err
		}
		var f djangoContestSubmission
		if err := decodeFields(rec, &f); err != nil {
			return err
		}
		rows = append(rows, []any{id, f.Participation, f.Submission, f.Problem, f.Points})
	}
	_, err := im.db.CopyInto(ctx, "contest_submissions", []string{
		"id", "participation_id", "submission_id", "problem_id", "points",
	}, rows)
	return err
}

// --- small helpers ---

// placeholderEmail fills the NOT NULL UNIQUE email column for Django accounts
// that have none. The .invalid TLD is reserved, so it can never route.
func placeholderEmail(userID int32) string {
	return fmt.Sprintf("user%d@invalid.local", userID)
}

func defaultStr(s *string, fallback string) string {
	if s == nil || *s == "" {
		return fallback
	}
	return *s
}

func truncPtr(s *string, maxLen int) *string {
	if s == nil {
		return nil
	}
	v := Truncate(*s, maxLen)
	return &v
}
