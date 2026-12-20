package plagiarism

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultMOSSServer = "moss.stanford.edu"
	DefaultMOSSPort   = 7690
)

var (
	ErrMOSSDisabled        = errors.New("plagiarism: MOSS integration is disabled by default")
	ErrMOSSConsentRequired = errors.New("plagiarism: explicit allow_external_moss=true consent is required before uploading source code externally")
	ErrMOSSNotConfigured   = errors.New("plagiarism: MOSS user_id is required")
)

// MOSSConfig configures the optional Stanford MOSS adapter.
// Both Enabled and AllowExternalMOSS must be true before any network call is allowed.
type MOSSConfig struct {
	Enabled           bool
	AllowExternalMOSS bool
	UserID            string
	Server            string
	Port              int
	MaxMatches        int
	Comment           string
	// Dial overrides network dialing (used by tests to avoid external traffic).
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// MOSSResult summarizes the response returned by a MOSS server.
type MOSSResult struct {
	ReportURL     string `json:"report_url"`
	FilesUploaded int    `json:"files_uploaded"`
	Language      string `json:"language"`
}

// ValidateMOSS enforces that MOSS is explicitly enabled and consented to.
func ValidateMOSS(cfg MOSSConfig, requestConsent bool) error {
	if !cfg.Enabled {
		return ErrMOSSDisabled
	}
	if !cfg.AllowExternalMOSS || !requestConsent {
		return ErrMOSSConsentRequired
	}
	if strings.TrimSpace(cfg.UserID) == "" {
		return ErrMOSSNotConfigured
	}
	return nil
}

// MapMOSSLanguage maps NEWHGOJ language keys to MOSS language names.
func MapMOSSLanguage(langKey string) string {
	switch strings.ToUpper(strings.TrimSpace(langKey)) {
	case "CPP20", "CPP17", "CPP14", "CPP11", "CPP03", "CC":
		return "cc"
	case "C", "C11":
		return "c"
	case "PY3", "PYPY3", "PYTHON":
		return "python"
	case "JAVA":
		return "java"
	case "PAS":
		return "pascal"
	case "NODE", "JS":
		return "javascript"
	case "CS":
		return "csharp"
	default:
		return "cc"
	}
}

// SubmitMOSS uploads submissions to a MOSS server using the MOSS TCP protocol.
// Refuses to run unless both cfg.Enabled and cfg.AllowExternalMOSS are true, and
// requestConsent is true.
func SubmitMOSS(ctx context.Context, cfg MOSSConfig, requestConsent bool, language string, docs []SubmissionDoc) (MOSSResult, error) {
	if err := ValidateMOSS(cfg, requestConsent); err != nil {
		return MOSSResult{}, err
	}
	if len(docs) == 0 {
		return MOSSResult{}, errors.New("plagiarism: no submissions to upload")
	}

	server := strings.TrimSpace(cfg.Server)
	if server == "" {
		server = DefaultMOSSServer
	}
	port := cfg.Port
	if port <= 0 {
		port = DefaultMOSSPort
	}
	maxMatches := cfg.MaxMatches
	if maxMatches <= 0 {
		maxMatches = 10
	}
	mossLang := MapMOSSLanguage(language)

	dialFn := cfg.Dial
	if dialFn == nil {
		var d net.Dialer
		dialFn = d.DialContext
	}

	addr := net.JoinHostPort(server, strconv.Itoa(port))
	conn, err := dialFn(ctx, "tcp", addr)
	if err != nil {
		return MOSSResult{}, fmt.Errorf("plagiarism: dial MOSS %s: %w", addr, err)
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
	}

	w := bufio.NewWriter(conn)
	r := bufio.NewReader(conn)

	// Handshake per MOSS protocol.
	header := fmt.Sprintf(
		"moss %s\ndirectory 0\nX 0\nmaxmatches %d\nshow 250\nlanguage %s\n",
		strings.TrimSpace(cfg.UserID),
		maxMatches,
		mossLang,
	)
	if _, err := w.WriteString(header); err != nil {
		return MOSSResult{}, fmt.Errorf("plagiarism: write MOSS header: %w", err)
	}
	if err := w.Flush(); err != nil {
		return MOSSResult{}, fmt.Errorf("plagiarism: flush MOSS header: %w", err)
	}

	reply, err := r.ReadString('\n')
	if err != nil {
		return MOSSResult{}, fmt.Errorf("plagiarism: read MOSS language ack: %w", err)
	}
	if strings.TrimSpace(reply) == "no" {
		return MOSSResult{}, fmt.Errorf("plagiarism: MOSS rejected language %q", mossLang)
	}

	for i, doc := range docs {
		safeName := fmt.Sprintf("%s_%d", sanitizeMOSSName(doc.Username), doc.SubmissionID)
		data := []byte(doc.Source)
		if _, err := fmt.Fprintf(w, "file %d %s %d %s\n", i+1, mossLang, len(data), safeName); err != nil {
			return MOSSResult{}, fmt.Errorf("plagiarism: write MOSS file header: %w", err)
		}
		if _, err := w.Write(data); err != nil {
			return MOSSResult{}, fmt.Errorf("plagiarism: write MOSS file body: %w", err)
		}
	}

	comment := strings.ReplaceAll(strings.TrimSpace(cfg.Comment), "\n", " ")
	if _, err := fmt.Fprintf(w, "query 0 %s\n", comment); err != nil {
		return MOSSResult{}, fmt.Errorf("plagiarism: write MOSS query: %w", err)
	}
	if err := w.Flush(); err != nil {
		return MOSSResult{}, fmt.Errorf("plagiarism: flush MOSS query: %w", err)
	}

	urlLine, err := r.ReadString('\n')
	if err != nil {
		return MOSSResult{}, fmt.Errorf("plagiarism: read MOSS report URL: %w", err)
	}
	_, _ = w.WriteString("end\n")
	_ = w.Flush()

	return MOSSResult{
		ReportURL:     strings.TrimSpace(urlLine),
		FilesUploaded: len(docs),
		Language:      mossLang,
	}, nil
}

func sanitizeMOSSName(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "sub"
	}
	return b.String()
}
