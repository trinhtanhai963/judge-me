// TypeScript contract for the Go backend at refresh/.
//
// Two things to keep in mind, both verified against the handler code:
//   1. There is no response envelope. Every endpoint returns its own flat
//      shape, so types are declared per endpoint rather than generically.
//   2. Nullable columns serialize as `T | null` (FE-0.3 switched sqlc to
//      pointer types), never as `{ Value, Valid }`.

/** Uniform error body, from fiber.Config.ErrorHandler (FE-0.2). */
export interface ApiError {
  error: string
}

// ---------------------------------------------------------------------------
// Enums
// ---------------------------------------------------------------------------

/** Submission lifecycle. QU/P/G are in-flight; D means graded. */
export type SubmissionStatus = 'QU' | 'P' | 'G' | 'D' | 'CE' | 'IE' | 'AB'

/**
 * Verdicts, ordered by severity in bridge/protocol.go — a later entry
 * overrides an earlier one when aggregating test cases.
 */
export type SubmissionResult =
  | 'SC' | 'AC' | 'PAC' | 'WA' | 'MLE' | 'TLE' | 'IR' | 'RTE' | 'OLE'
  | 'CE' | 'IE' | 'AB'

/** F = global setting, A = always, S = after solving, O = own submissions only. */
export type SourceVisibility = 'F' | 'A' | 'S' | 'O'

// ---------------------------------------------------------------------------
// Auth
// ---------------------------------------------------------------------------

// The contest the user is sitting in, or null. Resolved once per request by the
// Go ContestMiddleware (port of Django's request.participation) and shipped on
// /auth/me, so every page agrees. Drives the #contest-info banner
// (base.html:377-397), the join/leave button, and submit attribution.
export interface CurrentContest {
  id: number
  contest_id: number
  key: string
  name: string
  virtual: number
  real_start: string
  end_time: string
  seconds_remaining: number
}

export interface MeResponse {
  id: number
  username: string
  email: string
  display_name: string
  is_staff: boolean
  is_superuser: boolean
  points: number
  performance_points: number
  problem_count: number
  rating: number | null
  current_contest: CurrentContest | null
  ace_theme: string
  site_theme: string
  math_engine: string
  timezone: string
  language_id: string
  email_verified: boolean
  mfa_enabled?: boolean
  about?: string
}

export interface LoginCookieResponse {
  message: string
  username: string
}

export interface LoginTokenResponse {
  access_token: string
  refresh_token: string
  token_type: 'Bearer'
}

export interface RegisterResponse {
  id: number
  username: string
}

export interface TwoFASetupResponse {
  secret: string
  provisioning_uri: string
  scratch_codes: string[]
}

export interface ForgotPasswordRequest {
  email: string
}

export interface ResetPasswordRequest {
  token: string
  new_password: string
}

export interface VerifyEmailRequest {
  token: string
}

export interface ResendVerificationRequest {
  email: string
}

export interface ChangePasswordRequest {
  old_password: string
  new_password: string
}

export interface MessageResponse {
  message: string
}

// ---------------------------------------------------------------------------
// Problems
// ---------------------------------------------------------------------------

/** Row shape of ListVisibleProblems — note it carries no group/type names. */
export interface ProblemListItem {
  id: number
  code: string
  name: string
  points: number
  partial: boolean | null
  is_public: boolean | null
  is_organization_private: boolean | null
  organization_id: number | null
  ac_rate: number | null
  user_count: number | null
  group_id: number | null
  date: string | null
  created_at: string | null
}

export interface ProblemListResponse {
  problems: ProblemListItem[]
  problem_types?: Record<number, string[]>
  total: number
  page: number
  per_page: number
}

export interface Problem {
  id: number
  code: string
  name: string
  description: string | null
  time_limit: number
  memory_limit: number
  points: number
  partial: boolean | null
  short_circuit: boolean | null
  is_public: boolean | null
  is_organization_private: boolean | null
  organization_id: number | null
  is_manually_managed: boolean | null
  is_full_markup: boolean | null
  testcase_visibility_mode: string | null
  testcase_result_visibility_mode: string | null
  allow_view_feedback: boolean | null
  group_id: number | null
  ac_rate: number | null
  user_count: number | null
  pdf_url: string | null
  source: string | null
  summary: string | null
  submission_source_visibility_mode: SourceVisibility | null
  date: string | null
  deleted_at: string | null
}

export interface Language {
  id: number
  key: string
  name: string
  short_name: string | null
  common_name: string | null
  ace_mode: string | null
  pygments_name: string | null
  extension: string | null
  file_only: boolean | null
  file_size_limit: number | null
}

export interface LanguageLimit {
  id: number
  language_id: number
  language_key: string
  language_name: string
  time_limit: number | null
  memory_limit: number | null
}

export interface ProblemType {
  id: number
  name: string
  full_name: string
}

export interface ProblemGroup {
  id: number
  name: string
  full_name: string
}

export interface ProblemAuthor {
  id: number
  username: string
  display_name: string | null
}

/**
 * GET /problems/:code. Use the top-level `name`/`description`, not the ones
 * inside `problem` — these have the requested translation applied.
 */
export interface ProblemDetailResponse {
  problem: Problem
  name: string
  description: string
  language_limits: LanguageLimit[]
  allowed_languages: Language[]
  types: ProblemType[]
  authors: ProblemAuthor[]
  editable: boolean
}

export interface ProblemData {
  id: number
  problem_id: number | null
  zipfile: string | null
  generator: string | null
  output_prefix: number | null
  output_limit: number | null
  feedback: string | null
  grader: string | null
  grader_args: string | null
  checker: string | null
  checker_args: string | null
  custom_checker: string | null
  custom_validator: string | null
  interactive_judge: string | null
  unicode: boolean | null
  nobigmath: boolean | null
  precision: number | null
}

export interface ProblemTestCase {
  id: number
  problem_data_id: number
  order: number
  type: 'C' | 'S' | 'E' | null
  input_file: string | null
  output_file: string | null
  points: number | null
  is_pretest: boolean | null
  output_prefix: number | null
  output_limit: number | null
  checker: string | null
  checker_args: string | null
  generator_args: string | null
}

export interface ProblemTestDataResponse {
  problem_data: ProblemData
  test_cases: ProblemTestCase[]
  files: string[]
}

// ---------------------------------------------------------------------------
// Submissions
// ---------------------------------------------------------------------------

export interface SubmissionListItem {
  id: number
  user_id: number
  problem_id: number
  language_id: number
  date: string | null
  time: number | null
  memory: number | null
  points: number | null
  case_points: number | null
  case_total: number | null
  status: SubmissionStatus
  result: SubmissionResult | null
  contest_object_id: number | null
  user_username: string
  problem_code: string
  problem_name: string
  problem_points: number
  language_key: string
  language_name: string
  can_view: boolean
}

export interface SubmissionListResponse {
  submissions: SubmissionListItem[]
  total: number
  page: number
  per_page: number
  /** Pass back as `?before=` for the next page; null means no more rows. */
  next_cursor: number | null
}

export interface SubmissionDetail {
  id: number
  user_id: number
  problem_id: number
  language_id: number
  date: string | null
  time: number | null
  memory: number | null
  points: number | null
  status: SubmissionStatus
  result: SubmissionResult | null
  error: string | null
  current_testcase: number | null
  batch: boolean | null
  case_points: number | null
  case_total: number | null
  judged_on_id: number | null
  judged_date: string | null
  rejudged_date: string | null
  is_pretested: boolean | null
  locked_after: string | null
  contest_object_id: number | null
  problem_code: string
  problem_name: string
  problem_points: number
  problem_partial: boolean | null
  user_username: string
  language_key: string
  language_name: string
}

export interface SubmissionTestCase {
  id: number
  submission_id: number
  case: number
  status: string
  time: number | null
  memory: number | null
  points: number | null
  total: number | null
  batch: number | null
  feedback: string | null
  extended_feedback: string | null
  output: string | null
}

export interface SubmissionDetailResponse {
  submission: SubmissionDetail
  test_cases: SubmissionTestCase[]
  /** Present only when can_see_source is true. */
  source?: string
  can_see_source: boolean
}

export interface SubmitResponse {
  message: string
  submission_id: number
  contest_key?: string
  contest_id?: number | null
}

// ---------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------

export interface UserProfile {
  id: number
  username: string
  email: string
  display_name: string | null
  about: string | null
  timezone: string | null
  language_id: string | null
  ace_theme: string | null
  site_theme: string | null
  math_engine: string | null
  is_active: boolean | null
  is_staff: boolean | null
  is_superuser: boolean | null
  is_unlisted: boolean | null
  points: number | null
  performance_points: number | null
  problem_count: number | null
  rating: number | null
  max_rating: number | null
  avatar_url: string | null
  created_at: string | null
  last_access: string | null
}

export interface Organization {
  id: number
  name: string
  slug: string
  short_name: string | null
  about: string | null
  is_open: boolean | null
}

export interface UserDetailResponse {
  user: UserProfile
  solved_count: number
  organizations: Organization[]
}

export interface UserListItem {
  id: number
  username: string
  display_name: string | null
  points: number | null
  performance_points: number | null
  problem_count: number | null
  rating: number | null
  max_rating: number | null
  avatar_url: string | null
  is_unlisted: boolean | null
}

/** GET /users without ?search — paginated. */
export interface UserListResponse {
  users: UserListItem[]
  total: number
  page: number
  per_page: number
}

export interface AdminUserListItem {
  id: number
  username: string
  email: string
  display_name: string | null
  is_active: boolean | null
  is_staff: boolean | null
  is_superuser: boolean | null
  is_unlisted: boolean | null
  points: number | null
  performance_points: number | null
  problem_count: number | null
  rating: number | null
  avatar_url: string | null
  last_access: string | null
  created_at: string | null
  ban_reason: string | null
  banned_at: string | null
  banned_by: number | null
}

export interface AdminUserListResponse {
  users: AdminUserListItem[]
  total: number
  page: number
  per_page: number
}

/** GET /users?search= returns a narrower row set and omits pagination. */
export interface UserSearchItem {
  id: number
  username: string
  display_name: string | null
  performance_points: number | null
  rating: number | null
}

export interface UserSearchResponse {
  users: UserSearchItem[]
}

export interface HeatmapResponse {
  heatmap: { day: string; count: number }[]
}

/** Note: these are problem IDs, not codes. */
export interface SolvedResponse {
  solved: number[]
  total_count: number
}

// ---------------------------------------------------------------------------
// Contests
// ---------------------------------------------------------------------------

export interface ContestAnnouncement {
  id: number
  contest_id: number
  title: string
  description: string
  created_at: string | null
}

export interface ContestParticipationAdmin {
  id: number
  user_id: number
  username: string
  display_name: string | null
  virtual: number
  real_start: string
  score: number
  cumtime: number
  is_disqualified: boolean
}

export interface ContestItem {
  id: number
  key: string
  name: string
  start_time: string
  end_time: string
  format_name: string | null
  format_config?: Record<string, unknown> | null
  scoreboard_visibility?: string | null
  frozen_last_minutes?: number | null
  run_pretests_only?: boolean | null
  is_visible: boolean | null
  is_rated: boolean | null
  is_organization_private: boolean | null
  user_count?: number
  // is_user_joined mirrors Django's is_in_contest: the user is sitting in this
  // contest right now (users.current_contest_id points at one of its
  // participations). has_joined only says they took the live run at some point.
  is_user_joined?: boolean
  has_joined?: boolean
  is_virtual?: boolean
  requires_access_code?: boolean
  description?: string | null
  authors?: string[]
  announcements?: ContestAnnouncement[]
}

export interface ContestListResponse {
  contests: ContestItem[]
  total: number
  page: number
  per_page: number
}

// GET /contests/:key
export interface ContestDetailResponse {
  contest: ContestItem
}

export interface ContestProblem {
  id: number
  problem_id: number
  points: number
  partial: boolean
  order: number
  short_name: string
  problem_code: string
  problem_name: string
  solved?: boolean
  attempted?: boolean
}

export interface ProblemResultFormat {
  points: number
  time: number
}

// One scoreboard cell. The backend precomputes the colour flags so the client
// only picks a CSS class.
export interface RankingSolution {
  points: number
  time: number
  tries?: number
  pending?: number
  submission_id?: number
  is_first_solve: boolean
  is_full: boolean
  is_partial: boolean
  is_failed: boolean
  is_pretest?: boolean
  is_frozen?: boolean
}

export interface RankingEntry {
  user_id: number
  username: string
  full_name: string | null
  rating: number | null
  organization: string
  rank: number
  score: number
  time_taken: number
  is_virtual: boolean
  /** Run number; rendered as a superscript "[n]" like upstream. */
  virtual?: number
  is_disqualified: boolean
  solutions: Record<string, RankingSolution>
}

export interface ContestRankingResponse {
  contest: ContestItem
  problems: ContestProblem[]
  rankings: RankingEntry[]
  available_organizations: string[]
  total_ac: Record<string, number>
  total: number
  page: number
  per_page: number
  is_frozen?: boolean
  frozen_time?: string | null
}

// ---------------------------------------------------------------------------
// Admin
// ---------------------------------------------------------------------------

export interface AdminOverviewResponse {
  users: {
    total: number
    active: number
    disabled: number
  }
  problems: {
    total: number
    private: number
    deleted: number
  }
  submissions: {
    today: number
    queued: number
    grading: number
    failed_today: number
  }
  judges: {
    online: number
    offline: number
    disabled: number
    queue: number
  }
  recent_submissions: SubmissionListItem[]
}

// ---------------------------------------------------------------------------
// Misc
// ---------------------------------------------------------------------------

export interface LanguagesResponse {
  languages: Language[]
}

export interface ProblemGroupsResponse {
  groups: ProblemGroup[]
}

export interface ProblemTypesResponse {
  types: ProblemType[]
}

export interface TemplateResponse {
  language: string
  template: string
}

export interface JudgeStatusResponse {
  judges: number
  queued: number
}

/** Row of GET /judges — the public projection, without auth_key or last_ip. */
export interface JudgeListItem {
  id: number
  name: string
  online: boolean
  disabled: boolean
  tier: number | null
  ping: number | null
  load: number | null
  description: string | null
  /** Seconds connected; null while offline. */
  uptime: number | null
}

export interface JudgeListResponse {
  judges: JudgeListItem[]
  connected: number
  queued: number
}

export interface JudgeCreateResponse {
  judge: JudgeListItem
  judges?: JudgeListItem[]
  name?: string
  workers?: number
  auth_key: string
}

export interface AdminSettings {
  site_name: string
  site_url: string
  site_default_language: string
  require_email_verified: boolean
  judge_min_time_limit: number
  judge_max_time_limit: number
  judge_min_memory_limit: number
  judge_max_memory_limit: number
  judge_min_points: number
  smtp_host: string
  smtp_port: number
  smtp_username: string
  smtp_password_set: boolean
}

export interface BlogPost {
  id: number
  title: string
  slug: string
  summary: string
  content: string
  publish_on: string
  is_visible: boolean
  author_id: number
  author_username: string
  organization_id: number | null
  score: number
  user_vote?: number
  created_at?: string | null
  updated_at?: string | null
}

export interface BlogPostListResponse {
  posts: BlogPost[]
  total: number
  page: number
  per_page: number
}

export interface CommentItem {
  id: number
  author_id: number
  author_username: string
  author_display_name: string | null
  time: string
  page: string
  score: number
  body: string
  parent_id: number | null
  user_vote?: number
}

export interface CommentsResponse {
  comments: CommentItem[]
  locked: boolean
}

export interface NotificationItem {
  id: number
  category: string
  html_link: string
  body: string
  time: string
  read: boolean
  author_username: string | null
}

export interface NotificationsResponse {
  notifications: NotificationItem[]
  unread_count: number
}

export interface TicketItem {
  id: number
  title: string
  user_id: number
  user_username: string
  time: string
  content_type: string | null
  object_id: number | null
  is_open: boolean
  linked_item: string | null
}

export interface TicketMessage {
  id: number
  ticket_id: number
  user_id: number
  user_username: string
  body: string
  time: string
}

export interface TicketDetailResponse {
  ticket: TicketItem
  messages: TicketMessage[]
}

// ---------------------------------------------------------------------------
// WebSocket
// ---------------------------------------------------------------------------

/**
 * The only shape the bridge pushes. It deliberately carries no verdict data —
 * clients treat it as an invalidation signal and refetch over REST.
 */
export interface JudgeEvent {
  type: 'processing' | 'grading-begin' | 'test-case' | 'grading-end' | 'compile-error' | 'compile-message' | 'internal-error' | 'terminated'
  submission_id: number
}

export interface ContestEvent {
  type: 'update'
}

// ---------------------------------------------------------------------------
// Organizations
// ---------------------------------------------------------------------------

export interface OrganizationListItem {
  id: number
  name: string
  slug: string
  short_name: string | null
  is_open: boolean | null
  is_unlisted: boolean | null
  member_count: number | null
  performance_points: number | null
}

export interface OrganizationListResponse {
  organizations: OrganizationListItem[]
  user_organizations: OrganizationListItem[]
  total: number
  page: number
  per_page: number
}

export interface OrganizationAdminSummary {
  id: number
  username: string
  display_name: string | null
}

export interface OrganizationDetail {
  id: number
  name: string
  slug: string
  short_name: string | null
  about: string | null
  logo_override_image: string | null
  is_open: boolean | null
  is_unlisted: boolean | null
  slots: number | null
  performance_points: number | null
  member_count: number | null
  created_at: string | null
  is_member: boolean
  is_admin: boolean
  has_pending_request: boolean
  admins: OrganizationAdminSummary[]
}

export interface OrganizationDetailResponse {
  organization: OrganizationDetail
}

export interface OrganizationMember {
  id: number
  username: string
  display_name: string | null
  performance_points: number | null
  rating: number | null
  joined_at: string | null
  is_admin: boolean
}

export interface OrganizationMembersResponse {
  members: OrganizationMember[]
  total: number
  page: number
  per_page: number
}

export interface OrganizationRequestItem {
  id: number
  user_id: number
  organization_id: number
  reason: string | null
  state: string | null
  created_at: string | null
  username: string
  display_name: string | null
}

export interface OrganizationRequestsResponse {
  requests: OrganizationRequestItem[]
}

export interface OrganizationProblemItem {
  id: number
  code: string
  name: string
  points: number
  partial: boolean | null
  is_public: boolean | null
  is_organization_private: boolean | null
  ac_rate: number | null
  user_count: number | null
}

export interface OrganizationProblemsResponse {
  problems: OrganizationProblemItem[]
  total: number
  page: number
  per_page: number
}

export interface OrganizationContestItem {
  id: number
  key: string
  name: string
  start_time: string
  end_time: string
  is_visible: boolean | null
  is_rated: boolean | null
  is_organization_private: boolean | null
}

export interface OrganizationContestsResponse {
  contests: OrganizationContestItem[]
  total: number
  page: number
  per_page: number
}
