package web

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Luw17/go-content-go/internal/auth"
	"github.com/Luw17/go-content-go/internal/content"
	"github.com/Luw17/go-content-go/internal/siteconfig"
)

const maxAPIWriteBodyBytes = 2 << 20 // 2 MiB

type apiContentWriteRequest struct {
	Title          string   `json:"title"`
	Slug           string   `json:"slug"`
	Content        string   `json:"content"`
	Status         string   `json:"status"`
	FeaturedImage  string   `json:"featured_image"`
	LayoutID       int64    `json:"layout_id"`
	CategoryIDs    []int64  `json:"category_ids"`
	Tags           []string `json:"tags"`
	ScheduledAt    string   `json:"scheduled_at"`
	SEOTitle       string   `json:"seo_title"`
	SEODescription string   `json:"seo_description"`
	CanonicalURL   string   `json:"canonical_url"`
	OGTitle        string   `json:"og_title"`
	OGDescription  string   `json:"og_description"`
	OGImage        string   `json:"og_image"`
	TwitterCard    string   `json:"twitter_card"`
	SchemaType     string   `json:"schema_type"`
	Noindex        bool     `json:"noindex"`
}

type apiContentUpdateRequest struct {
	Title          *string  `json:"title"`
	Slug           *string  `json:"slug"`
	Content        *string  `json:"content"`
	Status         *string  `json:"status"`
	FeaturedImage  *string  `json:"featured_image"`
	LayoutID       *int64   `json:"layout_id"`
	CategoryIDs    []int64  `json:"category_ids"`
	Tags           []string `json:"tags"`
	ScheduledAt    *string  `json:"scheduled_at"`
	SEOTitle       *string  `json:"seo_title"`
	SEODescription *string  `json:"seo_description"`
	CanonicalURL   *string  `json:"canonical_url"`
	OGTitle        *string  `json:"og_title"`
	OGDescription  *string  `json:"og_description"`
	OGImage        *string  `json:"og_image"`
	TwitterCard    *string  `json:"twitter_card"`
	SchemaType     *string  `json:"schema_type"`
	Noindex        *bool    `json:"noindex"`
}

type apiCategoryWriteRequest struct {
	Name      string  `json:"name"`
	ParentID  int64   `json:"parent_id"`
	ParentIDs []int64 `json:"parent_ids"`
}

func (h *handler) requireAPIKey(w http.ResponseWriter, r *http.Request) (int64, bool) {
	rawKey := extractAPIKey(r)
	userID, valid, err := auth.ValidateAPIKeyWithUser(r.Context(), h.db, rawKey)
	if err != nil {
		slog.Error("validate API key", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to validate API key")
		return 0, false
	}
	if !valid {
		writeAPIError(w, http.StatusUnauthorized, "unauthorized", "valid API key required")
		return 0, false
	}
	return userID, true
}

func (h *handler) apiCreatePost(w http.ResponseWriter, r *http.Request) {
	h.apiCreateContent(w, r, content.TypePost)
}

func (h *handler) apiCreatePage(w http.ResponseWriter, r *http.Request) {
	h.apiCreateContent(w, r, content.TypePage)
}

func (h *handler) apiUpdatePost(w http.ResponseWriter, r *http.Request) {
	h.apiUpdateContent(w, r, content.TypePost)
}

func (h *handler) apiUpdatePage(w http.ResponseWriter, r *http.Request) {
	h.apiUpdateContent(w, r, content.TypePage)
}

func (h *handler) apiDeletePost(w http.ResponseWriter, r *http.Request) {
	h.apiDeleteContent(w, r, content.TypePost)
}

func (h *handler) apiDeletePage(w http.ResponseWriter, r *http.Request) {
	h.apiDeleteContent(w, r, content.TypePage)
}

func (h *handler) apiCreateContent(w http.ResponseWriter, r *http.Request, contentType string) {
	userID, ok := h.requireAPIKey(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAPIWriteBodyBytes)
	var req apiContentWriteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = content.StatusDraft
	}
	input := content.Input{
		Type:           contentType,
		Title:          req.Title,
		Slug:           req.Slug,
		Content:        req.Content,
		Status:         status,
		FeaturedImage:  req.FeaturedImage,
		LayoutID:       req.LayoutID,
		CategoryIDs:    req.CategoryIDs,
		Tags:           strings.Join(req.Tags, ", "),
		ScheduledAt:    req.ScheduledAt,
		SEOTitle:       req.SEOTitle,
		SEODescription: req.SEODescription,
		CanonicalURL:   req.CanonicalURL,
		OGTitle:        req.OGTitle,
		OGDescription:  req.OGDescription,
		OGImage:        req.OGImage,
		TwitterCard:    req.TwitterCard,
		SchemaType:     req.SchemaType,
		Noindex:        req.Noindex,
	}
	item, err := content.Save(r.Context(), h.db, input, userID)
	if errors.Is(err, content.ErrInvalidInput) {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if errors.Is(err, content.ErrSlugTaken) {
		writeAPIError(w, http.StatusConflict, "slug_taken", err.Error())
		return
	}
	if err != nil {
		slog.Error("API create content", "type", contentType, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to create content")
		return
	}
	h.cache.Clear()
	h.emitContentSaveWebhook(item, false, content.Item{})
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusCreated, apiContentFrom(item))
}

func (h *handler) apiUpdateContent(w http.ResponseWriter, r *http.Request, contentType string) {
	userID, ok := h.requireAPIKey(w, r)
	if !ok {
		return
	}
	existing, err := content.BySlugAndTypeAnyStatus(r.Context(), h.db, r.PathValue("slug"), contentType)
	if errors.Is(err, content.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", "content was not found")
		return
	}
	if err != nil {
		slog.Error("API load content for update", "type", contentType, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to load content")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAPIWriteBodyBytes)
	var req apiContentUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}
	title := existing.Title
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		title = *req.Title
	}
	slug := existing.Slug
	if req.Slug != nil && strings.TrimSpace(*req.Slug) != "" {
		slug = *req.Slug
	}
	status := existing.Status
	if req.Status != nil && strings.TrimSpace(*req.Status) != "" {
		status = strings.TrimSpace(*req.Status)
	}
	body := existing.Content
	if req.Content != nil {
		body = *req.Content
	}
	catIDs := req.CategoryIDs
	if catIDs == nil {
		for _, c := range existing.Categories {
			catIDs = append(catIDs, c.ID)
		}
	}
	tags := req.Tags
	if tags == nil {
		tags = existing.Tags
	}
	featuredImage := existing.FeaturedImage
	if req.FeaturedImage != nil {
		featuredImage = *req.FeaturedImage
	}
	layoutID := existing.LayoutID
	if req.LayoutID != nil {
		layoutID = *req.LayoutID
	}
	scheduledAt := existing.ScheduledAt
	if req.ScheduledAt != nil {
		scheduledAt = *req.ScheduledAt
	}
	seoTitle := existing.SEOTitle
	if req.SEOTitle != nil {
		seoTitle = *req.SEOTitle
	}
	seoDescription := existing.SEODescription
	if req.SEODescription != nil {
		seoDescription = *req.SEODescription
	}
	canonicalURL := existing.CanonicalURL
	if req.CanonicalURL != nil {
		canonicalURL = *req.CanonicalURL
	}
	ogTitle := existing.OGTitle
	if req.OGTitle != nil {
		ogTitle = *req.OGTitle
	}
	ogDescription := existing.OGDescription
	if req.OGDescription != nil {
		ogDescription = *req.OGDescription
	}
	ogImage := existing.OGImage
	if req.OGImage != nil {
		ogImage = *req.OGImage
	}
	twitterCard := existing.TwitterCard
	if req.TwitterCard != nil {
		twitterCard = *req.TwitterCard
	}
	schemaType := existing.SchemaType
	if req.SchemaType != nil {
		schemaType = *req.SchemaType
	}
	noindex := existing.Noindex
	if req.Noindex != nil {
		noindex = *req.Noindex
	}
	input := content.Input{
		ID:             existing.ID,
		Type:           contentType,
		Title:          title,
		Slug:           slug,
		Content:        body,
		Status:         status,
		FeaturedImage:  featuredImage,
		LayoutID:       layoutID,
		CategoryIDs:    catIDs,
		Tags:           strings.Join(tags, ", "),
		ScheduledAt:    scheduledAt,
		SEOTitle:       seoTitle,
		SEODescription: seoDescription,
		CanonicalURL:   canonicalURL,
		OGTitle:        ogTitle,
		OGDescription:  ogDescription,
		OGImage:        ogImage,
		TwitterCard:    twitterCard,
		SchemaType:     schemaType,
		Noindex:        noindex,
	}
	updated, err := content.Save(r.Context(), h.db, input, userID)
	if errors.Is(err, content.ErrInvalidInput) {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if errors.Is(err, content.ErrSlugTaken) {
		writeAPIError(w, http.StatusConflict, "slug_taken", err.Error())
		return
	}
	if err != nil {
		slog.Error("API update content", "type", contentType, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to update content")
		return
	}
	h.cache.Clear()
	h.emitContentSaveWebhook(updated, true, existing)
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusOK, apiContentFrom(updated))
}

func (h *handler) apiDeleteContent(w http.ResponseWriter, r *http.Request, contentType string) {
	if _, ok := h.requireAPIKey(w, r); !ok {
		return
	}
	existing, err := content.BySlugAndTypeAnyStatus(r.Context(), h.db, r.PathValue("slug"), contentType)
	if errors.Is(err, content.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", "content was not found")
		return
	}
	if err != nil {
		slog.Error("API load content for delete", "type", contentType, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to load content")
		return
	}
	permanent := r.URL.Query().Get("permanent") == "1" || r.URL.Query().Get("permanent") == "true"
	if permanent {
		if err = content.Trash(r.Context(), h.db, existing.ID, contentType); err != nil && !errors.Is(err, content.ErrNotFound) {
			slog.Error("API trash content before permanent delete", "type", contentType, "error", err)
			writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to delete content")
			return
		}
		err = content.Delete(r.Context(), h.db, existing.ID, contentType)
	} else {
		err = content.Trash(r.Context(), h.db, existing.ID, contentType)
	}
	if err != nil {
		slog.Error("API delete content", "type", contentType, "permanent", permanent, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to delete content")
		return
	}
	h.cache.Clear()
	h.emitContentEventWebhook(webhookEventFor(contentType, "deleted"), existing)
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusOK, map[string]any{
		"deleted":   true,
		"permanent": permanent,
		"id":        existing.ID,
		"slug":      existing.Slug,
		"type":      existing.Type,
	})
}

func (h *handler) apiCreateCategory(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAPIKey(w, r); !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAPIWriteBodyBytes)
	var req apiCategoryWriteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}
	parents := req.ParentIDs
	if len(parents) == 0 && req.ParentID > 0 {
		parents = []int64{req.ParentID}
	}
	cat, err := content.SaveCategory(r.Context(), h.db, content.CategoryInput{
		Name:      req.Name,
		ParentIDs: parents,
	})
	if errors.Is(err, content.ErrInvalidInput) {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if err != nil {
		slog.Error("API create category", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to create category")
		return
	}
	h.cache.Clear()
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusCreated, apiCategory{
		ID:       cat.ID,
		Name:     cat.Name,
		Slug:     cat.Slug,
		ParentID: cat.ParentID,
	})
}

func (h *handler) apiOpenAPISpec(w http.ResponseWriter, r *http.Request) {
	settings, _ := siteconfig.Load(r.Context(), h.db)
	baseURL := h.publicBaseURL(settings, r)
	title := settings.Title
	if title == "" {
		title = "Go Content Go!"
	}

	apiKeySecurity := []map[string]any{{"ApiKeyAuth": []string{}}, {"BearerAuth": []string{}}}
	paginationParams := []map[string]any{
		{"name": "page", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 1, "default": 1}},
		{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 10}},
	}
	slugParam := map[string]any{"name": "slug", "in": "path", "required": true, "schema": map[string]any{"type": "string"}}

	spec := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       title + " — Headless API",
			"version":     "4.0.0",
			"description": "REST Headless API for Go Content Go! (gcg). Public GET routes are cached; write routes and draft previews require an API key via X-API-Key or Authorization: Bearer.",
		},
		"servers": []map[string]any{
			{"url": baseURL},
		},
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"ApiKeyAuth": map[string]any{"type": "apiKey", "in": "header", "name": "X-API-Key"},
				"BearerAuth": map[string]any{"type": "http", "scheme": "bearer"},
			},
			"schemas": map[string]any{
				"Error": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"error": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"code":    map[string]any{"type": "string"},
								"message": map[string]any{"type": "string"},
							},
						},
					},
				},
				"Category": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":        map[string]any{"type": "integer"},
						"name":      map[string]any{"type": "string"},
						"slug":      map[string]any{"type": "string"},
						"parent_id": map[string]any{"type": "integer"},
					},
				},
				"Content": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":                   map[string]any{"type": "integer"},
						"type":                 map[string]any{"type": "string", "enum": []string{"post", "page"}},
						"title":                map[string]any{"type": "string"},
						"slug":                 map[string]any{"type": "string"},
						"content":              map[string]any{"type": "string"},
						"content_html":         map[string]any{"type": "string"},
						"summary":              map[string]any{"type": "string"},
						"status":               map[string]any{"type": "string", "enum": []string{"draft", "published"}},
						"scheduled_at":         map[string]any{"type": "string"},
						"featured_image":       map[string]any{"type": "string"},
						"author":               map[string]any{"type": "string"},
						"categories":           map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Category"}},
						"tags":                 map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"reading_time_minutes": map[string]any{"type": "integer"},
						"published_at":         map[string]any{"type": "string"},
						"updated_at":           map[string]any{"type": "string"},
					},
				},
				"ContentInput": map[string]any{
					"type":     "object",
					"required": []string{"title"},
					"properties": map[string]any{
						"title":           map[string]any{"type": "string"},
						"slug":            map[string]any{"type": "string"},
						"content":         map[string]any{"type": "string", "description": "Markdown source"},
						"status":          map[string]any{"type": "string", "enum": []string{"draft", "published"}},
						"scheduled_at":    map[string]any{"type": "string", "description": "Optional RFC3339 UTC timestamp to schedule a draft for automatic publishing"},
						"featured_image":  map[string]any{"type": "string"},
						"category_ids":    map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
						"tags":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"seo_title":       map[string]any{"type": "string"},
						"seo_description": map[string]any{"type": "string"},
						"noindex":         map[string]any{"type": "boolean"},
					},
				},
			},
		},
		"paths": map[string]any{
			"/api/v1/posts": map[string]any{
				"get": map[string]any{
					"summary": "List published posts",
					"parameters": append(paginationParams,
						map[string]any{"name": "category", "in": "query", "schema": map[string]any{"type": "string"}},
						map[string]any{"name": "tag", "in": "query", "schema": map[string]any{"type": "string"}},
					),
					"responses": map[string]any{"200": map[string]any{"description": "Paginated post list"}},
				},
				"post": map[string]any{
					"summary":  "Create a post",
					"security": apiKeySecurity,
					"requestBody": map[string]any{
						"required": true,
						"content":  map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/ContentInput"}}},
					},
					"responses": map[string]any{"201": map[string]any{"description": "Created post"}, "401": map[string]any{"description": "Unauthorized"}},
				},
			},
			"/api/v1/posts/{slug}": map[string]any{
				"get": map[string]any{
					"summary": "Get post by slug (use ?preview=1 with API key for drafts)",
					"parameters": []map[string]any{
						slugParam,
						{"name": "preview", "in": "query", "schema": map[string]any{"type": "boolean"}},
					},
					"responses": map[string]any{"200": map[string]any{"description": "Post detail"}, "404": map[string]any{"description": "Not found"}},
				},
				"put": map[string]any{
					"summary":    "Update post by slug",
					"security":   apiKeySecurity,
					"parameters": []map[string]any{slugParam},
					"requestBody": map[string]any{
						"required": true,
						"content":  map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/ContentInput"}}},
					},
					"responses": map[string]any{"200": map[string]any{"description": "Updated post"}},
				},
				"delete": map[string]any{
					"summary":  "Trash or permanently delete post by slug",
					"security": apiKeySecurity,
					"parameters": []map[string]any{
						slugParam,
						{"name": "permanent", "in": "query", "schema": map[string]any{"type": "boolean"}},
					},
					"responses": map[string]any{"200": map[string]any{"description": "Deletion confirmation"}},
				},
			},
			"/api/v1/pages": map[string]any{
				"get": map[string]any{
					"summary":    "List published pages",
					"parameters": paginationParams,
					"responses":  map[string]any{"200": map[string]any{"description": "Paginated page list"}},
				},
				"post": map[string]any{
					"summary":  "Create a page",
					"security": apiKeySecurity,
					"requestBody": map[string]any{
						"required": true,
						"content":  map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/ContentInput"}}},
					},
					"responses": map[string]any{"201": map[string]any{"description": "Created page"}},
				},
			},
			"/api/v1/pages/{slug}": map[string]any{
				"get": map[string]any{
					"summary":    "Get page by slug",
					"parameters": []map[string]any{slugParam},
					"responses":  map[string]any{"200": map[string]any{"description": "Page detail"}},
				},
				"put": map[string]any{
					"summary":    "Update page by slug",
					"security":   apiKeySecurity,
					"parameters": []map[string]any{slugParam},
					"responses":  map[string]any{"200": map[string]any{"description": "Updated page"}},
				},
				"delete": map[string]any{
					"summary":    "Trash or permanently delete page by slug",
					"security":   apiKeySecurity,
					"parameters": []map[string]any{slugParam},
					"responses":  map[string]any{"200": map[string]any{"description": "Deletion confirmation"}},
				},
			},
			"/api/v1/categories": map[string]any{
				"get": map[string]any{
					"summary":   "List categories",
					"responses": map[string]any{"200": map[string]any{"description": "Category list"}},
				},
				"post": map[string]any{
					"summary":   "Create a category",
					"security":  apiKeySecurity,
					"responses": map[string]any{"201": map[string]any{"description": "Created category"}},
				},
			},
			"/api/v1/search": map[string]any{
				"get": map[string]any{
					"summary": "Full-text search (SQLite FTS5) over published posts and pages",
					"parameters": append(paginationParams,
						map[string]any{"name": "q", "in": "query", "required": true, "schema": map[string]any{"type": "string"}},
					),
					"responses": map[string]any{"200": map[string]any{"description": "Search results"}},
				},
			},
			"/api/v1/menus/{location}": map[string]any{
				"get": map[string]any{
					"summary": "Get navigation menu by location (primary or footer)",
					"parameters": []map[string]any{
						{"name": "location", "in": "path", "required": true, "schema": map[string]any{"type": "string", "enum": []string{"primary", "footer"}}},
					},
					"responses": map[string]any{"200": map[string]any{"description": "Menu and items"}},
				},
			},
			"/api/v1/site": map[string]any{
				"get": map[string]any{
					"summary":   "Get public site metadata and SEO defaults",
					"responses": map[string]any{"200": map[string]any{"description": "Site info"}},
				},
			},
			"/api/v1/media": map[string]any{
				"get": map[string]any{
					"summary":   "List uploaded media items",
					"security":  apiKeySecurity,
					"responses": map[string]any{"200": map[string]any{"description": "Paginated media list"}, "401": map[string]any{"description": "Unauthorized"}},
				},
				"post": map[string]any{
					"summary":     "Upload a media file (multipart/form-data or JSON base64)",
					"security":    apiKeySecurity,
					"responses":   map[string]any{"201": map[string]any{"description": "Uploaded media item"}, "400": map[string]any{"description": "Invalid file"}, "401": map[string]any{"description": "Unauthorized"}},
				},
			},
			"/api/v1/media/{id}": map[string]any{
				"delete": map[string]any{
					"summary":    "Delete a media item by ID",
					"security":   apiKeySecurity,
					"parameters": []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "integer"}}},
					"responses":  map[string]any{"200": map[string]any{"description": "Deleted"}, "404": map[string]any{"description": "Not found"}},
				},
			},
			"/api/v1/builder/layouts": map[string]any{
				"get": map[string]any{
					"summary":   "List Visual Page Builder layouts",
					"security":  apiKeySecurity,
					"responses": map[string]any{"200": map[string]any{"description": "Builder layouts"}, "401": map[string]any{"description": "Unauthorized"}},
				},
				"post": map[string]any{
					"summary":   "Create a Visual Page Builder layout",
					"security":  apiKeySecurity,
					"responses": map[string]any{"201": map[string]any{"description": "Created layout"}, "400": map[string]any{"description": "Validation error"}},
				},
			},
			"/api/v1/builder/layouts/{id}": map[string]any{
				"get": map[string]any{
					"summary":    "Get a Visual Page Builder layout by ID",
					"security":   apiKeySecurity,
					"parameters": []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "integer"}}},
					"responses":  map[string]any{"200": map[string]any{"description": "Builder layout"}, "404": map[string]any{"description": "Not found"}},
				},
				"put": map[string]any{
					"summary":    "Update a Visual Page Builder layout by ID",
					"security":   apiKeySecurity,
					"parameters": []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "integer"}}},
					"responses":  map[string]any{"200": map[string]any{"description": "Updated layout"}, "404": map[string]any{"description": "Not found"}},
				},
				"delete": map[string]any{
					"summary":    "Delete a Visual Page Builder layout by ID",
					"security":   apiKeySecurity,
					"parameters": []map[string]any{{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "integer"}}},
					"responses":  map[string]any{"200": map[string]any{"description": "Deleted"}, "404": map[string]any{"description": "Not found"}},
				},
			},
			"/api/v1/openapi.json": map[string]any{
				"get": map[string]any{
					"summary":   "OpenAPI 3.1 specification document",
					"responses": map[string]any{"200": map[string]any{"description": "OpenAPI JSON"}},
				},
			},
		},
	}

	writeJSON(w, http.StatusOK, spec)
}

func (h *handler) apiDocs(w http.ResponseWriter, r *http.Request) {
	const page = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Go Content Go! — API v1 Reference</title>
<link rel="stylesheet" href="/static/api-docs.css">
</head>
<body>
<h1>Go Content Go! — API v1 Reference</h1>
<p>Machine-readable schema: <a href="/api/v1/openapi.json"><code>/api/v1/openapi.json</code></a> · AI Index: <a href="/llms.txt"><code>/llms.txt</code></a></p>
<p>Authenticate write operations and draft previews with <code>X-API-Key: gcg_...</code> or <code>Authorization: Bearer gcg_...</code>.</p>
<table>
<thead><tr><th>Method</th><th>Endpoint</th><th>Auth</th><th>Description</th></tr></thead>
<tbody>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/posts</code></td><td>Public</td><td>Paginated published posts (<code>?page=&amp;limit=&amp;category=&amp;tag=</code>)</td></tr>
<tr><td><span class="badge post">POST</span></td><td><code>/api/v1/posts</code></td><td>API Key</td><td>Create a post (triggers content webhooks)</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/posts/{slug}</code></td><td>Public / Preview</td><td>Get post by slug (<code>?preview=1</code> with API key)</td></tr>
<tr><td><span class="badge put">PUT</span></td><td><code>/api/v1/posts/{slug}</code></td><td>API Key</td><td>Update post by slug</td></tr>
<tr><td><span class="badge del">DELETE</span></td><td><code>/api/v1/posts/{slug}</code></td><td>API Key</td><td>Trash post (<code>?permanent=1</code> to permanently delete)</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/pages</code></td><td>Public</td><td>Paginated published pages</td></tr>
<tr><td><span class="badge post">POST</span></td><td><code>/api/v1/pages</code></td><td>API Key</td><td>Create a page</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/pages/{slug}</code></td><td>Public / Preview</td><td>Get page by slug</td></tr>
<tr><td><span class="badge put">PUT</span></td><td><code>/api/v1/pages/{slug}</code></td><td>API Key</td><td>Update page by slug</td></tr>
<tr><td><span class="badge del">DELETE</span></td><td><code>/api/v1/pages/{slug}</code></td><td>API Key</td><td>Trash or permanently delete page</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/categories</code></td><td>Public</td><td>List categories</td></tr>
<tr><td><span class="badge post">POST</span></td><td><code>/api/v1/categories</code></td><td>API Key</td><td>Create a category</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/media</code></td><td>API Key</td><td>List uploaded media items (<code>?q=&amp;page=&amp;per_page=</code>)</td></tr>
<tr><td><span class="badge post">POST</span></td><td><code>/api/v1/media</code></td><td>API Key</td><td>Upload media via <code>multipart/form-data</code> or JSON base64</td></tr>
<tr><td><span class="badge del">DELETE</span></td><td><code>/api/v1/media/{id}</code></td><td>API Key</td><td>Delete media item by ID</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/builder/layouts</code></td><td>API Key</td><td>List Visual Page Builder layouts</td></tr>
<tr><td><span class="badge post">POST</span></td><td><code>/api/v1/builder/layouts</code></td><td>API Key</td><td>Create a Page Builder layout</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/builder/layouts/{id}</code></td><td>API Key</td><td>Get Page Builder layout by ID</td></tr>
<tr><td><span class="badge put">PUT</span></td><td><code>/api/v1/builder/layouts/{id}</code></td><td>API Key</td><td>Update Page Builder layout by ID</td></tr>
<tr><td><span class="badge del">DELETE</span></td><td><code>/api/v1/builder/layouts/{id}</code></td><td>API Key</td><td>Delete Page Builder layout by ID</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/search?q=</code></td><td>Public</td><td>Full-text search (SQLite FTS5)</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/menus/{location}</code></td><td>Public</td><td>Get navigation menu (<code>primary</code> or <code>footer</code>)</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/site</code></td><td>Public</td><td>Site identity and SEO defaults</td></tr>
<tr><td><span class="badge get">GET</span></td><td><code>/api/v1/openapi.json</code></td><td>Public</td><td>OpenAPI 3.1 JSON specification</td></tr>
</tbody>
</table>
</body>
</html>`
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(page))
	}
}

func (h *handler) mcpHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST, OPTIONS")
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "MCP HTTP endpoint accepts POST JSON-RPC 2.0 requests")
		return
	}
	userID, ok := h.requireAPIKey(w, r)
	if !ok {
		return
	}
	mcpBodyLimit := int64(maxAPIWriteBodyBytes)
	if h.media != nil {
		if mediaLimit := h.media.MaxSize()*4/3 + (1 << 20); mediaLimit > mcpBodyLimit {
			mcpBodyLimit = mediaLimit
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, mcpBodyLimit)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body", "failed to read request body")
		return
	}
	respBytes, shouldRespond, err := h.mcpServer.HandleMessage(r.Context(), body, userID)
	if err != nil {
		slog.Error("handle HTTP MCP message", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to process MCP request")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !shouldRespond {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(respBytes)
}
