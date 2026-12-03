package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/content"
	"github.com/Luw17/go-content-go/internal/siteconfig"
)

func TestAdminJSONEndpointsCSRF(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	admin, err := auth.CreateInitialAdmin(ctx, db, "json_admin", "a-very-secure-password")
	if err != nil {
		t.Fatal(err)
	}
	adminTok, adminExp, err := auth.CreateSession(ctx, db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	adminCookie := &http.Cookie{Name: sessionCookieName, Value: adminTok, Path: "/", Expires: adminExp}

	h, err := NewHandler(db, Options{
		UploadDir: t.TempDir(),
		ThemeDir:  t.TempDir(),
		PluginDir: t.TempDir(),
		BackupDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}

	catPage := getWithCookies(h, "/admin/categories", adminCookie)
	if catPage.Code != http.StatusOK {
		t.Fatalf("GET /admin/categories status = %d, want 200", catPage.Code)
	}
	csrfCookie := cookieNamed(t, catPage, csrfCookieName)
	csrfToken := csrfCookie.Value

	postJSON := func(path, payload, headerToken string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		if headerToken != "" {
			req.Header.Set("X-CSRF-Token", headerToken)
		}
		req.AddCookie(adminCookie)
		req.AddCookie(csrfCookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. POST /admin/media/folders
	if rec := postJSON("/admin/media/folders", `{"name":"Campanhas"}`, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /admin/media/folders without X-CSRF-Token status = %d, want 403", rec.Code)
	}
	if rec := postJSON("/admin/media/folders", `{"name":"Campanhas"}`, "invalid-token"); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /admin/media/folders with invalid X-CSRF-Token status = %d, want 403", rec.Code)
	}
	folderRec := postJSON("/admin/media/folders", `{"name":"Campanhas"}`, csrfToken)
	if folderRec.Code != http.StatusCreated {
		t.Fatalf("POST /admin/media/folders with valid X-CSRF-Token status = %d, want 201 (body=%q)", folderRec.Code, folderRec.Body.String())
	}
	var folder MediaFolder
	if err := json.NewDecoder(bytes.NewReader(folderRec.Body.Bytes())).Decode(&folder); err != nil {
		t.Fatalf("decode created folder JSON: %v", err)
	}
	if folder.ID <= 0 || folder.Name != "Campanhas" {
		t.Fatalf("created folder = %+v, want ID > 0 and Name = Campanhas", folder)
	}

	// 2. POST /admin/categories/save
	if rec := postJSON("/admin/categories/save", `{"name":"Engenharia"}`, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /admin/categories/save without X-CSRF-Token status = %d, want 403", rec.Code)
	}
	if rec := postJSON("/admin/categories/save", `{"name":"Engenharia"}`, "wrong-token"); rec.Code != http.StatusForbidden {
		t.Fatalf("POST /admin/categories/save with invalid X-CSRF-Token status = %d, want 403", rec.Code)
	}
	catRec := postJSON("/admin/categories/save", `{"name":"Engenharia"}`, csrfToken)
	if catRec.Code != http.StatusOK {
		t.Fatalf("POST /admin/categories/save with valid X-CSRF-Token status = %d, want 200 (body=%q)", catRec.Code, catRec.Body.String())
	}
	var savedCat content.Category
	if err := json.NewDecoder(bytes.NewReader(catRec.Body.Bytes())).Decode(&savedCat); err != nil {
		t.Fatalf("decode saved category JSON: %v", err)
	}
	if savedCat.ID <= 0 || savedCat.Name != "Engenharia" {
		t.Fatalf("saved category = %+v, want ID > 0 and Name = Engenharia", savedCat)
	}
}

func TestCategoryReorderPersistsOrder(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	admin, err := auth.CreateInitialAdmin(ctx, db, "order_admin", "a-very-secure-password")
	if err != nil {
		t.Fatal(err)
	}
	adminTok, adminExp, err := auth.CreateSession(ctx, db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	adminCookie := &http.Cookie{Name: sessionCookieName, Value: adminTok, Path: "/", Expires: adminExp}

	alpha, err := content.SaveCategory(ctx, db, content.CategoryInput{Name: "Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	beta, err := content.SaveCategory(ctx, db, content.CategoryInput{Name: "Beta"})
	if err != nil {
		t.Fatal(err)
	}
	gamma, err := content.SaveCategory(ctx, db, content.CategoryInput{Name: "Gamma"})
	if err != nil {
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

	catPage := getWithCookies(h, "/admin/categories", adminCookie)
	csrfCookie := cookieNamed(t, catPage, csrfCookieName)
	csrf := csrfCookie.Value

	// Form-encoded reorder (as sent by admin.js drag-and-drop).
	reorderForm := postForm(h, "/admin/categories/reorder", url.Values{
		"csrf_token": {csrf},
		"order":      {fmt.Sprintf("%d,%d,%d", gamma.ID, alpha.ID, beta.ID)},
	}, adminCookie, csrfCookie)
	if reorderForm.Code != http.StatusNoContent {
		t.Fatalf("POST /admin/categories/reorder (form) status = %d, want 204", reorderForm.Code)
	}

	cats, err := content.CategoriesWithParents(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(cats) != 3 || cats[0].ID != gamma.ID || cats[1].ID != alpha.ID || cats[2].ID != beta.ID {
		t.Fatalf("categories after form reorder = %+v, want [Gamma, Alpha, Beta]", cats)
	}

	// JSON reorder with X-CSRF-Token.
	payload := fmt.Sprintf(`{"order":[%d,%d,%d]}`, beta.ID, gamma.ID, alpha.ID)
	req := httptest.NewRequest(http.MethodPost, "/admin/categories/reorder", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrf)
	req.AddCookie(adminCookie)
	req.AddCookie(csrfCookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST /admin/categories/reorder (JSON) status = %d, want 204", rec.Code)
	}

	cats, err = content.Categories(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(cats) != 3 || cats[0].ID != beta.ID || cats[1].ID != gamma.ID || cats[2].ID != alpha.ID {
		t.Fatalf("categories after JSON reorder = %+v, want [Beta, Gamma, Alpha]", cats)
	}
}

func TestWaitNotificationsWaitsForInFlightWebhook(t *testing.T) {
	prevAllow := allowPrivateWebhookTargetsForTest
	allowPrivateWebhookTargetsForTest = true
	t.Cleanup(func() { allowPrivateWebhookTargetsForTest = prevAllow })

	var delivered atomic.Bool
	webhookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(120 * time.Millisecond)
		delivered.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer webhookSrv.Close()

	ctx := context.Background()
	db := newTestDB(t)
	settings, err := siteconfig.Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	settings.FormWebhookURL = webhookSrv.URL
	if err := siteconfig.Save(ctx, db, settings); err != nil {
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

	rec := postForm(h, "/forms/submit", url.Values{
		"form_id":   {"contato"},
		"page_path": {"/"},
		"name":      {"Maria"},
		"email":     {"maria@example.com"},
		"message":   {"Olá, gostaria de testar o shutdown gracioso."},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /forms/submit status = %d, want 303", rec.Code)
	}

	waiter, ok := h.(interface{ WaitNotifications(context.Context) error })
	if !ok {
		t.Fatal("handler does not implement WaitNotifications(context.Context) error")
	}
	waitCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := waiter.WaitNotifications(waitCtx); err != nil {
		t.Fatalf("WaitNotifications() error = %v", err)
	}
	if !delivered.Load() {
		t.Fatal("WaitNotifications returned before in-flight webhook completed")
	}
}
