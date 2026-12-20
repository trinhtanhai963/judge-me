package handlers

import (
	"bytes"
	"database/sql"
	"encoding/xml"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"vnoj-refresh/pkg/settings"
)

// FeedsHandler serves SEO and syndication feeds (/sitemap.xml and /rss.xml).
type FeedsHandler struct {
	db       *sql.DB
	settings *settings.Store
}

func NewFeedsHandler(db *sql.DB, settingsStore *settings.Store) *FeedsHandler {
	return &FeedsHandler{db: db, settings: settingsStore}
}

type xmlURLSet struct {
	XMLName xml.Name `xml:"urlset"`
	Xmlns   string   `xml:"xmlns,attr"`
	URLs    []xmlURL `xml:"url"`
}

type xmlURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

// Sitemap generates an XML sitemap for public problems, contests, and blog posts.
// GET /sitemap.xml
func (h *FeedsHandler) Sitemap(c *fiber.Ctx) error {
	baseURL := strings.TrimRight(h.settings.Site().URL, "/")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}

	urls := []xmlURL{
		{Loc: baseURL + "/"},
		{Loc: baseURL + "/problems"},
		{Loc: baseURL + "/contests"},
		{Loc: baseURL + "/organizations"},
	}

	if rows, err := h.db.QueryContext(c.Context(),
		`SELECT code, updated_at
		 FROM problems
		 WHERE COALESCE(is_public, FALSE) = TRUE
		   AND COALESCE(is_organization_private, FALSE) = FALSE
		   AND deleted_at IS NULL
		 ORDER BY id DESC
		 LIMIT 1000`,
	); err == nil {
		for rows.Next() {
			var code string
			var updated *time.Time
			if rows.Scan(&code, &updated) == nil {
				u := xmlURL{Loc: fmt.Sprintf("%s/problems/%s", baseURL, code)}
				if updated != nil {
					u.LastMod = updated.UTC().Format(time.RFC3339)
				}
				urls = append(urls, u)
			}
		}
		rows.Close()
	}

	if rows, err := h.db.QueryContext(c.Context(),
		`SELECT key, end_time
		 FROM contests
		 WHERE COALESCE(is_visible, FALSE) = TRUE
		   AND COALESCE(is_organization_private, FALSE) = FALSE
		 ORDER BY start_time DESC
		 LIMIT 500`,
	); err == nil {
		for rows.Next() {
			var key string
			var endTime time.Time
			if rows.Scan(&key, &endTime) == nil {
				urls = append(urls, xmlURL{
					Loc:     fmt.Sprintf("%s/contests/%s", baseURL, key),
					LastMod: endTime.UTC().Format(time.RFC3339),
				})
			}
		}
		rows.Close()
	}

	if rows, err := h.db.QueryContext(c.Context(),
		`SELECT id, publish_on
		 FROM blog_posts
		 WHERE COALESCE(is_visible, FALSE) = TRUE AND publish_on <= NOW()
		 ORDER BY publish_on DESC, id DESC
		 LIMIT 500`,
	); err == nil {
		for rows.Next() {
			var id int32
			var pub time.Time
			if rows.Scan(&id, &pub) == nil {
				urls = append(urls, xmlURL{
					Loc:     fmt.Sprintf("%s/post/%d", baseURL, id),
					LastMod: pub.UTC().Format(time.RFC3339),
				})
			}
		}
		rows.Close()
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(xmlURLSet{
		Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9",
		URLs:  urls,
	}); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to encode sitemap")
	}

	c.Set(fiber.HeaderContentType, "application/xml; charset=utf-8")
	return c.Send(buf.Bytes())
}

type rssDocument struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	Description string    `xml:"description"`
	Items       []rssItem `xml:"item"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
	Author      string `xml:"author,omitempty"`
	Description string `xml:"description"`
}

// RSS generates an RSS 2.0 feed of the latest 20 published blog posts.
// GET /rss.xml
func (h *FeedsHandler) RSS(c *fiber.Ctx) error {
	site := h.settings.Site()
	baseURL := strings.TrimRight(site.URL, "/")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	siteName := strings.TrimSpace(site.Name)
	if siteName == "" {
		siteName = "VNOJ"
	}

	items := make([]rssItem, 0)
	rows, err := h.db.QueryContext(c.Context(), `
		SELECT bp.id, bp.title, COALESCE(NULLIF(bp.summary, ''), bp.content), bp.publish_on, u.username
		FROM blog_posts bp
		JOIN users u ON u.id = bp.author_id
		WHERE COALESCE(bp.is_visible, FALSE) = TRUE AND bp.publish_on <= NOW()
		ORDER BY bp.publish_on DESC, bp.id DESC
		LIMIT 20`)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to query rss posts")
	}
	defer rows.Close()

	for rows.Next() {
		var id int32
		var title, desc, author string
		var pub time.Time
		if rows.Scan(&id, &title, &desc, &pub, &author) == nil {
			link := fmt.Sprintf("%s/post/%d", baseURL, id)
			items = append(items, rssItem{
				Title:       title,
				Link:        link,
				GUID:        link,
				PubDate:     pub.UTC().Format(time.RFC1123Z),
				Author:      author,
				Description: desc,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to read rss posts")
	}

	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(rssDocument{
		Version: "2.0",
		Channel: rssChannel{
			Title:       siteName + " Blog",
			Link:        baseURL + "/",
			Description: siteName + " announcements and editorial feed",
			Items:       items,
		},
	}); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "failed to encode rss feed")
	}

	c.Set(fiber.HeaderContentType, "application/rss+xml; charset=utf-8")
	return c.Send(buf.Bytes())
}
