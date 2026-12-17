package webhooks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Luw17/go-content-go/internal/database"
)

func TestSendTestDeliversSignedTestEventAndRecordsStatus(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}

	prevAllow := AllowPrivateTargetsForTest
	AllowPrivateTargetsForTest = true
	defer func() { AllowPrivateTargetsForTest = prevAllow }()

	var gotEvent, gotSig string
	var gotBody []byte
	statusToReturn := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEvent = r.Header.Get("X-GCG-Event")
		gotSig = r.Header.Get("X-GCG-Signature")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(statusToReturn)
	}))
	defer srv.Close()

	hook, err := Create(ctx, db, "Prod Deploy", srv.URL, "top-secret", "post.published")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	status, err := SendTest(ctx, db, hook.ID)
	if err != nil {
		t.Fatalf("SendTest() error = %v", err)
	}
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if gotEvent != EventTest {
		t.Errorf("X-GCG-Event = %q, want %q", gotEvent, EventTest)
	}
	if wantSig := SignPayload("top-secret", gotBody); gotSig != wantSig {
		t.Errorf("X-GCG-Signature = %q, want %q", gotSig, wantSig)
	}
	var decoded map[string]any
	if err := json.Unmarshal(gotBody, &decoded); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if decoded["event"] != EventTest {
		t.Errorf("payload event = %v, want %q", decoded["event"], EventTest)
	}

	loaded, err := Get(ctx, db, hook.ID)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if loaded.LastStatus != http.StatusOK || loaded.LastError != "" || loaded.LastTriggeredAt == "" {
		t.Errorf("loaded status after success = (%d, %q, %q)", loaded.LastStatus, loaded.LastError, loaded.LastTriggeredAt)
	}

	// Failure case records HTTP status and error message.
	statusToReturn = http.StatusBadGateway
	status, err = SendTest(ctx, db, hook.ID)
	if err == nil || status != http.StatusBadGateway {
		t.Fatalf("SendTest() on 502 = (%d, %v), want (502, non-nil err)", status, err)
	}
	loaded, _ = Get(ctx, db, hook.ID)
	if loaded.LastStatus != http.StatusBadGateway || loaded.LastError == "" {
		t.Errorf("loaded status after 502 = (%d, %q)", loaded.LastStatus, loaded.LastError)
	}
}
