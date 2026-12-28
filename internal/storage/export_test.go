package storage

import (
	"context"
	"strings"
	"testing"

	"github.com/ManveruPL/Database-Backups/internal/models"
)

func TestExportImportProfilesCrossStore(t *testing.T) {
	ctx := context.Background()
	src := openTestStore(t, ":memory:")
	dst := openTestStore(t, ":memory:") // distinct master key

	p := sampleProfile("Exported Site")
	p.CronExpr = "0 3 * * *"
	sec := models.ProfileSecrets{
		DBPassword:       "db-secret!'$",
		SSHPassword:      "ssh-secret",
		SSHKeyPassphrase: "key-secret",
	}
	if _, err := src.CreateProfile(ctx, &p, sec); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}

	bundle, err := src.ExportProfiles(ctx, "bundle-pass-123")
	if err != nil {
		t.Fatalf("ExportProfiles: %v", err)
	}
	if strings.Contains(string(bundle), sec.DBPassword) {
		t.Fatal("plaintext secret leaked in exported bundle")
	}

	// Wrong passphrase must fail.
	if _, err := dst.ImportProfiles(ctx, bundle, "wrong-pass", false); err == nil {
		t.Fatal("expected error for wrong passphrase")
	}

	// Initial import into fresh store succeeds and re-encrypts secrets.
	res, err := dst.ImportProfiles(ctx, bundle, "bundle-pass-123", false)
	if err != nil {
		t.Fatalf("ImportProfiles: %v", err)
	}
	if res.Imported != 1 || res.Updated != 0 || res.Skipped != 0 {
		t.Fatalf("unexpected import result: %+v", res)
	}

	imported, err := dst.GetProfileByName(ctx, "Exported Site")
	if err != nil {
		t.Fatalf("GetProfileByName: %v", err)
	}
	gotSec, err := dst.GetProfileSecrets(ctx, imported.ID)
	if err != nil {
		t.Fatalf("GetProfileSecrets: %v", err)
	}
	if gotSec != sec {
		t.Fatalf("secret mismatch after cross-store import: got %+v, want %+v", gotSec, sec)
	}

	// Re-import with overwrite=false skips.
	resSkip, err := dst.ImportProfiles(ctx, bundle, "bundle-pass-123", false)
	if err != nil || resSkip.Skipped != 1 {
		t.Fatalf("expected skip=1, got res=%+v err=%v", resSkip, err)
	}

	// Re-import with overwrite=true updates.
	resUpd, err := dst.ImportProfiles(ctx, bundle, "bundle-pass-123", true)
	if err != nil || resUpd.Updated != 1 {
		t.Fatalf("expected updated=1, got res=%+v err=%v", resUpd, err)
	}
}
