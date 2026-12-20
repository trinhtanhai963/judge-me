package settings

import (
	"encoding/json"
	"strings"
	"testing"

	"vnoj-refresh/pkg/config"
)

func baseTestConfig() *config.Config {
	return &config.Config{
		Site: config.SiteConfig{
			Name:            "VNOJ",
			URL:             "http://localhost:8080",
			DefaultLanguage: "vi",
		},
		Judge: config.JudgeLimitsConfig{
			MinTimeLimit:   0.1,
			MaxTimeLimit:   10.0,
			MinMemoryLimit: 16384,
			MaxMemoryLimit: 1048576,
			MinPoints:      0.0,
		},
		SMTP: config.SMTPConfig{
			Host:     "smtp.example.com",
			Port:     587,
			Username: "bot@example.com",
			Password: "super-secret-password",
		},
		RequireEmailVerified: false,
	}
}

func TestStoreDefaultsAndRedaction(t *testing.T) {
	store := NewStore(baseTestConfig())
	view := store.View()

	if !view.SMTPPasswordSet {
		t.Fatal("expected smtp_password_set to be true when seeded with password")
	}
	if view.SiteName != "VNOJ" || view.SMTPPort != 587 {
		t.Fatalf("unexpected defaults: %+v", view)
	}

	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(raw), "super-secret-password") {
		t.Fatalf("secret leaked into JSON view: %s", string(raw))
	}
}

func TestApplyMapAndToMapRoundtrip(t *testing.T) {
	store := NewStore(baseTestConfig())
	store.ApplyMap(map[string]string{
		KeySiteName:             "HGOJ",
		KeySiteURL:              "https://oj.example.org/",
		KeySiteDefaultLanguage:  "en",
		KeyRequireEmailVerified: "true",
		KeyJudgeMinTimeLimit:    "0.5",
		KeyJudgeMaxTimeLimit:    "15",
		KeyJudgeMinMemoryLimit:  "32768",
		KeyJudgeMaxMemoryLimit:  "2097152",
		KeyJudgeMinPoints:       "1",
		KeySMTPHost:             "mail.oj.example.org",
		KeySMTPPort:             "465",
		KeySMTPUsername:         "mailer",
		KeySMTPPassword:         "db-pass",
	})

	snap := store.Snapshot()
	if snap.SiteName != "HGOJ" || snap.SiteURL != "https://oj.example.org" || !snap.RequireEmailVerified {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if snap.SMTPPassword != "db-pass" || snap.SMTPPort != 465 {
		t.Fatalf("unexpected SMTP snapshot: %+v", snap)
	}

	m := ToMap(snap)
	reloaded := NewStore(baseTestConfig())
	reloaded.ApplyMap(m)
	if reloaded.Snapshot() != snap {
		t.Fatalf("roundtrip mismatch: got %+v, want %+v", reloaded.Snapshot(), snap)
	}
}

func TestMergeAndValidatePasswordLifecycle(t *testing.T) {
	store := NewStore(baseTestConfig())

	// 1. Blank password preserves existing secret.
	empty := ""
	next, err := store.MergeAndValidate(UpdateInput{
		SiteName:             "HGOJ",
		SiteURL:              "https://hgoj.vn/",
		SiteDefaultLanguage:  "vi",
		RequireEmailVerified: true,
		JudgeMinTimeLimit:    0.1,
		JudgeMaxTimeLimit:    10.0,
		JudgeMinMemoryLimit:  16384,
		JudgeMaxMemoryLimit:  1048576,
		JudgeMinPoints:       0,
		SMTPHost:             "smtp.gmail.com",
		SMTPPort:             587,
		SMTPUsername:         "user@gmail.com",
		SMTPPassword:         &empty,
	})
	if err != nil {
		t.Fatalf("MergeAndValidate preserve password failed: %v", err)
	}
	if next.SMTPPassword != "super-secret-password" {
		t.Fatalf("expected password preserved, got %q", next.SMTPPassword)
	}
	store.Update(next)

	// 2. Providing new non-empty password replaces it.
	newPass := "new-app-pass"
	next, err = store.MergeAndValidate(UpdateInput{
		SiteName:            "HGOJ",
		SiteURL:             "https://hgoj.vn",
		SiteDefaultLanguage: "vi",
		JudgeMinTimeLimit:   0.1,
		JudgeMaxTimeLimit:   10.0,
		JudgeMinMemoryLimit: 16384,
		JudgeMaxMemoryLimit: 1048576,
		SMTPHost:            "smtp.gmail.com",
		SMTPPort:            587,
		SMTPPassword:        &newPass,
	})
	if err != nil {
		t.Fatalf("MergeAndValidate replace password failed: %v", err)
	}
	if next.SMTPPassword != "new-app-pass" {
		t.Fatalf("expected password updated, got %q", next.SMTPPassword)
	}
	store.Update(next)

	// 3. ClearSMTPPassword removes it even if SMTPPassword is non-empty.
	next, err = store.MergeAndValidate(UpdateInput{
		SiteName:            "HGOJ",
		SiteURL:             "https://hgoj.vn",
		SiteDefaultLanguage: "vi",
		JudgeMinTimeLimit:   0.1,
		JudgeMaxTimeLimit:   10.0,
		JudgeMinMemoryLimit: 16384,
		JudgeMaxMemoryLimit: 1048576,
		SMTPPort:            587,
		ClearSMTPPassword:   true,
	})
	if err != nil {
		t.Fatalf("MergeAndValidate clear password failed: %v", err)
	}
	if next.SMTPPassword != "" {
		t.Fatalf("expected cleared password, got %q", next.SMTPPassword)
	}
	store.Update(next)
	if store.View().SMTPPasswordSet {
		t.Fatal("expected smtp_password_set=false after clearing")
	}
}

func TestMergeAndValidateErrors(t *testing.T) {
	store := NewStore(baseTestConfig())

	base := UpdateInput{
		SiteName:            "HGOJ",
		SiteURL:             "https://hgoj.vn",
		SiteDefaultLanguage: "vi",
		JudgeMinTimeLimit:   0.1,
		JudgeMaxTimeLimit:   10.0,
		JudgeMinMemoryLimit: 16384,
		JudgeMaxMemoryLimit: 1048576,
		JudgeMinPoints:      0,
		SMTPPort:            587,
	}

	cases := []struct {
		name   string
		mutate func(*UpdateInput)
	}{
		{"empty site name", func(u *UpdateInput) { u.SiteName = "   " }},
		{"bad url", func(u *UpdateInput) { u.SiteURL = "ftp://hgoj.vn" }},
		{"min > max time", func(u *UpdateInput) { u.JudgeMinTimeLimit = 12 }},
		{"min > max memory", func(u *UpdateInput) { u.JudgeMinMemoryLimit = 2000000 }},
		{"negative points", func(u *UpdateInput) { u.JudgeMinPoints = -1 }},
		{"bad port", func(u *UpdateInput) { u.SMTPPort = 70000 }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.mutate(&in)
			if _, err := store.MergeAndValidate(in); err == nil {
				t.Errorf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
