package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/content"
	"github.com/Luw17/go-content-go/internal/database"
	"github.com/Luw17/go-content-go/internal/webhooks"
)

func TestDispatchScheduledWebhooks(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	admin, err := auth.CreateInitialAdmin(ctx, db, "admin", "strong-password-123")
	if err != nil {
		t.Fatal(err)
	}

	prevAllow := webhooks.AllowPrivateTargetsForTest
	webhooks.AllowPrivateTargetsForTest = true
	defer func() { webhooks.AllowPrivateTargetsForTest = prevAllow }()

	var mu sync.Mutex
	var events []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		events = append(events, r.Header.Get("X-GCG-Event"))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if _, err := webhooks.Create(ctx, db, "Scheduled Hook", srv.URL, "sec", "post.published,page.published"); err != nil {
		t.Fatal(err)
	}

	past := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	if _, err := content.Save(ctx, db, content.Input{
		Type: content.TypePost, Title: "Sched Post", Content: "Hi", Status: content.StatusDraft, ScheduledAt: past,
	}, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := content.Save(ctx, db, content.Input{
		Type: content.TypePage, Title: "Sched Page", Content: "Hi", Status: content.StatusDraft, ScheduledAt: past,
	}, admin.ID); err != nil {
		t.Fatal(err)
	}

	items, err := content.PublishDueScheduledItems(ctx, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dispatchScheduledWebhooks(ctx, db, items)

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 || events[0] != webhooks.EventPostPublished || events[1] != webhooks.EventPagePublished {
		t.Fatalf("dispatched events = %v, want [post.published page.published]", events)
	}
}
