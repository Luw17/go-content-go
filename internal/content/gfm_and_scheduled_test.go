package content

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/database"
)

func TestRenderMarkdownGFMTables(t *testing.T) {
	src := "| Recurso | Status | Alinhado |\n| :--- | :---: | ---: |\n| GFM Tables | **OK** | 100 |\n| XSS | <script>alert(1)</script>safe | 0 |\n"
	html, err := RenderMarkdown(src)
	if err != nil {
		t.Fatalf("RenderMarkdown() error = %v", err)
	}
	for _, want := range []string{"<table>", "<thead>", "<tbody>", `<th align="left">Recurso</th>`, `<td align="center"><strong>OK</strong></td>`, "safe"} {
		if !strings.Contains(html, want) {
			t.Errorf("rendered HTML missing %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "style=") {
		t.Errorf("rendered HTML should not emit inline style attributes (CSP): %s", html)
	}
	if strings.Contains(html, "<script>") {
		t.Errorf("rendered HTML did not sanitize script tag inside table cell:\n%s", html)
	}
}

func TestPublishDueScheduledItemsReturnsPublishedMetadata(t *testing.T) {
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
	now := time.Now().UTC()
	past := now.Add(-2 * time.Minute).Format(time.RFC3339)
	future := now.Add(2 * time.Hour).Format(time.RFC3339)

	duePost, err := Save(ctx, db, Input{
		Type:        TypePost,
		Title:       "Scheduled Post",
		Content:     "Body",
		Status:      StatusDraft,
		ScheduledAt: past,
	}, admin.ID)
	if err != nil {
		t.Fatalf("Save duePost: %v", err)
	}
	duePage, err := Save(ctx, db, Input{
		Type:        TypePage,
		Title:       "Scheduled Page",
		Content:     "Body",
		Status:      StatusDraft,
		ScheduledAt: past,
	}, admin.ID)
	if err != nil {
		t.Fatalf("Save duePage: %v", err)
	}
	_, err = Save(ctx, db, Input{
		Type:        TypePost,
		Title:       "Future Post",
		Content:     "Body",
		Status:      StatusDraft,
		ScheduledAt: future,
	}, admin.ID)
	if err != nil {
		t.Fatalf("Save futurePost: %v", err)
	}

	items, err := PublishDueScheduledItems(ctx, db, now)
	if err != nil {
		t.Fatalf("PublishDueScheduledItems: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("len(items) = %d, want 2 (%+v)", len(items), items)
	}
	if items[0].ID != duePost.ID || items[0].Type != TypePost || items[0].Status != StatusPublished {
		t.Errorf("items[0] = %+v, want published duePost", items[0])
	}
	if items[1].ID != duePage.ID || items[1].Type != TypePage || items[1].Status != StatusPublished {
		t.Errorf("items[1] = %+v, want published duePage", items[1])
	}
}
