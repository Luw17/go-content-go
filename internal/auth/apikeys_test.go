package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Luw17/go-content-go/internal/database"
)

func TestAPIKeyUsesGCGPrefixAndAcceptsLegacyGOCGPrefix(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	admin, err := CreateInitialAdmin(ctx, db, "admin", "strong-password-123")
	if err != nil {
		t.Fatal(err)
	}

	keyMeta, plaintext, err := CreateAPIKey(ctx, db, "New Key", admin.ID)
	if err != nil {
		t.Fatalf("CreateAPIKey() error = %v", err)
	}
	if !strings.HasPrefix(plaintext, "gcg_") || !strings.HasPrefix(keyMeta.KeyPrefix, "gcg_") {
		t.Fatalf("expected gcg_ prefix, got key=%q prefix=%q", plaintext, keyMeta.KeyPrefix)
	}
	uid, ok, err := ValidateAPIKeyWithUser(ctx, db, plaintext)
	if err != nil || !ok || uid != admin.ID {
		t.Fatalf("ValidateAPIKeyWithUser(new) = (%d, %v, %v), want (%d, true, nil)", uid, ok, err, admin.ID)
	}

	// Simulate a legacy gocg_ key stored before v3.1.
	legacyKey := "gocg_0123456789abcdef0123456789abcdef0123456789abcdef"
	sum := sha256.Sum256([]byte(legacyKey))
	_, err = db.ExecContext(ctx, `
		INSERT INTO api_keys (name, key_prefix, key_hash, created_by, created_at)
		VALUES (?, ?, ?, ?, ?)
	`, "Legacy Key", legacyKey[:12], hex.EncodeToString(sum[:]), admin.ID, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	uid, ok, err = ValidateAPIKeyWithUser(ctx, db, legacyKey)
	if err != nil || !ok || uid != admin.ID {
		t.Fatalf("ValidateAPIKeyWithUser(legacy gocg_) = (%d, %v, %v), want (%d, true, nil)", uid, ok, err, admin.ID)
	}
}
