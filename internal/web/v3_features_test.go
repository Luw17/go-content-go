package web

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/content"
	"github.com/Luw17/go-content-go/internal/mcp"
	"github.com/Luw17/go-content-go/internal/siteconfig"
	"github.com/Luw17/go-content-go/internal/webhooks"
)

func newV3TestServer(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()
	db := newTestDB(t)
	h, err := NewHandler(db, Options{
		UploadDir: t.TempDir(),
		ThemeDir:  t.TempDir(),
		PluginDir: t.TempDir(),
		BackupDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, db
}

func TestLLMsTxtAndFullEndpoints(t *testing.T) {
	handler, db := newV3TestServer(t)
	ctx := context.Background()
	user, err := auth.CreateInitialAdmin(ctx, db, "admin", "strong-pass-12345")
	if err != nil {
		t.Fatal(err)
	}
	settings, err := siteconfig.Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	settings.Title = "GCG Blog"
	settings.Tagline = "Fast Go CMS"
	settings.SiteURL = "https://blog.example.com"
	settings.SEODefaultDescription = "AI-ready single binary CMS"
	settings.SEORobotsIndexing = siteconfig.RobotsIndex
	settings.ShowOnFront = siteconfig.FrontPosts
	if err := siteconfig.Save(ctx, db, settings); err != nil {
		t.Fatal(err)
	}
	if _, err := content.Save(ctx, db, content.Input{
		Type: content.TypePost, Title: "Hello AI", Slug: "hello-ai",
		Content: "## Intro\nMarkdown body for LLMs.", Status: content.StatusPublished,
		SEODescription: "Post summary for agents",
	}, user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := content.Save(ctx, db, content.Input{
		Type: content.TypePost, Title: "Hidden Post", Slug: "hidden-post",
		Content: "Should not appear.", Status: content.StatusPublished, Noindex: true,
	}, user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := content.Save(ctx, db, content.Input{
		Type: content.TypePage, Title: "About Us", Slug: "about",
		Content: "About page body.", Status: content.StatusPublished,
	}, user.ID); err != nil {
		t.Fatal(err)
	}

	// GET /llms.txt
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /llms.txt status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/markdown") {
		t.Errorf("Content-Type = %q, want text/markdown", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"# GCG Blog",
		"> AI-ready single binary CMS",
		"[Hello AI](https://blog.example.com/hello-ai): Post summary for agents",
		"[About Us](https://blog.example.com/about)",
		"https://blog.example.com/api/v1/openapi.json",
		"https://blog.example.com/llms-full.txt",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/llms.txt missing %q\nbody:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Hidden Post") {
		t.Errorf("/llms.txt leaked noindex post")
	}

	// HEAD /llms.txt
	headRec := httptest.NewRecorder()
	handler.ServeHTTP(headRec, httptest.NewRequest(http.MethodHead, "/llms.txt", nil))
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD /llms.txt = status %d len %d", headRec.Code, headRec.Body.Len())
	}

	// GET /llms-full.txt
	fullRec := httptest.NewRecorder()
	handler.ServeHTTP(fullRec, httptest.NewRequest(http.MethodGet, "/llms-full.txt", nil))
	if fullRec.Code != http.StatusOK {
		t.Fatalf("GET /llms-full.txt status = %d, want 200", fullRec.Code)
	}
	if !strings.Contains(fullRec.Body.String(), "Markdown body for LLMs.") {
		t.Errorf("/llms-full.txt missing full markdown body")
	}
}

func TestHeadlessWriteAPIAndOpenAPIAndWebhooks(t *testing.T) {
	handler, db := newV3TestServer(t)
	ctx := context.Background()
	admin, err := auth.CreateInitialAdmin(ctx, db, "admin", "strong-pass-12345")
	if err != nil {
		t.Fatal(err)
	}
	_, rawKey, err := auth.CreateAPIKey(ctx, db, "CI Writer", admin.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Set up webhook receiver.
	var mu sync.Mutex
	var events []string
	var lastSig string
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		mu.Lock()
		events = append(events, r.Header.Get("X-GCG-Event"))
		lastSig = r.Header.Get("X-GCG-Signature")
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	prevAllow := webhooks.AllowPrivateTargetsForTest
	webhooks.AllowPrivateTargetsForTest = true
	defer func() { webhooks.AllowPrivateTargetsForTest = prevAllow }()

	if _, err := webhooks.Create(ctx, db, "Test Hook", hookSrv.URL, "secret-123", "*"); err != nil {
		t.Fatal(err)
	}

	// 1. Unauthorized POST rejected.
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/v1/posts", strings.NewReader(`{"title":"No Auth"}`))
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST /api/v1/posts = %d, want 401", unauthRec.Code)
	}

	// 2. Create category via API.
	catReq := httptest.NewRequest(http.MethodPost, "/api/v1/categories", strings.NewReader(`{"name":"Releases"}`))
	catReq.Header.Set("X-API-Key", rawKey)
	catRec := httptest.NewRecorder()
	handler.ServeHTTP(catRec, catReq)
	if catRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/categories = %d (%s), want 201", catRec.Code, catRec.Body.String())
	}
	var createdCat apiCategory
	if err := json.Unmarshal(catRec.Body.Bytes(), &createdCat); err != nil {
		t.Fatal(err)
	}

	// 3. Create published post via API.
	postBody, _ := json.Marshal(map[string]any{
		"title":        "Launch v3.0",
		"slug":         "launch-v3",
		"content":      "# v3.0\nNow with MCP and webhooks!",
		"status":       "published",
		"category_ids": []int64{createdCat.ID},
		"tags":         []string{"release", "ai"},
	})
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/posts", bytes.NewReader(postBody))
	createReq.Header.Set("Authorization", "Bearer "+rawKey)
	createRec := httptest.NewRecorder()
	handler.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/posts = %d (%s), want 201", createRec.Code, createRec.Body.String())
	}

	// 4. Update post via PUT.
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/posts/launch-v3", strings.NewReader(`{"title":"Launch v3.0 Updated","status":"published"}`))
	putReq.Header.Set("X-API-Key", rawKey)
	putRec := httptest.NewRecorder()
	handler.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/posts/launch-v3 = %d (%s), want 200", putRec.Code, putRec.Body.String())
	}
	if !strings.Contains(putRec.Body.String(), "Launch v3.0 Updated") {
		t.Errorf("PUT response missing updated title: %s", putRec.Body.String())
	}

	// 5. Delete post via DELETE.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/posts/launch-v3?permanent=1", nil)
	delReq.Header.Set("X-API-Key", rawKey)
	delRec := httptest.NewRecorder()
	handler.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/posts/launch-v3 = %d (%s), want 200", delRec.Code, delRec.Body.String())
	}

	// Wait for in-flight webhooks via graceful shutdown waiter.
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if waiter, ok := handler.(interface{ WaitNotifications(context.Context) error }); ok {
		if err := waiter.WaitNotifications(waitCtx); err != nil {
			t.Fatalf("WaitNotifications: %v", err)
		}
	}
	mu.Lock()
	gotEvents := append([]string(nil), events...)
	sig := lastSig
	mu.Unlock()
	if len(gotEvents) != 3 {
		t.Fatalf("webhook events = %v, want 3 (published, updated, deleted)", gotEvents)
	}
	if !strings.HasPrefix(sig, "sha256=") {
		t.Errorf("X-GCG-Signature = %q, want sha256= prefix", sig)
	}

	// 6. OpenAPI 3.1 spec and docs endpoints.
	specRec := httptest.NewRecorder()
	handler.ServeHTTP(specRec, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.json", nil))
	if specRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/openapi.json = %d, want 200", specRec.Code)
	}
	var spec map[string]any
	if err := json.Unmarshal(specRec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("invalid OpenAPI JSON: %v", err)
	}
	if spec["openapi"] != "3.1.0" {
		t.Errorf("openapi version = %v, want 3.1.0", spec["openapi"])
	}

	docsRec := httptest.NewRecorder()
	handler.ServeHTTP(docsRec, httptest.NewRequest(http.MethodGet, "/api/v1/docs", nil))
	if docsRec.Code != http.StatusOK || !strings.Contains(docsRec.Body.String(), "/api/v1/openapi.json") {
		t.Fatalf("GET /api/v1/docs = %d", docsRec.Code)
	}
}

func TestAdminWebhookManagement(t *testing.T) {
	handler, db := newV3TestServer(t)
	ctx := context.Background()
	admin, err := auth.CreateInitialAdmin(ctx, db, "admin", "strong-pass-12345")
	if err != nil {
		t.Fatal(err)
	}
	tok, exp, err := auth.CreateSession(ctx, db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	session := &http.Cookie{Name: sessionCookieName, Value: tok, Path: "/", Expires: exp}
	settingsPage := getWithCookies(handler, "/admin/settings", session)
	if settingsPage.Code != http.StatusOK {
		t.Fatalf("GET /admin/settings = %d, want 200", settingsPage.Code)
	}
	csrfCookie := cookieNamed(t, settingsPage, csrfCookieName)
	csrfToken := csrfCookie.Value

	form := url.Values{
		"csrf_token":     {csrfToken},
		"webhook_name":   {"Vercel Hook"},
		"webhook_url":    {"https://example.com/hook"},
		"webhook_events": {"post.published,post.updated"},
		"webhook_secret": {"s3cr3t"},
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/settings/webhooks", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(session)
	req.AddCookie(csrfCookie)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "webhook=created") {
		t.Fatalf("POST /admin/settings/webhooks = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	hooks, err := webhooks.List(ctx, db)
	if err != nil || len(hooks) != 1 || hooks[0].Name != "Vercel Hook" {
		t.Fatalf("webhooks.List() = %+v, %v", hooks, err)
	}
}

func TestRemoteMCPHTTPAndStdioProxy(t *testing.T) {
	handler, db := newV3TestServer(t)
	ctx := context.Background()
	admin, err := auth.CreateInitialAdmin(ctx, db, "admin", "strong-pass-12345")
	if err != nil {
		t.Fatal(err)
	}
	_, rawKey, err := auth.CreateAPIKey(ctx, db, "Remote MCP Agent", admin.ID)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Unauthenticated POST /mcp must return 401.
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`)))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST /mcp = %d, want 401", unauthRec.Code)
	}

	// 2. End-to-end remote stdio proxy -> HTTP POST /mcp -> SQLite -> Public API.
	ts := httptest.NewServer(handler)
	defer ts.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_content","arguments":{"type":"post","title":"Remote MCP Post","slug":"remote-mcp-post","content":"Created over HTTPS MCP!","status":"published"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := mcp.ServeRemoteStdio(ctx, ts.URL, rawKey, strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeRemoteStdio() error = %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("remote MCP responses = %d, want 2\noutput:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[1], "Remote MCP Post") {
		t.Errorf("create_content response missing Remote MCP Post: %s", lines[1])
	}

	// 3. Confirm cache was invalidated and post is immediately visible via GET /api/v1/posts/remote-mcp-post.
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/v1/posts/remote-mcp-post", nil))
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), "Created over HTTPS MCP!") {
		t.Fatalf("GET /api/v1/posts/remote-mcp-post = %d (%s)", getRec.Code, getRec.Body.String())
	}
}
