package webhooks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Luw17/go-content-go/internal/database"
)

func TestWebhookCRUDAndSignedDispatch(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "webhooks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var gotEvent, gotSig string
	var gotBody []byte
	var hits int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		hits++
		gotEvent = r.Header.Get("X-GCG-Event")
		gotSig = r.Header.Get("X-GCG-Signature")
		gotBody = body
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	prev := AllowPrivateTargetsForTest
	AllowPrivateTargetsForTest = true
	defer func() { AllowPrivateTargetsForTest = prev }()

	hook, err := Create(ctx, db, "Astro Rebuild", srv.URL, "super-secret-key", "post.published,post.updated")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if !hook.HasSecret || !hook.Active {
		t.Fatalf("unexpected created webhook: %+v", hook)
	}

	// Non-matching event should not trigger.
	Dispatch(ctx, db, EventPageDeleted, map[string]any{"id": 1})
	mu.Lock()
	if hits != 0 {
		t.Fatalf("hits after non-matching event = %d, want 0", hits)
	}
	mu.Unlock()

	// Matching event should trigger with valid HMAC-SHA256 signature.
	Dispatch(ctx, db, EventPostPublished, map[string]any{"id": 42, "slug": "hello-v3"})
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}
	if gotEvent != EventPostPublished {
		t.Errorf("X-GCG-Event = %q, want %q", gotEvent, EventPostPublished)
	}
	wantSig := SignPayload("super-secret-key", gotBody)
	if gotSig != wantSig {
		t.Errorf("X-GCG-Signature = %q, want %q", gotSig, wantSig)
	}
	var decoded map[string]any
	if err := json.Unmarshal(gotBody, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if decoded["event"] != EventPostPublished {
		t.Errorf("payload event = %v, want %q", decoded["event"], EventPostPublished)
	}

	// Verify delivery status was recorded.
	list, err := List(ctx, db)
	if err != nil || len(list) != 1 {
		t.Fatalf("List() = %v, %v", list, err)
	}
	if list[0].LastStatus != http.StatusAccepted || list[0].LastError != "" {
		t.Errorf("recorded delivery = status %d err %q, want 202 and empty err", list[0].LastStatus, list[0].LastError)
	}

	// Toggle off and verify it no longer matches.
	if err := Toggle(ctx, db, hook.ID); err != nil {
		t.Fatalf("Toggle() error = %v", err)
	}
	active, err := ActiveForEvent(ctx, db, EventPostPublished)
	if err != nil || len(active) != 0 {
		t.Fatalf("ActiveForEvent after toggle = %v, %v", active, err)
	}

	if err := Delete(ctx, db, hook.ID); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
}

func TestWebhookBlocksPrivateTargetByDefault(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "webhooks-ssrf.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	prev := AllowPrivateTargetsForTest
	AllowPrivateTargetsForTest = false
	defer func() { AllowPrivateTargetsForTest = prev }()

	// Create must reject loopback, localhost, metadata, and CGNAT targets immediately.
	for _, blocked := range []string{
		srv.URL,
		"http://localhost:8080/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/internal",
		"http://0.1.2.3/hook",
	} {
		if _, err := Create(ctx, db, "Blocked Target", blocked, "", "*"); err == nil {
			t.Fatalf("Create(%q) expected error, got nil", blocked)
		}
	}

	// Simulate an existing private target in DB (e.g. legacy row or DNS rebinding) and ensure Dispatch still blocks it.
	AllowPrivateTargetsForTest = true
	if _, err := Create(ctx, db, "Localhost Blocked", srv.URL, "", "*"); err != nil {
		t.Fatal(err)
	}
	AllowPrivateTargetsForTest = false
	Dispatch(ctx, db, EventPostPublished, map[string]any{"slug": "blocked"})
	list, err := List(ctx, db)
	if err != nil || len(list) != 1 {
		t.Fatalf("List() = %v, %v", list, err)
	}
	if list[0].LastError == "" {
		t.Fatal("expected SSRF error for loopback target, got empty LastError")
	}
}
