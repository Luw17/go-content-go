package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/webhooks"
)

func TestAdminWebhookTestButtonEndpoint(t *testing.T) {
	db := newTestDB(t)
	handler, err := NewHandler(db, Options{UploadDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := auth.CreateInitialAdmin(context.Background(), db, "admin", "strong-password-123")
	if err != nil {
		t.Fatal(err)
	}
	tok, exp, err := auth.CreateSession(context.Background(), db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	sessionCookie := &http.Cookie{Name: sessionCookieName, Value: tok, Path: "/", Expires: exp}

	prevAllow := webhooks.AllowPrivateTargetsForTest
	webhooks.AllowPrivateTargetsForTest = true
	defer func() { webhooks.AllowPrivateTargetsForTest = prevAllow }()

	receivedEvent := ""
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedEvent = r.Header.Get("X-GCG-Event")
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	hook, err := webhooks.Create(context.Background(), db, "Settings Test Hook", hookSrv.URL, "sec", "*")
	if err != nil {
		t.Fatalf("webhooks.Create: %v", err)
	}

	settingsReq := httptest.NewRequest(http.MethodGet, "/admin/settings", nil)
	settingsReq.AddCookie(sessionCookie)
	settingsRec := httptest.NewRecorder()
	handler.ServeHTTP(settingsRec, settingsReq)
	if settingsRec.Code != http.StatusOK {
		t.Fatalf("GET /admin/settings status = %d, want 200", settingsRec.Code)
	}
	if !strings.Contains(settingsRec.Body.String(), "/admin/settings/webhooks/"+strconv.FormatInt(hook.ID, 10)+"/test") {
		t.Fatalf("GET /admin/settings missing test webhook button")
	}

	csrf := cookieNamed(t, settingsRec, csrfCookieName)
	csrfToken := csrfFromBody(t, settingsRec.Body.String())

	testRec := postForm(handler, "/admin/settings/webhooks/"+strconv.FormatInt(hook.ID, 10)+"/test", url.Values{
		"csrf_token": {csrfToken},
	}, sessionCookie, csrf)
	if testRec.Code != http.StatusSeeOther || testRec.Header().Get("Location") != "/admin/settings?webhook=tested" {
		t.Fatalf("POST webhook test = %d loc=%q, want 303 /admin/settings?webhook=tested", testRec.Code, testRec.Header().Get("Location"))
	}
	if receivedEvent != webhooks.EventTest {
		t.Fatalf("received webhook event = %q, want %q", receivedEvent, webhooks.EventTest)
	}
}
