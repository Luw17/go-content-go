package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/database"
)

func TestMCPStdioLifecycleAndContentTools(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "mcp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.CreateInitialAdmin(ctx, db, "admin", "strong-password-123"); err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(db, "3.0.0")
	if err != nil {
		t.Fatal(err)
	}

	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_content","arguments":{"type":"post","title":"MCP Post","slug":"mcp-post","content":"Written by an AI agent.","status":"published","tags":["mcp","ai"]}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_content","arguments":{"type":"post"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"gcg://site/llms.txt"}}`,
	}

	var out bytes.Buffer
	if err := srv.ServeStdio(ctx, strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("ServeStdio() error = %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("got %d responses, want 5 (notification must not produce a response)\noutput:\n%s", len(lines), out.String())
	}

	// Verify initialize response.
	var initResp rpcResponse
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatal(err)
	}
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}

	// Verify created post appears in list_content and llms.txt resource.
	if !strings.Contains(lines[2], "MCP Post") {
		t.Errorf("create_content response missing MCP Post: %s", lines[2])
	}
	if !strings.Contains(lines[3], "mcp-post") {
		t.Errorf("list_content response missing mcp-post: %s", lines[3])
	}
	if !strings.Contains(lines[4], "MCP Post") {
		t.Errorf("resources/read gcg://site/llms.txt missing MCP Post: %s", lines[4])
	}
}
