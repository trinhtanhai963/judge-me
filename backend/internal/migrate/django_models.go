package migrate

import "encoding/json"

// Django field structs. Only the fields the Go schema stores are declared;
// anything else in the dump is intentionally dropped (see Importer.dropped).

type djangoUser struct {
	Password    string  `json:"password"`
	LastLogin   *string `json:"last_login"`
	IsSuperuser bool    `json:"is_superuser"`
	Username    string  `json:"username"`
	FirstName   string  `json:"first_name"`
	LastName    string  `json:"last_name"`
	Email       string  `json:"email"`
	IsStaff     bool    `json:"is_staff"`
	IsActive    bool    `json:"is_active"`
	DateJoined  *string `json:"date_joined"`
}

type djangoProfile struct {
	User int32 `json:"user"`
	// Language is a numeric FK in Django but a text key in the Go schema.
	Language          *int32   `json:"language"`
	About             *string  `json:"about"`
	Timezone          *string  `json:"timezone"`
	Points            float64  `json:"points"`
	PerformancePoints float64  `json:"performance_points"`
	ProblemCount      int32    `json:"problem_count"`
	AceTheme          *string  `json:"ace_theme"`
	SiteTheme         *string  `json:"site_theme"`
	MathEngine        *string  `json:"math_engine"`
	LastAccess        *string  `json:"last_access"`
	IP                *string  `json:"ip"`
	IsUnlisted        bool     `json:"is_unlisted"`
	Rating            *int32   `json:"rating"`
	CurrentContest    *int32   `json:"current_contest"`
	IsTOTPEnabled     bool     `json:"is_totp_enabled"`
	TOTPKey           *string  `json:"totp_key"`
	ScratchCodes      *string  `json:"scratch_codes"`
	Organizations     []int32  `json:"organizations"`
}

type djangoOrganization struct {
	Name                   string   `json:"name"`
	Slug                   string   `json:"slug"`
	ShortName              *string  `json:"short_name"`
	About                  *string  `json:"about"`
	CreationDate           *string  `json:"creation_date"`
	IsOpen                 bool     `json:"is_open"`
	IsUnlisted             bool     `json:"is_unlisted"`
	Slots                  *int32   `json:"slots"`
	AccessCode             *string  `json:"access_code"`
	LogoOverrideImage      *string  `json:"logo_override_image"`
	PerformancePoints      float64  `json:"performance_points"`
	MemberCount            int32    `json:"member_count"`
	CurrentConsumedCredit  float64  `json:"current_consumed_credit"`
	PaidCredit             float64  `json:"paid_credit"`
	FreeCredit             float64  `json:"free_credit"`
	MonthlyFreeCreditLimit float64  `json:"monthly_free_credit_limit"`
	Admins                 []int32  `json:"admins"`
}

type djangoLanguage struct {
	Key              string  `json:"key"`
	Name             string  `json:"name"`
	ShortName        *string `json:"short_name"`
	CommonName       string  `json:"common_name"`
	Ace              *string `json:"ace"`      // → ace_mode
	Pygments         *string `json:"pygments"` // → pygments_name
	Template         *string `json:"template"`
	Info             *string `json:"info"`
	Description      *string `json:"description"`
	Extension        string  `json:"extension"`
	FileOnly         bool    `json:"file_only"`
	FileSizeLimit    int32   `json:"file_size_limit"`
	IncludeInProblem bool    `json:"include_in_problem"`
}

type djangoJudge struct {
	Name        string   `json:"name"`
	Created     *string  `json:"created"`
	AuthKey     string   `json:"auth_key"`
	IsBlocked   bool     `json:"is_blocked"`
	IsDisabled  bool     `json:"is_disabled"`
	Tier        int32    `json:"tier"`
	Online      bool     `json:"online"` // deliberately not imported; see importJudges
	StartTime   *string  `json:"start_time"`
	Ping        *float64 `json:"ping"`
	Load        *float64 `json:"load"`
	Description *string  `json:"description"`
	LastIP      *string  `json:"last_ip"`
	Problems    []int32  `json:"problems"`
	Runtimes    []int32  `json:"runtimes"`
}

type djangoRuntimeVersion struct {
	Language int32   `json:"language"`
	Judge    int32   `json:"judge"`
	Name     *string `json:"name"`
	Version  *string `json:"version"`
	Priority int32   `json:"priority"`
}

type djangoNamedGroup struct {
	Name     string `json:"name"`
	FullName string `json:"full_name"`
}

type djangoProblem struct {
	Code                           string  `json:"code"`
	Name                           string  `json:"name"`
	Description                    *string `json:"description"`
	PdfURL                         *string `json:"pdf_url"`
	Source                         *string `json:"source"`
	Group                          *int32  `json:"group"`
	TimeLimit                      float64 `json:"time_limit"`
	MemoryLimit                    int32   `json:"memory_limit"`
	Points                         float64 `json:"points"`
	Partial                        bool    `json:"partial"`
	ShortCircuit                   bool    `json:"short_circuit"`
	IsPublic                       bool    `json:"is_public"`
	IsManuallyManaged              bool    `json:"is_manually_managed"`
	IsFullMarkup                   bool    `json:"is_full_markup"`
	IsOrganizationPrivate          bool    `json:"is_organization_private"`
	Organization                   *int32  `json:"organization"`
	Date                           *string `json:"date"`
	DeletedAt                      *string `json:"deleted_at"`
	License                        *int32  `json:"license"`
	OgImage                        *string `json:"og_image"`
	Summary                        *string `json:"summary"`
	UserCount                      int32   `json:"user_count"`
	AcRate                         float64 `json:"ac_rate"`
	SubmissionSourceVisibilityMode *string `json:"submission_source_visibility_mode"`
	TestcaseVisibilityMode         *string `json:"testcase_visibility_mode"`
	TestcaseResultVisibilityMode   *string `json:"testcase_result_visibility_mode"`
	AllowViewFeedback              bool    `json:"allow_view_feedback"`
	Authors                        []int32 `json:"authors"`
	Curators                       []int32 `json:"curators"`
	Testers                        []int32 `json:"testers"`
	Types                          []int32 `json:"types"`
	AllowedLanguages               []int32 `json:"allowed_languages"`
	BannedUsers                    []int32 `json:"banned_users"`
}

type djangoProblemData struct {
	Problem       int32   `json:"problem"`
	Zipfile       *string `json:"zipfile"`
	Generator     *string `json:"generator"`
	OutputPrefix  *int32  `json:"output_prefix"`
	OutputLimit   *int32  `json:"output_limit"`
	Feedback      *string `json:"feedback"`
	Checker       *string `json:"checker"`
	Grader        *string `json:"grader"`
	Unicode       *bool   `json:"unicode"`
	Nobigmath     *bool   `json:"nobigmath"`
	CheckerArgs   *string `json:"checker_args"`
	CustomChecker *string `json:"custom_checker"`
	GraderArgs    *string `json:"grader_args"`
}

type djangoProblemTestCase struct {
	Dataset       int32       `json:"dataset"` // FK → problem_data
	Order         int32       `json:"order"`
	Type          *string     `json:"type"`
	InputFile     *string     `json:"input_file"`
	OutputFile    *string     `json:"output_file"`
	GeneratorArgs *string     `json:"generator_args"`
	Points        json.Number `json:"points"`
	IsPretest     bool        `json:"is_pretest"`
	OutputPrefix  *int32      `json:"output_prefix"`
	OutputLimit   *int32      `json:"output_limit"`
	Checker       *string     `json:"checker"`
	CheckerArgs   *string     `json:"checker_args"`
}

type djangoSubmission struct {
	User            int32    `json:"user"`
	Problem         int32    `json:"problem"`
	Language        int32    `json:"language"`
	Date            *string  `json:"date"`
	Time            *float64 `json:"time"`
	Memory          *float64 `json:"memory"`
	Points          *float64 `json:"points"`
	Status          string   `json:"status"`
	Result          *string  `json:"result"`
	Error           *string  `json:"error"`
	CurrentTestcase int32    `json:"current_testcase"`
	Batch           bool     `json:"batch"`
	CasePoints      float64  `json:"case_points"`
	CaseTotal       float64  `json:"case_total"`
	JudgedOn        *int32   `json:"judged_on"`
	JudgedDate      *string  `json:"judged_date"`
	RejudgedDate    *string  `json:"rejudged_date"`
	IsPretested     bool     `json:"is_pretested"`
	ContestObject   *int32   `json:"contest_object"`
	LockedAfter     *string  `json:"locked_after"`
}

type djangoSubmissionSource struct {
	Submission int32  `json:"submission"`
	Source     string `json:"source"`
}

type djangoSubmissionTestCase struct {
	Submission       int32    `json:"submission"`
	Case             int32    `json:"case"`
	Status           string   `json:"status"`
	Time             *float64 `json:"time"`
	Memory           *float64 `json:"memory"`
	Points           *float64 `json:"points"`
	Total            *float64 `json:"total"`
	Batch            *int32   `json:"batch"`
	Feedback         *string  `json:"feedback"`
	ExtendedFeedback *string  `json:"extended_feedback"`
	Output           *string  `json:"output"`
}

type djangoContest struct {
	Key                   string  `json:"key"`
	Name                  string  `json:"name"`
	Description           *string `json:"description"`
	Terms                 *string `json:"terms"`
	StartTime             *string `json:"start_time"`
	EndTime               *string `json:"end_time"`
	RegistrationStart     *string `json:"registration_start"`
	RegistrationEnd       *string `json:"registration_end"`
	TimeLimit             *string `json:"time_limit"`
	FrozenLastMinutes     int32   `json:"frozen_last_minutes"`
	IsVisible             bool    `json:"is_visible"`
	IsRated               bool    `json:"is_rated"`
	IsOrganizationPrivate bool    `json:"is_organization_private"`
	HideProblemTags       bool    `json:"hide_problem_tags"`
	ScoreboardVisibility  *string `json:"scoreboard_visibility"`
	RunPretestsOnly       bool    `json:"run_pretests_only"`
	UseClarifications     bool    `json:"use_clarifications"`
	Format                *string `json:"format_name"`
	FormatConfig          *string `json:"format_config"`
	OgImage               *string `json:"og_image"`
	Summary               *string `json:"summary"`
	AccessCode            *string `json:"access_code"`
	PointsPrecision       int32   `json:"points_precision"`
	RateAll               bool    `json:"rate_all"`
	Organization          *int32  `json:"organization"`
	Authors               []int32 `json:"authors"`
}

type djangoContestProblem struct {
	Problem     int32   `json:"problem"`
	Contest     int32   `json:"contest"`
	Points      float64 `json:"points"`
	Partial     bool    `json:"partial"`
	Order       int32   `json:"order"`
	IsPretested bool    `json:"is_pretested"`
}

type djangoContestParticipation struct {
	Contest        int32   `json:"contest"`
	User           int32   `json:"user"`
	RealStart      *string `json:"real_start"`
	Score          float64 `json:"score"`
	Cumtime        float64 `json:"cumtime"`
	IsDisqualified bool    `json:"is_disqualified"`
	Tiebreaker     float64 `json:"tiebreaker"`
	Virtual        int32   `json:"virtual"`
}

type djangoContestSubmission struct {
	Submission    int32   `json:"submission"`
	Problem       int32   `json:"problem"` // FK → contest_problems
	Participation int32   `json:"participation"`
	Points        float64 `json:"points"`
	IsPretest     bool    `json:"is_pretest"`
}

type djangoSolution struct {
	Problem   *int32  `json:"problem"`
	IsPublic  bool    `json:"is_public"`
	PublishOn *string `json:"publish_on"`
	Content   *string `json:"content"`
	Authors   []int32 `json:"authors"`
}
