package siteconfig

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	FrontPosts = "posts"
	FrontPage  = "page"

	RobotsIndex   = "index"
	RobotsNoindex = "noindex"
)

var ErrInvalidSettings = errors.New("invalid site settings")

type Settings struct {
	Title                  string
	Tagline                string
	Logo                   string
	Favicon                string
	AppleTouchIcon         string
	ShowOnFront            string
	PageOnFront            int64
	HomeIntroTitle         string
	HomePostsTitle         string
	SiteURL                string
	SEODefaultDescription  string
	SEODefaultOGImage      string
	SEOTwitterHandle       string
	SEORobotsIndexing      string
	GEORegion              string
	GEOPlacename           string
	GEOLatitude            string
	GEOLongitude           string
	AutoRedirectSlugChange bool
	FormWebhookURL         string
	FormNotifyEmail        string
	SMTPHost               string
	SMTPPort               string
	SMTPUser               string
	SMTPPass               string
	SMTPFrom               string
}

func Defaults() Settings {
	return Settings{
		Title:                 "Go Content Go!",
		Tagline:               "Um espaço para compartilhar ideias.",
		ShowOnFront:           FrontPosts,
		HomeIntroTitle:        "Ideias para ler com calma.",
		HomePostsTitle:        "Publicações recentes",
		SiteURL:               "",
		SEODefaultDescription: "",
		SEODefaultOGImage:     "",
		SEOTwitterHandle:      "",
		SEORobotsIndexing:     RobotsIndex,
	}
}

func Load(ctx context.Context, db *sql.DB) (Settings, error) {
	settings := Defaults()
	rows, err := db.QueryContext(ctx, `
		SELECT key, value FROM options
		WHERE key IN (
			'site_title', 'site_tagline', 'site_logo', 'site_favicon', 'site_apple_touch_icon',
			'show_on_front', 'page_on_front',
			'home_intro_title', 'home_posts_title',
			'site_url', 'seo_default_description', 'seo_default_og_image',
			'seo_twitter_handle', 'seo_robots_indexing', 'auto_redirect_slug_change',
			'geo_region', 'geo_placename', 'geo_latitude', 'geo_longitude',
			'form_webhook_url', 'form_notify_email',
			'smtp_host', 'smtp_port', 'smtp_user', 'smtp_pass', 'smtp_from'
		)
	`)
	if err != nil {
		return Settings{}, fmt.Errorf("load site settings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return Settings{}, fmt.Errorf("scan site setting: %w", err)
		}
		switch key {
		case "site_title":
			if strings.TrimSpace(value) != "" {
				settings.Title = value
			}
		case "site_tagline":
			settings.Tagline = value
		case "site_logo":
			settings.Logo = value
		case "site_favicon":
			settings.Favicon = strings.TrimSpace(value)
		case "site_apple_touch_icon":
			settings.AppleTouchIcon = strings.TrimSpace(value)
		case "show_on_front":
			if value == FrontPage {
				settings.ShowOnFront = FrontPage
			}
		case "page_on_front":
			id, err := strconv.ParseInt(value, 10, 64)
			if err == nil && id > 0 {
				settings.PageOnFront = id
			}
		case "home_intro_title":
			if strings.TrimSpace(value) != "" {
				settings.HomeIntroTitle = value
			}
		case "home_posts_title":
			if strings.TrimSpace(value) != "" {
				settings.HomePostsTitle = value
			}
		case "site_url":
			settings.SiteURL = strings.TrimRight(strings.TrimSpace(value), "/")
		case "seo_default_description":
			settings.SEODefaultDescription = strings.TrimSpace(value)
		case "seo_default_og_image":
			settings.SEODefaultOGImage = strings.TrimSpace(value)
		case "seo_twitter_handle":
			settings.SEOTwitterHandle = strings.TrimSpace(value)
		case "seo_robots_indexing":
			if value == RobotsNoindex {
				settings.SEORobotsIndexing = RobotsNoindex
			} else {
				settings.SEORobotsIndexing = RobotsIndex
			}
		case "geo_region":
			settings.GEORegion = strings.TrimSpace(value)
		case "geo_placename":
			settings.GEOPlacename = strings.TrimSpace(value)
		case "geo_latitude":
			settings.GEOLatitude = strings.TrimSpace(value)
		case "geo_longitude":
			settings.GEOLongitude = strings.TrimSpace(value)
		case "auto_redirect_slug_change":
			settings.AutoRedirectSlugChange = value == "1" || strings.EqualFold(value, "true")
		case "form_webhook_url":
			settings.FormWebhookURL = strings.TrimSpace(value)
		case "form_notify_email":
			settings.FormNotifyEmail = strings.TrimSpace(value)
		case "smtp_host":
			settings.SMTPHost = strings.TrimSpace(value)
		case "smtp_port":
			settings.SMTPPort = strings.TrimSpace(value)
		case "smtp_user":
			settings.SMTPUser = strings.TrimSpace(value)
		case "smtp_pass":
			settings.SMTPPass = value
		case "smtp_from":
			settings.SMTPFrom = strings.TrimSpace(value)
		}
	}
	if err := rows.Err(); err != nil {
		return Settings{}, fmt.Errorf("read site settings: %w", err)
	}
	if err := rows.Close(); err != nil {
		return Settings{}, fmt.Errorf("close site settings: %w", err)
	}
	return settings, nil
}

func Save(ctx context.Context, db *sql.DB, settings Settings) error {
	settings.Title = strings.TrimSpace(settings.Title)
	settings.Tagline = strings.TrimSpace(settings.Tagline)
	settings.Logo = strings.TrimSpace(settings.Logo)
	settings.Favicon = strings.TrimSpace(settings.Favicon)
	settings.AppleTouchIcon = strings.TrimSpace(settings.AppleTouchIcon)
	settings.HomeIntroTitle = strings.TrimSpace(settings.HomeIntroTitle)
	settings.HomePostsTitle = strings.TrimSpace(settings.HomePostsTitle)
	settings.SiteURL = strings.TrimRight(strings.TrimSpace(settings.SiteURL), "/")
	settings.SEODefaultDescription = strings.TrimSpace(settings.SEODefaultDescription)
	settings.SEODefaultOGImage = strings.TrimSpace(settings.SEODefaultOGImage)
	settings.SEOTwitterHandle = strings.TrimSpace(settings.SEOTwitterHandle)
	settings.GEORegion = strings.TrimSpace(settings.GEORegion)
	settings.GEOPlacename = strings.TrimSpace(settings.GEOPlacename)
	settings.GEOLatitude = strings.TrimSpace(settings.GEOLatitude)
	settings.GEOLongitude = strings.TrimSpace(settings.GEOLongitude)
	if settings.SEORobotsIndexing != RobotsNoindex {
		settings.SEORobotsIndexing = RobotsIndex
	}
	if settings.GEOLatitude != "" {
		lat, err := strconv.ParseFloat(settings.GEOLatitude, 64)
		if err != nil || lat < -90 || lat > 90 {
			return ErrInvalidSettings
		}
	}
	if settings.GEOLongitude != "" {
		lon, err := strconv.ParseFloat(settings.GEOLongitude, 64)
		if err != nil || lon < -180 || lon > 180 {
			return ErrInvalidSettings
		}
	}

	if settings.Title == "" || len([]rune(settings.Title)) > 120 ||
		len([]rune(settings.Tagline)) > 250 ||
		len([]rune(settings.Favicon)) > 2048 ||
		len([]rune(settings.AppleTouchIcon)) > 2048 ||
		settings.HomeIntroTitle == "" || len([]rune(settings.HomeIntroTitle)) > 120 ||
		settings.HomePostsTitle == "" || len([]rune(settings.HomePostsTitle)) > 120 ||
		len([]rune(settings.SiteURL)) > 2000 ||
		len([]rune(settings.SEODefaultDescription)) > 500 ||
		len([]rune(settings.SEODefaultOGImage)) > 2048 ||
		len([]rune(settings.SEOTwitterHandle)) > 100 ||
		len([]rune(settings.GEORegion)) > 32 ||
		len([]rune(settings.GEOPlacename)) > 120 ||
		(settings.ShowOnFront != FrontPosts && settings.ShowOnFront != FrontPage) ||
		(settings.ShowOnFront == FrontPage && settings.PageOnFront <= 0) ||
		(settings.ShowOnFront == FrontPosts && settings.PageOnFront != 0) {
		return ErrInvalidSettings
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin site settings update: %w", err)
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	autoRedirectVal := "0"
	if settings.AutoRedirectSlugChange {
		autoRedirectVal = "1"
	}
	values := []struct {
		key   string
		value string
	}{
		{"site_title", settings.Title},
		{"site_tagline", settings.Tagline},
		{"site_logo", settings.Logo},
		{"site_favicon", settings.Favicon},
		{"site_apple_touch_icon", settings.AppleTouchIcon},
		{"show_on_front", settings.ShowOnFront},
		{"page_on_front", strconv.FormatInt(settings.PageOnFront, 10)},
		{"home_intro_title", settings.HomeIntroTitle},
		{"home_posts_title", settings.HomePostsTitle},
		{"site_url", settings.SiteURL},
		{"seo_default_description", settings.SEODefaultDescription},
		{"seo_default_og_image", settings.SEODefaultOGImage},
		{"seo_twitter_handle", settings.SEOTwitterHandle},
		{"seo_robots_indexing", settings.SEORobotsIndexing},
		{"geo_region", settings.GEORegion},
		{"geo_placename", settings.GEOPlacename},
		{"geo_latitude", settings.GEOLatitude},
		{"geo_longitude", settings.GEOLongitude},
		{"auto_redirect_slug_change", autoRedirectVal},
		{"form_webhook_url", strings.TrimSpace(settings.FormWebhookURL)},
		{"form_notify_email", strings.TrimSpace(settings.FormNotifyEmail)},
		{"smtp_host", strings.TrimSpace(settings.SMTPHost)},
		{"smtp_port", strings.TrimSpace(settings.SMTPPort)},
		{"smtp_user", strings.TrimSpace(settings.SMTPUser)},
		{"smtp_pass", settings.SMTPPass},
		{"smtp_from", strings.TrimSpace(settings.SMTPFrom)},
	}
	for _, setting := range values {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO options (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
		`, setting.key, setting.value, now); err != nil {
			return fmt.Errorf("save site setting %q: %w", setting.key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit site settings: %w", err)
	}
	return nil
}
