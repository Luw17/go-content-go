package auth

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Luw17/go-content-go/internal/database"
)

func TestValidateAPIKeyRejectsInactiveAndDeletedUsers(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "apikeys-qa.db"))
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
	editor, err := CreateUser(ctx, db, "editor1", "strong-password-123", "editor")
	if err != nil {
		t.Fatal(err)
	}
	_, rawKey, err := CreateAPIKey(ctx, db, "Editor Key", editor.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Active user -> valid
	uid, valid, err := ValidateAPIKeyWithUser(ctx, db, rawKey)
	if err != nil || !valid || uid != editor.ID {
		t.Fatalf("active user ValidateAPIKeyWithUser = (%d, %v, %v), want (%d, true, nil)", uid, valid, err, editor.ID)
	}
	// Deactivated user -> invalid (no error)
	if err := SetUserActive(ctx, db, editor.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, valid, err := ValidateAPIKeyWithUser(ctx, db, rawKey); err != nil || valid {
		t.Fatalf("inactive user ValidateAPIKeyWithUser = (valid=%v, err=%v), want (false, nil)", valid, err)
	}
	// Deleted user (ON DELETE SET NULL on created_by) -> invalid (no 500/scan error)
	if _, err := db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, editor.ID); err != nil {
		t.Fatal(err)
	}
	if _, valid, err := ValidateAPIKeyWithUser(ctx, db, rawKey); err != nil || valid {
		t.Fatalf("orphaned API key ValidateAPIKeyWithUser = (valid=%v, err=%v), want (false, nil)", valid, err)
	}
	// Admin key still works
	_, adminKey, err := CreateAPIKey(ctx, db, "Admin Key", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if uid, valid, err := ValidateAPIKeyWithUser(ctx, db, adminKey); err != nil || !valid || uid != admin.ID {
		t.Fatalf("admin ValidateAPIKeyWithUser = (%d, %v, %v), want (%d, true, nil)", uid, valid, err, admin.ID)
	}
}
