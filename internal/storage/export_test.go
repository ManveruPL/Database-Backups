package storage

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/crypto"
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

func TestImportLegacyV1BundleRetentionDefaults(t *testing.T) {
	ctx := context.Background()
	dst := openTestStore(t, ":memory:")

	legacyJSON := `{
		"profiles": [
			{
				"profile": {
					"name": "Legacy Keep 14",
					"enabled": true,
					"dbEngine": "mysql",
					"dbHost": "127.0.0.1",
					"dbPort": 3306,
					"dbName": "db14",
					"dbUser": "u14",
					"transferMode": "direct",
					"localDest": "/tmp/14",
					"gzipLevel": 3,
					"retentionCount": 14,
					"timeoutSeconds": 1800
				},
				"secrets": {"dbPassword": "pw1"}
			},
			{
				"profile": {
					"name": "Legacy Keep All",
					"enabled": true,
					"dbEngine": "mysql",
					"dbHost": "127.0.0.1",
					"dbPort": 3306,
					"dbName": "db0",
					"dbUser": "u0",
					"transferMode": "direct",
					"localDest": "/tmp/0",
					"gzipLevel": 3,
					"retentionCount": 0,
					"timeoutSeconds": 1800
				},
				"secrets": {"dbPassword": "pw2"}
			}
		]
	}`

	salt := make([]byte, crypto.SaltSize)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		t.Fatalf("rand salt: %v", err)
	}
	v, err := crypto.NewVaultFromPassphrase("legacy-pass", salt)
	if err != nil {
		t.Fatalf("NewVaultFromPassphrase: %v", err)
	}
	ct, err := v.Encrypt(legacyJSON)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	bundleBytes, err := json.Marshal(PortableBundle{
		Version:    1,
		KDF:        "argon2id",
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}

	res, err := dst.ImportProfiles(ctx, bundleBytes, "legacy-pass", false)
	if err != nil {
		t.Fatalf("ImportProfiles legacy: %v", err)
	}
	if res.Imported != 2 {
		t.Fatalf("expected 2 imported profiles, got %+v", res)
	}

	p14, err := dst.GetProfileByName(ctx, "Legacy Keep 14")
	if err != nil {
		t.Fatalf("GetProfile Legacy Keep 14: %v", err)
	}
	if !p14.AutoCleanup || p14.RetentionMode != models.RetentionModeCount || p14.RetentionCount != 14 || p14.RetentionDays != 30 || p14.RetentionMinKeep != 1 {
		t.Fatalf("unexpected imported p14: %+v", p14)
	}

	p0, err := dst.GetProfileByName(ctx, "Legacy Keep All")
	if err != nil {
		t.Fatalf("GetProfile Legacy Keep All: %v", err)
	}
	if p0.AutoCleanup || p0.RetentionMode != models.RetentionModeCount || p0.RetentionCount != 0 || p0.RetentionDays != 30 || p0.RetentionMinKeep != 1 {
		t.Fatalf("unexpected imported p0: %+v", p0)
	}
}
