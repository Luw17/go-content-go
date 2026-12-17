package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Luw17/go-content-go/internal/siteconfig"
)

func TestSetupAutoDetectsAndSavesSiteURL(t *testing.T) {
	db := newTestDB(t)
	handler, err := NewHandler(db, Options{UploadDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	// 1. GET /admin/setup behind a reverse proxy (Host + X-Forwarded-Proto: https)
	req := httptest.NewRequest(http.MethodGet, "http://cms.example.com/admin/setup", nil)
	req.Host = "cms.example.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /admin/setup status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `value="https://cms.example.com"`) {
		t.Fatalf("GET /admin/setup did not pre-fill detected https site_url; body=%s", body)
	}

	csrf := cookieNamed(t, rec, csrfCookieName)
	csrfToken := csrfFromBody(t, body)

	// 2. POST /admin/setup with invalid site_url returns 422 and keeps setup open
	invalidResp := postForm(handler, "/admin/setup", url.Values{
		"csrf_token":            {csrfToken},
		"username":              {"admin"},
		"password":              {"strong-password-123"},
		"password_confirmation": {"strong-password-123"},
		"site_url":              {"ftp://invalid.example.com"},
	}, csrf)
	if invalidResp.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST /admin/setup invalid site_url status = %d, want 422", invalidResp.Code)
	}
	if !strings.Contains(invalidResp.Body.String(), "http://") {
		t.Fatalf("expected URL validation error message, got: %s", invalidResp.Body.String())
	}

	// 3. POST /admin/setup with edited valid site_url creates admin and persists site_url
	csrfToken2 := csrfFromBody(t, invalidResp.Body.String())
	validResp := postForm(handler, "/admin/setup", url.Values{
		"csrf_token":            {csrfToken2},
		"username":              {"admin"},
		"password":              {"strong-password-123"},
		"password_confirmation": {"strong-password-123"},
		"site_url":              {"https://custom.example.org/"},
	}, csrf)
	if validResp.Code != http.StatusSeeOther {
		t.Fatalf("POST /admin/setup valid status = %d, want 303; body=%s", validResp.Code, validResp.Body.String())
	}

	settings, err := siteconfig.Load(context.Background(), db)
	if err != nil {
		t.Fatalf("siteconfig.Load() error = %v", err)
	}
	if settings.SiteURL != "https://custom.example.org" {
		t.Fatalf("saved SiteURL = %q, want %q", settings.SiteURL, "https://custom.example.org")
	}
}
