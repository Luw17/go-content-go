package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Luw17/go-content-go/internal/auth"
)

func makeTinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 10, G: 120, B: 220, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAPIMediaAndBuilderLifecycleAndOpenAPI(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	handler, err := NewHandler(db, Options{UploadDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := auth.CreateInitialAdmin(ctx, db, "admin", "strong-password-123")
	if err != nil {
		t.Fatal(err)
	}
	_, apiKey, err := auth.CreateAPIKey(ctx, db, "CI Bot", admin.ID)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Unauthenticated access must fail with 401
	unauth := httptest.NewRecorder()
	handler.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/api/v1/media", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/media unauth = %d, want 401", unauth.Code)
	}

	// 2. Upload media via multipart/form-data
	var mpBuf bytes.Buffer
	mpWriter := multipart.NewWriter(&mpBuf)
	part, err := mpWriter.CreateFormFile("file", "photo.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(makeTinyPNG(t))
	_ = mpWriter.WriteField("alt_text", "Multipart photo")
	_ = mpWriter.Close()

	mpReq := httptest.NewRequest(http.MethodPost, "/api/v1/media", &mpBuf)
	mpReq.Header.Set("Content-Type", mpWriter.FormDataContentType())
	mpReq.Header.Set("X-API-Key", apiKey)
	mpRec := httptest.NewRecorder()
	handler.ServeHTTP(mpRec, mpReq)
	if mpRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/media multipart = %d, want 201 (%s)", mpRec.Code, mpRec.Body.String())
	}
	var mpMedia apiMediaItem
	if err := json.Unmarshal(mpRec.Body.Bytes(), &mpMedia); err != nil || mpMedia.ID <= 0 || mpMedia.AltText != "Multipart photo" {
		t.Fatalf("unexpected multipart media response: %s", mpRec.Body.String())
	}

	// 3. Upload media via JSON base64
	jsonBody, _ := json.Marshal(map[string]any{
		"filename":       "icon.png",
		"content_base64": base64.StdEncoding.EncodeToString(makeTinyPNG(t)),
		"alt_text":       "JSON icon",
	})
	jReq := httptest.NewRequest(http.MethodPost, "/api/v1/media", bytes.NewReader(jsonBody))
	jReq.Header.Set("Content-Type", "application/json")
	jReq.Header.Set("Authorization", "Bearer "+apiKey)
	jRec := httptest.NewRecorder()
	handler.ServeHTTP(jRec, jReq)
	if jRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/media JSON = %d, want 201 (%s)", jRec.Code, jRec.Body.String())
	}
	var jMedia apiMediaItem
	_ = json.Unmarshal(jRec.Body.Bytes(), &jMedia)

	// 4. List media
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/media", nil)
	listReq.Header.Set("X-API-Key", apiKey)
	listRec := httptest.NewRecorder()
	handler.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "Multipart photo") {
		t.Fatalf("GET /api/v1/media = %d (%s)", listRec.Code, listRec.Body.String())
	}

	// 5. Delete media
	delMediaReq := httptest.NewRequest(http.MethodDelete, "/api/v1/media/"+strconv.FormatInt(jMedia.ID, 10), nil)
	delMediaReq.Header.Set("X-API-Key", apiKey)
	delMediaRec := httptest.NewRecorder()
	handler.ServeHTTP(delMediaRec, delMediaReq)
	if delMediaRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/media/%d = %d (%s)", jMedia.ID, delMediaRec.Code, delMediaRec.Body.String())
	}

	// 6. Page Builder CRUD via REST API
	createLayoutBody := `{"name":"Product Launch","slug":"product-launch","blocks":[{"id":"hero-1","type":"hero","heading":"Launch Day"}]}`
	clReq := httptest.NewRequest(http.MethodPost, "/api/v1/builder/layouts", strings.NewReader(createLayoutBody))
	clReq.Header.Set("Content-Type", "application/json")
	clReq.Header.Set("X-API-Key", apiKey)
	clRec := httptest.NewRecorder()
	handler.ServeHTTP(clRec, clReq)
	if clRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/builder/layouts = %d (%s)", clRec.Code, clRec.Body.String())
	}
	var createdLayout apiBuilderLayoutResponse
	_ = json.Unmarshal(clRec.Body.Bytes(), &createdLayout)
	if createdLayout.ID <= 0 || len(createdLayout.Blocks) != 1 {
		t.Fatalf("unexpected created layout: %+v", createdLayout)
	}

	// Update layout
	updateLayoutBody := `{"name":"Product Launch v2","blocks":[{"id":"hero-1","type":"hero","heading":"Launch Day v2"}]}`
	ulReq := httptest.NewRequest(http.MethodPut, "/api/v1/builder/layouts/"+strconv.FormatInt(createdLayout.ID, 10), strings.NewReader(updateLayoutBody))
	ulReq.Header.Set("Content-Type", "application/json")
	ulReq.Header.Set("X-API-Key", apiKey)
	ulRec := httptest.NewRecorder()
	handler.ServeHTTP(ulRec, ulReq)
	if ulRec.Code != http.StatusOK || !strings.Contains(ulRec.Body.String(), "Launch Day v2") {
		t.Fatalf("PUT /api/v1/builder/layouts/%d = %d (%s)", createdLayout.ID, ulRec.Code, ulRec.Body.String())
	}

	// Get layout
	glReq := httptest.NewRequest(http.MethodGet, "/api/v1/builder/layouts/"+strconv.FormatInt(createdLayout.ID, 10), nil)
	glReq.Header.Set("X-API-Key", apiKey)
	glRec := httptest.NewRecorder()
	handler.ServeHTTP(glRec, glReq)
	if glRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/builder/layouts/%d = %d", createdLayout.ID, glRec.Code)
	}

	// Delete layout
	dlReq := httptest.NewRequest(http.MethodDelete, "/api/v1/builder/layouts/"+strconv.FormatInt(createdLayout.ID, 10), nil)
	dlReq.Header.Set("X-API-Key", apiKey)
	dlRec := httptest.NewRecorder()
	handler.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/builder/layouts/%d = %d", createdLayout.ID, dlRec.Code)
	}

	// 7. OpenAPI spec documents new media and builder routes
	specRec := httptest.NewRecorder()
	handler.ServeHTTP(specRec, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.json", nil))
	if specRec.Code != http.StatusOK || !strings.Contains(specRec.Body.String(), "/api/v1/media") || !strings.Contains(specRec.Body.String(), "/api/v1/builder/layouts") {
		t.Fatalf("OpenAPI spec missing new media/builder paths: %d", specRec.Code)
	}
}
