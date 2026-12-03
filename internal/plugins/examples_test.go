package plugins

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOfficialReferencePluginsLoadAndExecute(t *testing.T) {
	ctx := context.Background()
	db := newPluginTestDB(t)
	examplesRoot := filepath.Join("..", "..", "examples", "plugins")

	manager, err := New(examplesRoot, 200*time.Millisecond)
	if err != nil {
		t.Fatalf("New(%q) error = %v", examplesRoot, err)
	}
	manifests, err := manager.List(ctx, db)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(manifests) < 3 {
		t.Fatalf("found %d example plugins, want at least 3", len(manifests))
	}

	for _, id := range []string{"reading-callout", "seo-jsonld-org", "meta-verification"} {
		if err := manager.SetActive(ctx, db, id, true); err != nil {
			t.Fatalf("SetActive(%q) error = %v", id, err)
		}
	}

	// Configure settings for each official plugin.
	if err := SetSetting(ctx, db, "reading-callout", "banner_text", "Assine a newsletter GCG!"); err != nil {
		t.Fatal(err)
	}
	if err := SetSetting(ctx, db, "seo-jsonld-org", "org_name", "Go Content Go"); err != nil {
		t.Fatal(err)
	}
	if err := SetSetting(ctx, db, "seo-jsonld-org", "org_url", "https://gcg.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := SetSetting(ctx, db, "meta-verification", "google_verification", "abc-123-verify"); err != nil {
		t.Fatal(err)
	}

	// Reload so manager has DB attached for settings.* API.
	if err := manager.Reload(ctx, db); err != nil {
		t.Fatal(err)
	}

	rendered, _ := manager.ApplyFilters(ctx, "content:after_render", "<p>Hello</p>").(string)
	if !strings.Contains(rendered, "Assine a newsletter GCG!") {
		t.Errorf("reading-callout output = %q", rendered)
	}

	jsonld, _ := manager.ApplyFilters(ctx, "head:inject_jsonld", "", map[string]any{"path": "/"}).(string)
	if !strings.Contains(jsonld, `"@type":"Organization"`) || !strings.Contains(jsonld, "Go Content Go") {
		t.Errorf("seo-jsonld-org output = %q", jsonld)
	}

	tags, _ := manager.ApplyFilters(ctx, "head:inject_tags", "", map[string]any{"path": "/"}).(string)
	if !strings.Contains(tags, "google-site-verification") || !strings.Contains(tags, "abc-123-verify") {
		t.Errorf("meta-verification output = %q", tags)
	}

	menus := manager.AdminMenus(ctx)
	if len(menus) != 3 {
		t.Errorf("AdminMenus count = %d, want 3", len(menus))
	}
}
