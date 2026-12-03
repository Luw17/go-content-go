package web

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/builder"
	"github.com/Luw17/go-content-go/internal/siteconfig"
	embeddedweb "github.com/Luw17/go-content-go/web"
)

func TestBrandAssetsCacheBusting(t *testing.T) {
	ctx := context.Background()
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

	brandAssets := []string{
		"brand/gcg-icon.svg",
		"brand/gcg-icon-dark.svg",
		"brand/gcg-logo-light.svg",
		"brand/gcg-logo-dark.svg",
	}
	versions := make(map[string]string, len(brandAssets))
	for _, asset := range brandAssets {
		v, err := embeddedweb.StaticVersion(asset)
		if err != nil {
			t.Fatalf("StaticVersion(%q): %v", asset, err)
		}
		if v == "" {
			t.Fatalf("StaticVersion(%q) returned empty hash", asset)
		}
		versions[asset] = v

		// With matching ?v=, Cache-Control must be immutable.
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/"+asset+"?v="+v, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /static/%s?v=... status = %d, want 200", asset, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
			t.Fatalf("GET /static/%s?v=... Cache-Control = %q, want immutable", asset, cc)
		}

		// Without ?v=, Cache-Control must be no-cache.
		recNoVer := httptest.NewRecorder()
		h.ServeHTTP(recNoVer, httptest.NewRequest(http.MethodGet, "/static/"+asset, nil))
		if recNoVer.Code != http.StatusOK {
			t.Fatalf("GET /static/%s status = %d, want 200", asset, recNoVer.Code)
		}
		if cc := recNoVer.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Fatalf("GET /static/%s Cache-Control = %q, want no-cache", asset, cc)
		}
	}

	// Setup page renders versioned brand SVGs.
	setupRec := httptest.NewRecorder()
	h.ServeHTTP(setupRec, httptest.NewRequest(http.MethodGet, "/admin/setup", nil))
	if setupRec.Code != http.StatusOK {
		t.Fatalf("GET /admin/setup status = %d, want 200", setupRec.Code)
	}
	setupBody := setupRec.Body.String()
	for _, want := range []string{
		"/static/brand/gcg-icon.svg?v=" + versions["brand/gcg-icon.svg"],
		"/static/brand/gcg-logo-light.svg?v=" + versions["brand/gcg-logo-light.svg"],
	} {
		if !strings.Contains(setupBody, want) {
			t.Errorf("/admin/setup missing versioned asset %q", want)
		}
	}

	// Create admin to test /admin/login and /admin/.
	admin, err := auth.CreateInitialAdmin(ctx, db, "brand_admin", "a-very-secure-password")
	if err != nil {
		t.Fatal(err)
	}

	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, httptest.NewRequest(http.MethodGet, "/admin/login", nil))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("GET /admin/login status = %d, want 200", loginRec.Code)
	}
	loginBody := loginRec.Body.String()
	for _, want := range []string{
		"/static/brand/gcg-icon.svg?v=" + versions["brand/gcg-icon.svg"],
		"/static/brand/gcg-logo-light.svg?v=" + versions["brand/gcg-logo-light.svg"],
	} {
		if !strings.Contains(loginBody, want) {
			t.Errorf("/admin/login missing versioned asset %q", want)
		}
	}

	token, expiresAt, err := auth.CreateSession(ctx, db, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	sessionCookie := &http.Cookie{Name: sessionCookieName, Value: token, Path: "/", Expires: expiresAt}
	adminRec := getWithCookies(h, "/admin/", sessionCookie)
	if adminRec.Code != http.StatusOK {
		t.Fatalf("GET /admin/ status = %d, want 200", adminRec.Code)
	}
	adminBody := adminRec.Body.String()
	for _, want := range []string{
		"/static/brand/gcg-icon.svg?v=" + versions["brand/gcg-icon.svg"],
		"/static/brand/gcg-icon-dark.svg?v=" + versions["brand/gcg-icon-dark.svg"],
	} {
		if !strings.Contains(adminBody, want) {
			t.Errorf("/admin/ missing versioned asset %q", want)
		}
	}
}

func TestDialSMTPImplicitTLSAndPlainTCP(t *testing.T) {
	// Borrow a valid self-signed test certificate from httptest.NewTLSServer.
	certSource := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	cert := certSource.TLS.Certificates[0]
	rootPool := x509.NewCertPool()
	rootPool.AddCert(certSource.Certificate())
	certSource.Close()

	// 1. Port 465 uses implicit TLS (SMTPS) with MinVersion >= TLS 1.2.
	tlsLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer tlsLn.Close()

	serverDone := make(chan error, 1)
	go func() {
		c, acceptErr := tlsLn.Accept()
		if acceptErr != nil {
			serverDone <- acceptErr
			return
		}
		defer c.Close()
		_, writeErr := c.Write([]byte("220 smtp.example.test ESMTP\r\n"))
		serverDone <- writeErr
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	clientTLS := &tls.Config{
		RootCAs:    rootPool,
		ServerName: "127.0.0.1",
	}
	conn, implicitTLS, err := dialSMTP(ctx, tlsLn.Addr().String(), "465", clientTLS)
	if err != nil {
		t.Fatalf("dialSMTP port 465 failed: %v", err)
	}
	defer conn.Close()
	if !implicitTLS {
		t.Fatalf("dialSMTP port 465 implicitTLS = false, want true")
	}
	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		t.Fatalf("dialSMTP port 465 returned %T, want *tls.Conn", conn)
	}
	if state := tlsConn.ConnectionState(); !state.HandshakeComplete || state.Version < tls.VersionTLS12 {
		t.Fatalf("unexpected TLS state: complete=%v version=%x", state.HandshakeComplete, state.Version)
	}
	if err := <-serverDone; err != nil {
		t.Fatalf("mock SMTPS server error: %v", err)
	}

	// 2. Port 587 uses plain TCP (leaving STARTTLS to the SMTP client).
	plainLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer plainLn.Close()

	go func() {
		if c, acceptErr := plainLn.Accept(); acceptErr == nil {
			_ = c.Close()
		}
	}()

	plainConn, implicitPlain, err := dialSMTP(ctx, plainLn.Addr().String(), "587", clientTLS)
	if err != nil {
		t.Fatalf("dialSMTP port 587 failed: %v", err)
	}
	defer plainConn.Close()
	if implicitPlain {
		t.Fatalf("dialSMTP port 587 implicitTLS = true, want false")
	}
	if _, isTLS := plainConn.(*tls.Conn); isTLS {
		t.Fatalf("dialSMTP port 587 returned *tls.Conn, want plain TCP conn")
	}
}

func TestSendFormWebhookDeliveryAndErrorHandling(t *testing.T) {
	prev := allowPrivateWebhookTargetsForTest
	allowPrivateWebhookTargetsForTest = true
	t.Cleanup(func() { allowPrivateWebhookTargetsForTest = prev })

	var received map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	sub := builder.FormSubmission{
		FormID:      "contato",
		PagePath:    "/contato",
		SenderName:  "Ana",
		SenderEmail: "ana@example.com",
		Message:     "Olá!",
	}
	if err := sendFormWebhook(ctx, srv.URL+"/ok", sub); err != nil {
		t.Fatalf("sendFormWebhook(/ok) returned error: %v", err)
	}
	if received["event"] != "form.submitted" || received["form_id"] != "contato" {
		t.Fatalf("unexpected webhook payload: %+v", received)
	}
	if err := sendFormWebhook(ctx, srv.URL+"/fail", sub); err == nil {
		t.Fatalf("sendFormWebhook(/fail) expected error on HTTP 502")
	}
}

func TestBuildFormSMTPMessageEncodesSubjectRFC2047(t *testing.T) {
	msg := buildFormSMTPMessage("noreply@example.com", "admin@example.com", builder.FormSubmission{
		FormID:      "contato",
		PagePath:    "/contato",
		SenderName:  "João",
		SenderEmail: "joao@example.com",
		Message:     "Olá!",
	})
	var subjectLine string
	for _, line := range strings.Split(msg, "\r\n") {
		if strings.HasPrefix(line, "Subject: ") {
			subjectLine = strings.TrimPrefix(line, "Subject: ")
			break
		}
	}
	if subjectLine == "" {
		t.Fatalf("SMTP message missing Subject header: %q", msg)
	}
	for i := 0; i < len(subjectLine); i++ {
		if subjectLine[i] > 127 {
			t.Fatalf("SMTP Subject header contains raw non-ASCII byte: %q", subjectLine)
		}
	}
	if !strings.Contains(subjectLine, "=?utf-8?q?") {
		t.Fatalf("SMTP Subject header is not RFC 2047 Q-encoded: %q", subjectLine)
	}
	decoded, err := (&mime.WordDecoder{}).DecodeHeader(subjectLine)
	if err != nil {
		t.Fatalf("DecodeHeader(%q) error = %v", subjectLine, err)
	}
	if decoded != "Novo envio no formulário contato" {
		t.Fatalf("decoded Subject = %q, want %q", decoded, "Novo envio no formulário contato")
	}
}

func TestSaveSiteSettingsPreservesSMTPWithoutWebhookField(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	admin, err := auth.CreateInitialAdmin(ctx, db, "smtp_admin", "a-very-secure-password")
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

	settingsPage := getWithCookies(h, "/admin/settings", sessionCookie)
	csrfCookie := cookieNamed(t, settingsPage, csrfCookieName)
	csrf := csrfFromBody(t, settingsPage.Body.String())

	// Omit form_webhook_url, but submit smtp_host and form_notify_email
	saveResp := postForm(h, "/admin/settings/save", url.Values{
		"csrf_token":        {csrf},
		"site_title":        {"Meu Site"},
		"home_intro_title":  {"Bem-vindo"},
		"home_posts_title":  {"Publicações recentes"},
		"show_on_front":     {siteconfig.FrontPosts},
		"form_notify_email": {"alerts@example.com"},
		"smtp_host":         {"smtp.example.com"},
		"smtp_port":         {"587"},
	}, sessionCookie, csrfCookie)
	if saveResp.Code != http.StatusSeeOther || !strings.Contains(saveResp.Header().Get("Location"), "saved=1") {
		t.Fatalf("POST /admin/settings/save = %d (%s)", saveResp.Code, saveResp.Header().Get("Location"))
	}

	loaded, err := siteconfig.Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.SMTPHost != "smtp.example.com" || loaded.FormNotifyEmail != "alerts@example.com" || loaded.SMTPPort != "587" {
		t.Fatalf("SMTP settings were discarded when form_webhook_url was omitted: %+v", loaded)
	}
}
