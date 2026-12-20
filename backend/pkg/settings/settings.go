package settings

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"vnoj-refresh/pkg/config"
)

const (
	KeySiteName             = "site_name"
	KeySiteURL              = "site_url"
	KeySiteDefaultLanguage  = "site_default_language"
	KeyRequireEmailVerified = "require_email_verified"
	KeyJudgeMinTimeLimit    = "judge_min_time_limit"
	KeyJudgeMaxTimeLimit    = "judge_max_time_limit"
	KeyJudgeMinMemoryLimit  = "judge_min_memory_limit"
	KeyJudgeMaxMemoryLimit  = "judge_max_memory_limit"
	KeyJudgeMinPoints       = "judge_min_points"
	KeySMTPHost             = "smtp_host"
	KeySMTPPort             = "smtp_port"
	KeySMTPUsername         = "smtp_username"
	KeySMTPPassword         = "smtp_password"
)

// RuntimeSettings holds all operator-configurable system, judge-limit, and SMTP
// settings. It is seeded from .env via config.Config and overridden by rows in
// misc_configs.
type RuntimeSettings struct {
	SiteName             string
	SiteURL              string
	SiteDefaultLanguage  string
	RequireEmailVerified bool
	JudgeMinTimeLimit    float64
	JudgeMaxTimeLimit    float64
	JudgeMinMemoryLimit  int
	JudgeMaxMemoryLimit  int
	JudgeMinPoints       float64
	SMTPHost             string
	SMTPPort             int
	SMTPUsername         string
	SMTPPassword         string `json:"-"`
}

// PublicSettingsView is the redacted view returned to Admin UI; SMTPPassword is
// never serialized, only whether one is currently stored.
type PublicSettingsView struct {
	SiteName             string  `json:"site_name"`
	SiteURL              string  `json:"site_url"`
	SiteDefaultLanguage  string  `json:"site_default_language"`
	RequireEmailVerified bool    `json:"require_email_verified"`
	JudgeMinTimeLimit    float64 `json:"judge_min_time_limit"`
	JudgeMaxTimeLimit    float64 `json:"judge_max_time_limit"`
	JudgeMinMemoryLimit  int     `json:"judge_min_memory_limit"`
	JudgeMaxMemoryLimit  int     `json:"judge_max_memory_limit"`
	JudgeMinPoints       float64 `json:"judge_min_points"`
	SMTPHost             string  `json:"smtp_host"`
	SMTPPort             int     `json:"smtp_port"`
	SMTPUsername         string  `json:"smtp_username"`
	SMTPPasswordSet      bool    `json:"smtp_password_set"`
}

// UpdateInput is the admin PUT payload for updating settings.
type UpdateInput struct {
	SiteName             string  `json:"site_name"`
	SiteURL              string  `json:"site_url"`
	SiteDefaultLanguage  string  `json:"site_default_language"`
	RequireEmailVerified bool    `json:"require_email_verified"`
	JudgeMinTimeLimit    float64 `json:"judge_min_time_limit"`
	JudgeMaxTimeLimit    float64 `json:"judge_max_time_limit"`
	JudgeMinMemoryLimit  int     `json:"judge_min_memory_limit"`
	JudgeMaxMemoryLimit  int     `json:"judge_max_memory_limit"`
	JudgeMinPoints       float64 `json:"judge_min_points"`
	SMTPHost             string  `json:"smtp_host"`
	SMTPPort             int     `json:"smtp_port"`
	SMTPUsername         string  `json:"smtp_username"`
	SMTPPassword         *string `json:"smtp_password"`
	ClearSMTPPassword    bool    `json:"clear_smtp_password"`
}

// Store keeps runtime settings in memory protected by an RWMutex so every
// request handler and the mailer always read up-to-date values without DB hits.
type Store struct {
	mu      sync.RWMutex
	current RuntimeSettings
}

// NewStore creates a runtime Store seeded from startup config.Config defaults.
func NewStore(cfg *config.Config) *Store {
	if cfg == nil {
		return &Store{
			current: RuntimeSettings{
				SiteName:            "VNOJ",
				SiteURL:             "http://localhost:8080",
				SiteDefaultLanguage: "en",
				JudgeMinTimeLimit:   0.1,
				JudgeMaxTimeLimit:   10.0,
				JudgeMinMemoryLimit: 16384,
				JudgeMaxMemoryLimit: 1048576,
				SMTPPort:            587,
			},
		}
	}
	return &Store{
		current: RuntimeSettings{
			SiteName:             cfg.Site.Name,
			SiteURL:              strings.TrimRight(cfg.Site.URL, "/"),
			SiteDefaultLanguage:  cfg.Site.DefaultLanguage,
			RequireEmailVerified: cfg.RequireEmailVerified,
			JudgeMinTimeLimit:    cfg.Judge.MinTimeLimit,
			JudgeMaxTimeLimit:    cfg.Judge.MaxTimeLimit,
			JudgeMinMemoryLimit:  cfg.Judge.MinMemoryLimit,
			JudgeMaxMemoryLimit:  cfg.Judge.MaxMemoryLimit,
			JudgeMinPoints:       cfg.Judge.MinPoints,
			SMTPHost:             cfg.SMTP.Host,
			SMTPPort:             cfg.SMTP.Port,
			SMTPUsername:         cfg.SMTP.Username,
			SMTPPassword:         cfg.SMTP.Password,
		},
	}
}

func (s *Store) Snapshot() RuntimeSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

func (s *Store) View() PublicSettingsView {
	r := s.Snapshot()
	return PublicSettingsView{
		SiteName:             r.SiteName,
		SiteURL:              r.SiteURL,
		SiteDefaultLanguage:  r.SiteDefaultLanguage,
		RequireEmailVerified: r.RequireEmailVerified,
		JudgeMinTimeLimit:    r.JudgeMinTimeLimit,
		JudgeMaxTimeLimit:    r.JudgeMaxTimeLimit,
		JudgeMinMemoryLimit:  r.JudgeMinMemoryLimit,
		JudgeMaxMemoryLimit:  r.JudgeMaxMemoryLimit,
		JudgeMinPoints:       r.JudgeMinPoints,
		SMTPHost:             r.SMTPHost,
		SMTPPort:             r.SMTPPort,
		SMTPUsername:         r.SMTPUsername,
		SMTPPasswordSet:      r.SMTPPassword != "",
	}
}

func (s *Store) Site() config.SiteConfig {
	r := s.Snapshot()
	return config.SiteConfig{
		Name:            r.SiteName,
		URL:             r.SiteURL,
		DefaultLanguage: r.SiteDefaultLanguage,
	}
}

func (s *Store) SMTP() config.SMTPConfig {
	r := s.Snapshot()
	return config.SMTPConfig{
		Host:     r.SMTPHost,
		Port:     r.SMTPPort,
		Username: r.SMTPUsername,
		Password: r.SMTPPassword,
	}
}

func (s *Store) JudgeLimits() config.JudgeLimitsConfig {
	r := s.Snapshot()
	return config.JudgeLimitsConfig{
		MinTimeLimit:   r.JudgeMinTimeLimit,
		MaxTimeLimit:   r.JudgeMaxTimeLimit,
		MinMemoryLimit: r.JudgeMinMemoryLimit,
		MaxMemoryLimit: r.JudgeMaxMemoryLimit,
		MinPoints:      r.JudgeMinPoints,
	}
}

func (s *Store) RequireEmailVerified() bool {
	return s.Snapshot().RequireEmailVerified
}

// ApplyMap overlays persisted misc_configs key/value strings onto current state.
func (s *Store) ApplyMap(kv map[string]string) {
	if len(kv) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if v, ok := kv[KeySiteName]; ok && strings.TrimSpace(v) != "" {
		s.current.SiteName = strings.TrimSpace(v)
	}
	if v, ok := kv[KeySiteURL]; ok && strings.TrimSpace(v) != "" {
		s.current.SiteURL = strings.TrimRight(strings.TrimSpace(v), "/")
	}
	if v, ok := kv[KeySiteDefaultLanguage]; ok && strings.TrimSpace(v) != "" {
		s.current.SiteDefaultLanguage = strings.TrimSpace(v)
	}
	if v, ok := kv[KeyRequireEmailVerified]; ok {
		if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
			s.current.RequireEmailVerified = b
		}
	}
	if v, ok := kv[KeyJudgeMinTimeLimit]; ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f > 0 {
			s.current.JudgeMinTimeLimit = f
		}
	}
	if v, ok := kv[KeyJudgeMaxTimeLimit]; ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f >= s.current.JudgeMinTimeLimit {
			s.current.JudgeMaxTimeLimit = f
		}
	}
	if v, ok := kv[KeyJudgeMinMemoryLimit]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			s.current.JudgeMinMemoryLimit = n
		}
	}
	if v, ok := kv[KeyJudgeMaxMemoryLimit]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= s.current.JudgeMinMemoryLimit {
			s.current.JudgeMaxMemoryLimit = n
		}
	}
	if v, ok := kv[KeyJudgeMinPoints]; ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f >= 0 {
			s.current.JudgeMinPoints = f
		}
	}
	if v, ok := kv[KeySMTPHost]; ok {
		s.current.SMTPHost = strings.TrimSpace(v)
	}
	if v, ok := kv[KeySMTPPort]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 1 && n <= 65535 {
			s.current.SMTPPort = n
		}
	}
	if v, ok := kv[KeySMTPUsername]; ok {
		s.current.SMTPUsername = strings.TrimSpace(v)
	}
	if v, ok := kv[KeySMTPPassword]; ok {
		s.current.SMTPPassword = v
	}
}

// ToMap serializes every managed setting to its misc_configs key/value pair.
func ToMap(r RuntimeSettings) map[string]string {
	return map[string]string{
		KeySiteName:             r.SiteName,
		KeySiteURL:              r.SiteURL,
		KeySiteDefaultLanguage:  r.SiteDefaultLanguage,
		KeyRequireEmailVerified: strconv.FormatBool(r.RequireEmailVerified),
		KeyJudgeMinTimeLimit:    strconv.FormatFloat(r.JudgeMinTimeLimit, 'f', -1, 64),
		KeyJudgeMaxTimeLimit:    strconv.FormatFloat(r.JudgeMaxTimeLimit, 'f', -1, 64),
		KeyJudgeMinMemoryLimit:  strconv.Itoa(r.JudgeMinMemoryLimit),
		KeyJudgeMaxMemoryLimit:  strconv.Itoa(r.JudgeMaxMemoryLimit),
		KeyJudgeMinPoints:       strconv.FormatFloat(r.JudgeMinPoints, 'f', -1, 64),
		KeySMTPHost:             r.SMTPHost,
		KeySMTPPort:             strconv.Itoa(r.SMTPPort),
		KeySMTPUsername:         r.SMTPUsername,
		KeySMTPPassword:         r.SMTPPassword,
	}
}

// MergeAndValidate builds a candidate RuntimeSettings by merging UpdateInput with
// the current stored password (unless replaced or cleared) and validating bounds.
func (s *Store) MergeAndValidate(in UpdateInput) (RuntimeSettings, error) {
	current := s.Snapshot()

	siteName := strings.TrimSpace(in.SiteName)
	if siteName == "" || len(siteName) > 100 {
		return RuntimeSettings{}, errors.New("site_name must be 1-100 characters")
	}

	siteURL := strings.TrimRight(strings.TrimSpace(in.SiteURL), "/")
	parsedURL, err := url.Parse(siteURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return RuntimeSettings{}, errors.New("site_url must be a valid http:// or https:// URL")
	}

	lang := strings.TrimSpace(in.SiteDefaultLanguage)
	if lang == "" || len(lang) > 16 {
		return RuntimeSettings{}, errors.New("site_default_language must be 1-16 characters")
	}

	if in.JudgeMinTimeLimit <= 0 {
		return RuntimeSettings{}, errors.New("judge_min_time_limit must be > 0")
	}
	if in.JudgeMaxTimeLimit < in.JudgeMinTimeLimit {
		return RuntimeSettings{}, errors.New("judge_max_time_limit must be >= judge_min_time_limit")
	}
	if in.JudgeMinMemoryLimit <= 0 {
		return RuntimeSettings{}, errors.New("judge_min_memory_limit must be > 0")
	}
	if in.JudgeMaxMemoryLimit < in.JudgeMinMemoryLimit {
		return RuntimeSettings{}, errors.New("judge_max_memory_limit must be >= judge_min_memory_limit")
	}
	if in.JudgeMinPoints < 0 {
		return RuntimeSettings{}, errors.New("judge_min_points must be >= 0")
	}
	if in.SMTPPort < 1 || in.SMTPPort > 65535 {
		return RuntimeSettings{}, fmt.Errorf("smtp_port must be between 1 and 65535")
	}

	smtpPassword := current.SMTPPassword
	if in.ClearSMTPPassword {
		smtpPassword = ""
	} else if in.SMTPPassword != nil && *in.SMTPPassword != "" {
		smtpPassword = *in.SMTPPassword
	}

	return RuntimeSettings{
		SiteName:             siteName,
		SiteURL:              siteURL,
		SiteDefaultLanguage:  lang,
		RequireEmailVerified: in.RequireEmailVerified,
		JudgeMinTimeLimit:    in.JudgeMinTimeLimit,
		JudgeMaxTimeLimit:    in.JudgeMaxTimeLimit,
		JudgeMinMemoryLimit:  in.JudgeMinMemoryLimit,
		JudgeMaxMemoryLimit:  in.JudgeMaxMemoryLimit,
		JudgeMinPoints:       in.JudgeMinPoints,
		SMTPHost:             strings.TrimSpace(in.SMTPHost),
		SMTPPort:             in.SMTPPort,
		SMTPUsername:         strings.TrimSpace(in.SMTPUsername),
		SMTPPassword:         smtpPassword,
	}, nil
}

// Update replaces the active runtime settings atomically.
func (s *Store) Update(next RuntimeSettings) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current = next
}
