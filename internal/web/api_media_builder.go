package web

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/Luw17/go-content-go/internal/builder"
	"github.com/Luw17/go-content-go/internal/media"
)

type apiMediaItem struct {
	ID            int64  `json:"id"`
	Filename      string `json:"filename"`
	URL           string `json:"url"`
	ThumbnailURL  string `json:"thumbnail_url,omitempty"`
	FileType      string `json:"file_type"`
	FileSize      int64  `json:"file_size"`
	AltText       string `json:"alt_text,omitempty"`
	Description   string `json:"description,omitempty"`
	FolderID      int64  `json:"folder_id,omitempty"`
	UploadedAt    string `json:"uploaded_at"`
}

type apiMediaJSONUploadRequest struct {
	Filename      string `json:"filename"`
	ContentBase64 string `json:"content_base64"`
	AltText       string `json:"alt_text"`
	Description   string `json:"description"`
	FolderID      int64  `json:"folder_id"`
}

type apiBuilderLayoutWriteRequest struct {
	Name        string          `json:"name"`
	Slug        string          `json:"slug"`
	Description string          `json:"description"`
	IsHomepage  bool            `json:"is_homepage"`
	Blocks      []builder.Block `json:"blocks"`
}

type apiBuilderLayoutUpdateRequest struct {
	Name        *string         `json:"name"`
	Slug        *string         `json:"slug"`
	Description *string         `json:"description"`
	IsHomepage  *bool           `json:"is_homepage"`
	Blocks      []builder.Block `json:"blocks"`
}

type apiBuilderLayoutResponse struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	Slug        string          `json:"slug"`
	Description string          `json:"description,omitempty"`
	IsHomepage  bool            `json:"is_homepage"`
	Blocks      []builder.Block `json:"blocks"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
}

func apiMediaFrom(item media.Item) apiMediaItem {
	return apiMediaItem{
		ID:           item.ID,
		Filename:     item.Filename,
		URL:          item.Filepath,
		ThumbnailURL: item.ThumbnailPath,
		FileType:     item.FileType,
		FileSize:     item.FileSize,
		AltText:      item.AltText,
		Description:  item.Description,
		FolderID:     item.FolderID,
		UploadedAt:   item.UploadedAt,
	}
}

func apiBuilderLayoutFrom(layout builder.Layout) apiBuilderLayoutResponse {
	blocks := layout.Blocks
	if blocks == nil {
		blocks = []builder.Block{}
	}
	return apiBuilderLayoutResponse{
		ID:          layout.ID,
		Name:        layout.Name,
		Slug:        layout.Slug,
		Description: layout.Description,
		IsHomepage:  layout.IsHomepage,
		Blocks:      blocks,
		CreatedAt:   layout.CreatedAt,
		UpdatedAt:   layout.UpdatedAt,
	}
}

func (h *handler) apiListMedia(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAPIKey(w, r); !ok {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	items, total, err := h.media.ListFilteredPage(r.Context(), query, page, perPage)
	if err != nil {
		slog.Error("API list media", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to list media")
		return
	}
	out := make([]apiMediaItem, 0, len(items))
	for _, item := range items {
		out = append(out, apiMediaFrom(item))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusOK, map[string]any{
		"items":    out,
		"total":    total,
		"page":     page,
		"per_page": perPage,
	})
}

func (h *handler) apiUploadMedia(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAPIKey(w, r); !ok {
		return
	}
	contentType := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	var (
		item media.Item
		err  error
	)
	if strings.HasPrefix(contentType, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, h.media.MaxSize()+(64<<10))
		if err := r.ParseMultipartForm(multipartMemoryLimit); err != nil {
			if isRequestTooLarge(err) {
				writeAPIError(w, http.StatusRequestEntityTooLarge, "too_large", "uploaded file exceeds maximum size")
				return
			}
			writeAPIError(w, http.StatusBadRequest, "invalid_multipart", "failed to parse multipart form")
			return
		}
		if r.MultipartForm != nil {
			defer removeMultipartTempFiles(r)
		}
		file, header, fileErr := r.FormFile("file")
		if fileErr != nil {
			writeAPIError(w, http.StatusBadRequest, "missing_file", "multipart field 'file' is required")
			return
		}
		defer file.Close()
		folderID, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue("folder_id")), 10, 64)
		item, err = h.media.Save(
			r.Context(),
			header.Filename,
			strings.TrimSpace(r.FormValue("alt_text")),
			strings.TrimSpace(r.FormValue("description")),
			folderID,
			file,
		)
	} else {
		maxJSONBody := h.media.MaxSize()*4/3 + (1 << 20)
		r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
		var req apiMediaJSONUploadRequest
		if decErr := json.NewDecoder(r.Body).Decode(&req); decErr != nil {
			if isRequestTooLarge(decErr) {
				writeAPIError(w, http.StatusRequestEntityTooLarge, "too_large", "request body exceeds maximum size")
				return
			}
			writeAPIError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON or multipart/form-data")
			return
		}
		if strings.TrimSpace(req.Filename) == "" || strings.TrimSpace(req.ContentBase64) == "" {
			writeAPIError(w, http.StatusBadRequest, "invalid_input", "filename and content_base64 are required")
			return
		}
		decoded, b64Err := decodeAPIBase64(req.ContentBase64)
		if b64Err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_base64", "content_base64 must be valid base64")
			return
		}
		item, err = h.media.Save(
			r.Context(),
			req.Filename,
			strings.TrimSpace(req.AltText),
			strings.TrimSpace(req.Description),
			req.FolderID,
			bytes.NewReader(decoded),
		)
	}

	if errors.Is(err, media.ErrTooLarge) {
		writeAPIError(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
		return
	}
	if errors.Is(err, media.ErrInvalidFile) {
		writeAPIError(w, http.StatusBadRequest, "invalid_file", err.Error())
		return
	}
	if err != nil {
		slog.Error("API upload media", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to save media file")
		return
	}
	h.cache.Clear()
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusCreated, apiMediaFrom(item))
}

func (h *handler) apiDeleteMedia(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAPIKey(w, r); !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_id", "media ID must be a positive integer")
		return
	}
	err = h.media.Delete(r.Context(), id)
	if errors.Is(err, media.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", "media item was not found")
		return
	}
	if err != nil {
		slog.Error("API delete media", "id", id, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to delete media")
		return
	}
	h.cache.Clear()
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (h *handler) apiListBuilderLayouts(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAPIKey(w, r); !ok {
		return
	}
	layouts, err := h.builder.ListLayouts(r.Context())
	if err != nil {
		slog.Error("API list builder layouts", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to list builder layouts")
		return
	}
	out := make([]apiBuilderLayoutResponse, 0, len(layouts))
	for _, l := range layouts {
		out = append(out, apiBuilderLayoutFrom(l))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusOK, map[string]any{"layouts": out})
}

func (h *handler) apiGetBuilderLayout(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAPIKey(w, r); !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_id", "layout ID must be a positive integer")
		return
	}
	layout, err := h.builder.GetLayout(r.Context(), id)
	if errors.Is(err, builder.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", "builder layout was not found")
		return
	}
	if err != nil {
		slog.Error("API get builder layout", "id", id, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to load builder layout")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusOK, apiBuilderLayoutFrom(layout))
}

func (h *handler) apiCreateBuilderLayout(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAPIKey(w, r); !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAPIWriteBodyBytes)
	var req apiBuilderLayoutWriteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}
	layout, err := h.builder.SaveLayout(r.Context(), builder.LayoutInput{
		Name:        req.Name,
		Slug:        req.Slug,
		Description: req.Description,
		Blocks:      req.Blocks,
		IsHomepage:  req.IsHomepage,
	})
	if errors.Is(err, builder.ErrInvalidInput) {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if errors.Is(err, builder.ErrSlugTaken) {
		writeAPIError(w, http.StatusConflict, "slug_taken", err.Error())
		return
	}
	if err != nil {
		slog.Error("API create builder layout", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to create builder layout")
		return
	}
	h.cache.Clear()
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusCreated, apiBuilderLayoutFrom(layout))
}

func (h *handler) apiUpdateBuilderLayout(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAPIKey(w, r); !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_id", "layout ID must be a positive integer")
		return
	}
	existing, err := h.builder.GetLayout(r.Context(), id)
	if errors.Is(err, builder.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", "builder layout was not found")
		return
	}
	if err != nil {
		slog.Error("API load builder layout for update", "id", id, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to load builder layout")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAPIWriteBodyBytes)
	var req apiBuilderLayoutUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_json", "request body must be valid JSON")
		return
	}
	name := existing.Name
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		name = *req.Name
	}
	slug := existing.Slug
	if req.Slug != nil && strings.TrimSpace(*req.Slug) != "" {
		slug = *req.Slug
	}
	description := existing.Description
	if req.Description != nil {
		description = *req.Description
	}
	isHomepage := existing.IsHomepage
	if req.IsHomepage != nil {
		isHomepage = *req.IsHomepage
	}
	blocks := req.Blocks
	if blocks == nil {
		blocks = existing.Blocks
	}
	layout, err := h.builder.SaveLayout(r.Context(), builder.LayoutInput{
		ID:          id,
		Name:        name,
		Slug:        slug,
		Description: description,
		Blocks:      blocks,
		IsHomepage:  isHomepage,
	})
	if errors.Is(err, builder.ErrInvalidInput) {
		writeAPIError(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if errors.Is(err, builder.ErrSlugTaken) {
		writeAPIError(w, http.StatusConflict, "slug_taken", err.Error())
		return
	}
	if err != nil {
		slog.Error("API update builder layout", "id", id, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to update builder layout")
		return
	}
	h.cache.Clear()
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusOK, apiBuilderLayoutFrom(layout))
}

func (h *handler) apiDeleteBuilderLayout(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAPIKey(w, r); !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_id", "layout ID must be a positive integer")
		return
	}
	err = h.builder.DeleteLayout(r.Context(), id)
	if errors.Is(err, builder.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", "builder layout was not found")
		return
	}
	if err != nil {
		slog.Error("API delete builder layout", "id", id, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to delete builder layout")
		return
	}
	h.cache.Clear()
	w.Header().Set("Cache-Control", "no-store")
	writeJSONUncached(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func decodeAPIBase64(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if idx := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && idx != -1 {
		raw = raw[idx+1:]
	}
	if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil {
		return decoded, nil
	}
	return base64.RawStdEncoding.DecodeString(raw)
}
