package mailer

import (
	"bytes"
	"embed"
	"html/template"
)

//go:embed templates/*.html
var templatesFS embed.FS

var tmpl *template.Template

func init() {
	tmpl = template.Must(template.ParseFS(templatesFS, "templates/*.html"))
}

type TemplateData struct {
	SiteName  string
	SiteURL   string
	Username  string
	ActionURL string
	Token     string
	ExpiresIn string
}

func renderTemplate(name string, data TemplateData) (string, error) {
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}
