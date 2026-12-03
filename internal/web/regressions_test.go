package web

import (
	"context"
	"encoding/json"
	stdhtml "html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/content"
)

func TestMarkdownQuotesPreservedAcrossEditorSSRAndHeadlessAPI(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	admin, err := auth.CreateInitialAdmin(ctx, db, "md_admin", "a-very-secure-password")
	if err != nil {
		t.Fatal(err)
	}
	rawMD := "```go\nfmt.Println(\"hello\")\n```\n\n<script>alert(1)</script>"
	saved, err := content.Save(ctx, db, content.Input{
		Type:    content.TypePost,
		Title:   "Exemplo Go",
		Slug:    "exemplo-go",
		Content: rawMD,
		Status:  content.StatusPublished,
	}, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Content != rawMD {
		t.Fatalf("saved.Content = %q, want %q", saved.Content, rawMD)
	}

	h, err := NewHandler(db, Options{
		UploadDir: t.TempDir(),
		ThemeDir:  t.TempDir(),
		PluginDir: t.TempDir(),
		BackupDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Public SSR
	ssrRec := httptest.NewRecorder()
	h.ServeHTTP(ssrRec, httptest.NewRequest(http.MethodGet, "/exemplo-go", nil))
	if ssrRec.Code != http.StatusOK {
		t.Fatalf("GET /exemplo-go = %d, want 200", ssrRec.Code)
	}
	ssrBody := ssrRec.Body.String()
	if strings.Contains(ssrBody, "<script>alert(1)</script>") {
		t.Fatalf("SSR leaked script tag: %s", ssrBody)
	}
	if strings.Contains(ssrBody, "&amp;#34;") {
		t.Fatalf("SSR double-escaped quotes: %s", ssrBody)
	}
	if !strings.Contains(stdhtml.UnescapeString(ssrBody), `fmt.Println("hello")`) {
		t.Fatalf("SSR did not preserve Go code quotes")
	}

	// 2. Headless API
	apiRec := httptest.NewRecorder()
	h.ServeHTTP(apiRec, httptest.NewRequest(http.MethodGet, "/api/v1/posts/exemplo-go", nil))
	if apiRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/posts/exemplo-go = %d, want 200", apiRec.Code)
	}
	var detail apiContent
	if err := json.Unmarshal(apiRec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Content != rawMD {
		t.Fatalf("API content = %q, want %q", detail.Content, rawMD)
	}
	if strings.Contains(detail.ContentHTML, "<script") {
		t.Fatalf("API content_html leaked script tag: %s", detail.ContentHTML)
	}
	if strings.Contains(detail.ContentHTML, "&amp;#34;") {
		t.Fatalf("API content_html double-escaped quotes: %s", detail.ContentHTML)
	}
	if !strings.Contains(stdhtml.UnescapeString(detail.ContentHTML), `fmt.Println("hello")`) {
		t.Fatalf("API content_html did not preserve quotes: %s", detail.ContentHTML)
	}
}

func TestEditorPrepopulatesMarkdownPreviewAndUsesInputTrigger(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	admin, err := auth.CreateInitialAdmin(ctx, db, "preview_admin", "a-very-secure-password")
	if err != nil {
		t.Fatal(err)
	}
	post, err := content.Save(ctx, db, content.Input{
		Type:    content.TypePost,
		Title:   "Post com Preview",
		Slug:    "post-preview",
		Content: "## Subtítulo\n\nTexto em **negrito**.",
		Status:  content.StatusDraft,
	}, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	page, err := content.Save(ctx, db, content.Input{
		Type:    content.TypePage,
		Title:   "Página com Preview",
		Slug:    "pagina-preview",
		Content: "Conteúdo *em itálico*.",
		Status:  content.StatusDraft,
	}, admin.ID)
	if err != nil {
		t.Fatal(err)
	}

	tok, exp, err := auth.CreateSession(ctx, db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	sessionCookie := &http.Cookie{Name: sessionCookieName, Value: tok, Path: "/", Expires: exp}
	h, err := NewHandler(db, Options{
		UploadDir: t.TempDir(),
		ThemeDir:  t.TempDir(),
		PluginDir: t.TempDir(),
		BackupDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	postEdit := getWithCookies(h, "/admin/posts/"+strconv.FormatInt(post.ID, 10)+"/edit", sessionCookie)
	if postEdit.Code != http.StatusOK {
		t.Fatalf("GET post edit = %d, want 200", postEdit.Code)
	}
	postBody := postEdit.Body.String()
	if !strings.Contains(postBody, `hx-trigger="input changed delay:400ms, change"`) {
		t.Errorf("post editor missing updated hx-trigger attribute")
	}
	if !strings.Contains(postBody, `<div id="markdown-preview" class="markdown-preview"><h2>Subtítulo</h2>`) ||
		!strings.Contains(postBody, `<strong>negrito</strong>`) {
		t.Errorf("post editor did not pre-populate #markdown-preview")
	}

	pageEdit := getWithCookies(h, "/admin/pages/"+strconv.FormatInt(page.ID, 10)+"/edit", sessionCookie)
	if pageEdit.Code != http.StatusOK {
		t.Fatalf("GET page edit = %d, want 200", pageEdit.Code)
	}
	if !strings.Contains(pageEdit.Body.String(), `<div id="markdown-preview" class="markdown-preview"><p>Conteúdo <em>em itálico</em>.</p>`) {
		t.Errorf("page editor did not pre-populate #markdown-preview")
	}
}

func TestSummaryDoesNotInsertSpacesBeforePunctuation(t *testing.T) {
	rendered := `<p>Texto em <strong>negrito</strong>, <em>itálico</em> e <a href="https://go.dev">link</a>.</p><p>Segundo parágrafo.</p>`
	pub := newPublicItem(content.Item{Title: "Resumo"}, rendered)
	want := "Texto em negrito, itálico e link. Segundo parágrafo."
	if pub.Summary != want {
		t.Fatalf("Summary = %q, want %q", pub.Summary, want)
	}
}

func TestHeadlessAPIErrorsReturnCacheControlNoStore(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	if _, err := auth.CreateInitialAdmin(ctx, db, "api_err_admin", "a-very-secure-password"); err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(db, Options{
		UploadDir: t.TempDir(),
		ThemeDir:  t.TempDir(),
		PluginDir: t.TempDir(),
		BackupDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		path       string
		wantStatus int
	}{
		{"400 invalid pagination", "/api/v1/posts?page=0", http.StatusBadRequest},
		{"400 combined filter", "/api/v1/posts?category=go&tag=cms", http.StatusBadRequest},
		{"401 preview without key", "/api/v1/posts/qualquer?preview=1", http.StatusUnauthorized},
		{"404 missing post", "/api/v1/posts/nao-existe", http.StatusNotFound},
		{"404 unknown endpoint", "/api/v1/desconhecido", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != tc.wantStatus {
				t.Fatalf("GET %s = %d, want %d", tc.path, rec.Code, tc.wantStatus)
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Fatalf("GET %s Cache-Control = %q, want no-store", tc.path, cc)
			}
		})
	}
}

func TestEditorialThemeStylesInlineArticleLinks(t *testing.T) {
	cssPath := filepath.Join("..", "..", "themes", "editorial", "style.css")
	raw, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read editorial style.css: %v", err)
	}
	css := string(raw)
	if !strings.Contains(css, ".article-content a {") ||
		!strings.Contains(css, "text-decoration: underline;") ||
		!strings.Contains(css, "text-underline-offset: 0.18em;") {
		t.Fatalf("editorial style.css missing visible .article-content a rules")
	}
}

func TestAdminSingularButtonsSearchHeadingAndHeadlessFilters(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	admin, err := auth.CreateInitialAdmin(ctx, db, "ux_admin", "a-very-secure-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := content.Save(ctx, db, content.Input{
		Type:        content.TypePost,
		Title:       "Guia de Go",
		Slug:        "guia-de-go",
		Content:     "Aprenda Go com SQLite.",
		Status:      content.StatusPublished,
		NewCategory: "Engenharia",
		Tags:        "golang, backend",
	}, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := content.Save(ctx, db, content.Input{
		Type:    content.TypePage,
		Title:   "Sobre Go Content Go",
		Slug:    "sobre-gcg",
		Content: "Página institucional sobre Go.",
		Status:  content.StatusPublished,
	}, admin.ID); err != nil {
		t.Fatal(err)
	}

	tok, exp, err := auth.CreateSession(ctx, db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	sessionCookie := &http.Cookie{Name: sessionCookieName, Value: tok, Path: "/", Expires: exp}
	h, err := NewHandler(db, Options{
		UploadDir: t.TempDir(),
		ThemeDir:  t.TempDir(),
		PluginDir: t.TempDir(),
		BackupDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Admin list buttons in singular
	postsList := getWithCookies(h, "/admin/posts", sessionCookie)
	if !strings.Contains(postsList.Body.String(), `>Novo Post</a>`) {
		t.Errorf("/admin/posts missing singular 'Novo Post' button")
	}
	pagesList := getWithCookies(h, "/admin/pages", sessionCookie)
	if !strings.Contains(pagesList.Body.String(), `>Nova Página</a>`) {
		t.Errorf("/admin/pages missing singular 'Nova Página' button")
	}

	// 2. Public /search heading in default & editorial themes
	searchRec := httptest.NewRecorder()
	h.ServeHTTP(searchRec, httptest.NewRequest(http.MethodGet, "/search?q=Go", nil))
	if searchRec.Code != http.StatusOK || !strings.Contains(searchRec.Body.String(), `<h2 id="latest-posts">Resultados da busca</h2>`) {
		t.Errorf("default theme /search did not use neutral 'Resultados da busca' heading")
	}
	appearancePage := getWithCookies(h, "/admin/appearance", sessionCookie)
	appearanceCSRF := cookieNamed(t, appearancePage, csrfCookieName)
	activateResp := postForm(h, "/admin/appearance/editorial/activate", url.Values{
		"csrf_token": {csrfFromBody(t, appearancePage.Body.String())},
	}, sessionCookie, appearanceCSRF)
	if activateResp.Code != http.StatusSeeOther {
		t.Fatalf("activate editorial theme = %d, want 303", activateResp.Code)
	}
	searchEditorial := httptest.NewRecorder()
	h.ServeHTTP(searchEditorial, httptest.NewRequest(http.MethodGet, "/search?q=Go&t=editorial", nil))
	if searchEditorial.Code != http.StatusOK || !strings.Contains(searchEditorial.Body.String(), `<h2 id="latest-posts">Resultados da busca</h2>`) {
		t.Errorf("editorial theme /search did not use neutral 'Resultados da busca' heading")
	}

	// 3. Headless API category, tag, and search endpoints
	catRec := httptest.NewRecorder()
	h.ServeHTTP(catRec, httptest.NewRequest(http.MethodGet, "/api/v1/posts?category=engenharia", nil))
	if catRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/posts?category=engenharia = %d", catRec.Code)
	}
	var catResp apiPostList
	if err := json.Unmarshal(catRec.Body.Bytes(), &catResp); err != nil {
		t.Fatal(err)
	}
	if catResp.Total != 1 || len(catResp.Posts) != 1 || catResp.Posts[0].Slug != "guia-de-go" {
		t.Fatalf("unexpected category API response: %+v", catResp)
	}

	tagRec := httptest.NewRecorder()
	h.ServeHTTP(tagRec, httptest.NewRequest(http.MethodGet, "/api/v1/posts?tag=golang", nil))
	if tagRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/posts?tag=golang = %d", tagRec.Code)
	}
	var tagResp apiPostList
	if err := json.Unmarshal(tagRec.Body.Bytes(), &tagResp); err != nil {
		t.Fatal(err)
	}
	if tagResp.Total != 1 || len(tagResp.Posts) != 1 || tagResp.Posts[0].Slug != "guia-de-go" {
		t.Fatalf("unexpected tag API response: %+v", tagResp)
	}

	searchAPIRec := httptest.NewRecorder()
	h.ServeHTTP(searchAPIRec, httptest.NewRequest(http.MethodGet, "/api/v1/search?q="+url.QueryEscape("SQLite"), nil))
	if searchAPIRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/search?q=SQLite = %d", searchAPIRec.Code)
	}
	var searchAPIResp apiSearchList
	if err := json.Unmarshal(searchAPIRec.Body.Bytes(), &searchAPIResp); err != nil {
		t.Fatal(err)
	}
	if searchAPIResp.Total != 1 || len(searchAPIResp.Results) != 1 || searchAPIResp.Results[0].Slug != "guia-de-go" || searchAPIResp.Query != "SQLite" {
		t.Fatalf("unexpected search API response: %+v", searchAPIResp)
	}
}
