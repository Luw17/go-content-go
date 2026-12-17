package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"testing"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/database"
	"github.com/Luw17/go-content-go/internal/media"
)

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func callMCPTool(t *testing.T, srv *Server, name string, args map[string]any, authorID int64) (string, bool) {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rawResp, ok, err := srv.HandleMessage(context.Background(), payload, authorID)
	if err != nil || !ok {
		t.Fatalf("HandleMessage(%s) = ok=%v err=%v", name, ok, err)
	}
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rawResp, &resp); err != nil {
		t.Fatalf("unmarshal MCP response: %v (%s)", err, string(rawResp))
	}
	text := ""
	if len(resp.Result.Content) > 0 {
		text = resp.Result.Content[0].Text
	}
	return text, resp.Result.IsError
}

func TestMCPMediaAndBuilderTools(t *testing.T) {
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
	mediaStore, err := media.NewStore(db, t.TempDir(), media.DefaultMaxUploadSize)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(db, "3.1.0")
	if err != nil {
		t.Fatal(err)
	}
	srv.SetMediaStore(mediaStore)

	// 1. Upload media via MCP
	b64 := "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNGBytes(t))
	text, isErr := callMCPTool(t, srv, "upload_media", map[string]any{
		"filename":       "hero-banner.png",
		"content_base64": b64,
		"alt_text":       "Hero banner",
	}, admin.ID)
	if isErr {
		t.Fatalf("upload_media failed: %s", text)
	}
	var uploaded struct {
		ID       int64  `json:"ID"`
		Filepath string `json:"Filepath"`
	}
	if err := json.Unmarshal([]byte(text), &uploaded); err != nil || uploaded.ID <= 0 || uploaded.Filepath == "" {
		t.Fatalf("unexpected upload_media response: %s (err=%v)", text, err)
	}

	// 2. List media via MCP
	listText, isErr := callMCPTool(t, srv, "list_media", map[string]any{"search": "hero"}, admin.ID)
	if isErr {
		t.Fatalf("list_media failed: %s", listText)
	}
	var listed struct {
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal([]byte(listText), &listed); err != nil || listed.Total != 1 {
		t.Fatalf("list_media total = %d, want 1 (%s)", listed.Total, listText)
	}

	// 3. Save Page Builder layout via MCP
	layoutText, isErr := callMCPTool(t, srv, "save_builder_layout", map[string]any{
		"name":        "AI Landing Page",
		"slug":        "ai-landing",
		"description": "Created by MCP agent",
		"blocks": []map[string]any{
			{
				"id":              "hero-1",
				"type":            "hero",
				"heading":         "Welcome to GCG v3.1",
				"subheading":      "Built via MCP",
				"image_url":       uploaded.Filepath,
				"primary_cta_label": "Get Started",
				"primary_cta_url": "/docs",
			},
		},
	}, admin.ID)
	if isErr {
		t.Fatalf("save_builder_layout failed: %s", layoutText)
	}
	var savedLayout struct {
		ID   int64  `json:"ID"`
		Name string `json:"Name"`
	}
	if err := json.Unmarshal([]byte(layoutText), &savedLayout); err != nil || savedLayout.ID <= 0 {
		t.Fatalf("unexpected save_builder_layout response: %s", layoutText)
	}

	// 4. Get & list builder layouts
	getLayoutText, isErr := callMCPTool(t, srv, "get_builder_layout", map[string]any{"id": savedLayout.ID}, admin.ID)
	if isErr || !bytes.Contains([]byte(getLayoutText), []byte("Welcome to GCG v3.1")) {
		t.Fatalf("get_builder_layout failed: isErr=%v text=%s", isErr, getLayoutText)
	}
	listLayoutsText, isErr := callMCPTool(t, srv, "list_builder_layouts", map[string]any{}, admin.ID)
	if isErr || !bytes.Contains([]byte(listLayoutsText), []byte("AI Landing Page")) {
		t.Fatalf("list_builder_layouts failed: isErr=%v text=%s", isErr, listLayoutsText)
	}

	// 5. Create page linked to layout_id and featured_image
	pageText, isErr := callMCPTool(t, srv, "create_content", map[string]any{
		"type":           "page",
		"title":          "Landing",
		"status":         "published",
		"featured_image": uploaded.Filepath,
		"layout_id":      savedLayout.ID,
	}, admin.ID)
	if isErr {
		t.Fatalf("create_content with layout_id failed: %s", pageText)
	}
	var createdPage struct {
		LayoutID      int64  `json:"LayoutID"`
		FeaturedImage string `json:"FeaturedImage"`
	}
	if err := json.Unmarshal([]byte(pageText), &createdPage); err != nil || createdPage.LayoutID != savedLayout.ID || createdPage.FeaturedImage != uploaded.Filepath {
		t.Fatalf("created page = %+v, want layout_id=%d featured_image=%q", createdPage, savedLayout.ID, uploaded.Filepath)
	}

	// 6. Delete builder layout and media via MCP
	if delText, isErr := callMCPTool(t, srv, "delete_builder_layout", map[string]any{"id": savedLayout.ID}, admin.ID); isErr {
		t.Fatalf("delete_builder_layout failed: %s", delText)
	}
	if delText, isErr := callMCPTool(t, srv, "delete_media", map[string]any{"id": uploaded.ID}, admin.ID); isErr {
		t.Fatalf("delete_media failed: %s", delText)
	}
}
