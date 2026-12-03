package mcp

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/content"
	"github.com/Luw17/go-content-go/internal/navigation"
	"github.com/Luw17/go-content-go/internal/siteconfig"
	"github.com/Luw17/go-content-go/internal/webhooks"
)

const ProtocolVersion = "2024-11-05"

type Server struct {
	db      *sql.DB
	menus   *navigation.Store
	version string
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type resourceReadParams struct {
	URI string `json:"uri"`
}

func NewServer(db *sql.DB, version string) (*Server, error) {
	if db == nil {
		return nil, errors.New("database must not be nil")
	}
	menus, err := navigation.NewStore(db)
	if err != nil {
		return nil, fmt.Errorf("init navigation store: %w", err)
	}
	if strings.TrimSpace(version) == "" {
		version = "3.0.0"
	}
	return &Server{
		db:      db,
		menus:   menus,
		version: version,
	}, nil
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 requests from in and writes responses to out.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(out)

	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error"},
			})
			continue
		}
		resp, shouldRespond := s.handleRequest(ctx, req)
		if !shouldRespond {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return fmt.Errorf("write MCP response: %w", err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read MCP input: %w", err)
	}
	return nil
}

func (s *Server) handleRequest(ctx context.Context, req rpcRequest) (rpcResponse, bool) {
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	switch req.Method {
	case "initialize":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": ProtocolVersion,
				"capabilities": map[string]any{
					"tools":     map[string]any{},
					"resources": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "go-content-go",
					"version": s.version,
				},
			},
		}, true
	case "notifications/initialized", "notifications/cancelled":
		return rpcResponse{}, false
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, !isNotification
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": s.toolSpecs()},
		}, true
	case "tools/call":
		var params toolCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid tool call parameters"},
			}, true
		}
		result, isErr := s.callTool(ctx, params.Name, params.Arguments)
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": result},
				},
				"isError": isErr,
			},
		}, true
	case "resources/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"resources": []map[string]any{
					{
						"uri":         "gcg://site/info",
						"name":        "Site Settings & Identity",
						"description": "Current Go Content Go! site settings and SEO defaults as JSON",
						"mimeType":    "application/json",
					},
					{
						"uri":         "gcg://site/llms.txt",
						"name":        "Site LLMs Index",
						"description": "Structured Markdown index of published pages and posts",
						"mimeType":    "text/markdown",
					},
				},
			},
		}, true
	case "resources/read":
		var params resourceReadParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid resource read parameters"},
			}, true
		}
		text, mimeType, err := s.readResource(ctx, params.URI)
		if err != nil {
			return rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: err.Error()},
			}, true
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"contents": []map[string]any{
					{"uri": params.URI, "mimeType": mimeType, "text": text},
				},
			},
		}, true
	default:
		if isNotification {
			return rpcResponse{}, false
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}, true
	}
}

func (s *Server) toolSpecs() []toolSpec {
	return []toolSpec{
		{
			Name:        "list_content",
			Description: "List posts or pages from Go Content Go! with optional search and status filters.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"type":   map[string]any{"type": "string", "enum": []string{"post", "page"}, "default": "post"},
					"status": map[string]any{"type": "string", "enum": []string{"", "draft", "published", "scheduled"}},
					"search": map[string]any{"type": "string"},
					"page":   map[string]any{"type": "integer", "minimum": 1, "default": 1},
					"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 20},
				},
			},
		},
		{
			Name:        "get_content",
			Description: "Get a single post or page by ID or slug.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":   map[string]any{"type": "integer"},
					"slug": map[string]any{"type": "string"},
					"type": map[string]any{"type": "string", "enum": []string{"post", "page"}, "default": "post"},
				},
			},
		},
		{
			Name:        "create_content",
			Description: "Create a new post or page in Go Content Go!.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"title"},
				"properties": map[string]any{
					"type":            map[string]any{"type": "string", "enum": []string{"post", "page"}, "default": "post"},
					"title":           map[string]any{"type": "string"},
					"slug":            map[string]any{"type": "string"},
					"content":         map[string]any{"type": "string", "description": "Markdown content"},
					"status":          map[string]any{"type": "string", "enum": []string{"draft", "published", "scheduled"}, "default": "draft"},
					"tags":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"category_ids":    map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
					"seo_title":       map[string]any{"type": "string"},
					"seo_description": map[string]any{"type": "string"},
					"noindex":         map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "update_content",
			Description: "Update an existing post or page by ID.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id":              map[string]any{"type": "integer"},
					"type":            map[string]any{"type": "string", "enum": []string{"post", "page"}, "default": "post"},
					"title":           map[string]any{"type": "string"},
					"slug":            map[string]any{"type": "string"},
					"content":         map[string]any{"type": "string"},
					"status":          map[string]any{"type": "string", "enum": []string{"draft", "published", "scheduled"}},
					"tags":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"category_ids":    map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
					"seo_title":       map[string]any{"type": "string"},
					"seo_description": map[string]any{"type": "string"},
					"noindex":         map[string]any{"type": "boolean"},
				},
			},
		},
		{
			Name:        "delete_content",
			Description: "Move a post or page to trash, or permanently delete it when permanent=true.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id":        map[string]any{"type": "integer"},
					"type":      map[string]any{"type": "string", "enum": []string{"post", "page"}, "default": "post"},
					"permanent": map[string]any{"type": "boolean", "default": false},
				},
			},
		},
		{
			Name:        "list_categories",
			Description: "List all content categories.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "create_category",
			Description: "Create a new category.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"name"},
				"properties": map[string]any{
					"name":       map[string]any{"type": "string"},
					"parent_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
				},
			},
		},
		{
			Name:        "list_menus",
			Description: "List configured navigation menus and their items.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "get_site_settings",
			Description: "Read global site identity and SEO settings.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "list_webhooks",
			Description: "List configured content webhooks and their last delivery status.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
	}
}

func (s *Server) defaultAuthorID(ctx context.Context) int64 {
	users, err := auth.Users(ctx, s.db)
	if err == nil {
		for _, u := range users {
			if u.Role == "admin" && u.Active {
				return u.ID
			}
		}
		if len(users) > 0 {
			return users[0].ID
		}
	}
	return 1
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) (string, bool) {
	switch name {
	case "list_content":
		var args struct {
			Type   string `json:"type"`
			Status string `json:"status"`
			Search string `json:"search"`
			Page   int    `json:"page"`
			Limit  int    `json:"limit"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		if args.Type == "" {
			args.Type = content.TypePost
		}
		if args.Page < 1 {
			args.Page = 1
		}
		if args.Limit < 1 || args.Limit > 100 {
			args.Limit = 20
		}
		items, total, err := content.ListFiltered(ctx, s.db, content.AdminFilter{
			ContentType: args.Type,
			Query:       args.Search,
			Status:      args.Status,
			Page:        args.Page,
			PerPage:     args.Limit,
		})
		if err != nil {
			return err.Error(), true
		}
		return mustJSON(map[string]any{"items": items, "total": total, "page": args.Page, "limit": args.Limit}), false

	case "get_content":
		var args struct {
			ID   int64  `json:"id"`
			Slug string `json:"slug"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments", true
		}
		if args.Type == "" {
			args.Type = content.TypePost
		}
		var (
			item content.Item
			err  error
		)
		if args.ID > 0 {
			item, err = content.Get(ctx, s.db, args.ID, args.Type)
		} else if strings.TrimSpace(args.Slug) != "" {
			item, err = content.BySlugAndTypeAnyStatus(ctx, s.db, args.Slug, args.Type)
		} else {
			return "either id or slug is required", true
		}
		if err != nil {
			return err.Error(), true
		}
		return mustJSON(item), false

	case "create_content":
		var args struct {
			Type           string   `json:"type"`
			Title          string   `json:"title"`
			Slug           string   `json:"slug"`
			Content        string   `json:"content"`
			Status         string   `json:"status"`
			Tags           []string `json:"tags"`
			CategoryIDs    []int64  `json:"category_ids"`
			SEOTitle       string   `json:"seo_title"`
			SEODescription string   `json:"seo_description"`
			Noindex        bool     `json:"noindex"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments", true
		}
		if args.Type == "" {
			args.Type = content.TypePost
		}
		if args.Status == "" {
			args.Status = content.StatusDraft
		}
		item, err := content.Save(ctx, s.db, content.Input{
			Type:           args.Type,
			Title:          args.Title,
			Slug:           args.Slug,
			Content:        args.Content,
			Status:         args.Status,
			Tags:           strings.Join(args.Tags, ", "),
			CategoryIDs:    args.CategoryIDs,
			SEOTitle:       args.SEOTitle,
			SEODescription: args.SEODescription,
			Noindex:        args.Noindex,
		}, s.defaultAuthorID(ctx))
		if err != nil {
			return err.Error(), true
		}
		return mustJSON(item), false

	case "update_content":
		var args struct {
			ID             int64    `json:"id"`
			Type           string   `json:"type"`
			Title          string   `json:"title"`
			Slug           string   `json:"slug"`
			Content        string   `json:"content"`
			Status         string   `json:"status"`
			Tags           []string `json:"tags"`
			CategoryIDs    []int64  `json:"category_ids"`
			SEOTitle       string   `json:"seo_title"`
			SEODescription string   `json:"seo_description"`
			Noindex        *bool    `json:"noindex"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || args.ID <= 0 {
			return "valid id is required", true
		}
		if args.Type == "" {
			args.Type = content.TypePost
		}
		existing, err := content.Get(ctx, s.db, args.ID, args.Type)
		if err != nil {
			return err.Error(), true
		}
		if strings.TrimSpace(args.Title) == "" {
			args.Title = existing.Title
		}
		if strings.TrimSpace(args.Slug) == "" {
			args.Slug = existing.Slug
		}
		if args.Content == "" {
			args.Content = existing.Content
		}
		if strings.TrimSpace(args.Status) == "" {
			args.Status = existing.Status
		}
		tags := args.Tags
		if tags == nil {
			tags = existing.Tags
		}
		catIDs := args.CategoryIDs
		if catIDs == nil {
			for _, c := range existing.Categories {
				catIDs = append(catIDs, c.ID)
			}
		}
		noindex := existing.Noindex
		if args.Noindex != nil {
			noindex = *args.Noindex
		}
		seoTitle := args.SEOTitle
		if seoTitle == "" {
			seoTitle = existing.SEOTitle
		}
		seoDesc := args.SEODescription
		if seoDesc == "" {
			seoDesc = existing.SEODescription
		}
		updated, err := content.Save(ctx, s.db, content.Input{
			ID:             existing.ID,
			Type:           args.Type,
			Title:          args.Title,
			Slug:           args.Slug,
			Content:        args.Content,
			Status:         args.Status,
			Tags:           strings.Join(tags, ", "),
			CategoryIDs:    catIDs,
			SEOTitle:       seoTitle,
			SEODescription: seoDesc,
			Noindex:        noindex,
		}, s.defaultAuthorID(ctx))
		if err != nil {
			return err.Error(), true
		}
		return mustJSON(updated), false

	case "delete_content":
		var args struct {
			ID        int64  `json:"id"`
			Type      string `json:"type"`
			Permanent bool   `json:"permanent"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil || args.ID <= 0 {
			return "valid id is required", true
		}
		if args.Type == "" {
			args.Type = content.TypePost
		}
		if args.Permanent {
			if err := content.Trash(ctx, s.db, args.ID, args.Type); err != nil && !errors.Is(err, content.ErrNotFound) {
				return err.Error(), true
			}
			if err := content.Delete(ctx, s.db, args.ID, args.Type); err != nil {
				return err.Error(), true
			}
		} else {
			if err := content.Trash(ctx, s.db, args.ID, args.Type); err != nil {
				return err.Error(), true
			}
		}
		return mustJSON(map[string]any{"deleted": true, "id": args.ID, "permanent": args.Permanent}), false

	case "list_categories":
		cats, err := content.Categories(ctx, s.db)
		if err != nil {
			return err.Error(), true
		}
		return mustJSON(map[string]any{"categories": cats}), false

	case "create_category":
		var args struct {
			Name      string  `json:"name"`
			ParentIDs []int64 `json:"parent_ids"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return "invalid arguments", true
		}
		cat, err := content.SaveCategory(ctx, s.db, content.CategoryInput{
			Name:      args.Name,
			ParentIDs: args.ParentIDs,
		})
		if err != nil {
			return err.Error(), true
		}
		return mustJSON(cat), false

	case "list_menus":
		menus, err := s.menus.List(ctx)
		if err != nil {
			return err.Error(), true
		}
		out := make([]map[string]any, 0, len(menus))
		for _, m := range menus {
			items, _ := s.menus.Items(ctx, m.ID)
			out = append(out, map[string]any{"id": m.ID, "name": m.Name, "location": m.Location, "items": items})
		}
		return mustJSON(map[string]any{"menus": out}), false

	case "get_site_settings":
		settings, err := siteconfig.Load(ctx, s.db)
		if err != nil {
			return err.Error(), true
		}
		return mustJSON(settings), false

	case "list_webhooks":
		list, err := webhooks.List(ctx, s.db)
		if err != nil {
			return err.Error(), true
		}
		return mustJSON(map[string]any{"webhooks": list}), false

	default:
		return fmt.Sprintf("unknown tool: %s", name), true
	}
}

func (s *Server) readResource(ctx context.Context, uri string) (string, string, error) {
	switch uri {
	case "gcg://site/info":
		settings, err := siteconfig.Load(ctx, s.db)
		if err != nil {
			return "", "", err
		}
		return mustJSON(settings), "application/json", nil
	case "gcg://site/llms.txt":
		settings, err := siteconfig.Load(ctx, s.db)
		if err != nil {
			return "", "", err
		}
		items, err := content.PublishedIndexable(ctx, s.db)
		if err != nil {
			return "", "", err
		}
		baseURL := strings.TrimRight(settings.SiteURL, "/")
		if baseURL == "" {
			baseURL = "http://localhost:8080"
		}
		var b strings.Builder
		b.WriteString("# " + settings.Title + "\n\n")
		if settings.Tagline != "" {
			b.WriteString("> " + settings.Tagline + "\n\n")
		}
		for _, item := range items {
			b.WriteString("- [" + item.Title + "](" + baseURL + "/" + item.Slug + ")\n")
		}
		return b.String(), "text/markdown", nil
	default:
		return "", "", fmt.Errorf("unknown resource URI: %s", uri)
	}
}

func mustJSON(v any) string {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(raw)
}
