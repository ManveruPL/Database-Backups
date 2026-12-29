package storage

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/models"
)

const bundleVersion = 1

// PortableBundle is an Argon2id + AES-256-GCM encrypted backup of all profiles and secrets.
type PortableBundle struct {
	Version    int    `json:"version"`
	KDF        string `json:"kdf"`
	Salt       string `json:"salt"`
	Ciphertext string `json:"ciphertext"`
	ExportedAt string `json:"exportedAt"`
}

type exportedProfile struct {
	Profile models.Profile `json:"profile"`
	Secrets struct {
		DBPassword       string `json:"dbPassword,omitempty"`
		SSHPassword      string `json:"sshPassword,omitempty"`
		SSHKeyPassphrase string `json:"sshKeyPassphrase,omitempty"`
	} `json:"secrets"`
}

type exportedPayload struct {
	Profiles []exportedProfile `json:"profiles"`
}

// ExportProfiles encrypts all profiles and their credentials into a portable JSON bundle
// using Argon2id key derivation + AES-256-GCM.
func (s *Store) ExportProfiles(ctx context.Context, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, errors.New("storage: export passphrase cannot be empty")
	}

	profiles, err := s.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}

	payload := exportedPayload{Profiles: make([]exportedProfile, 0, len(profiles))}
	for _, p := range profiles {
		sec, err := s.GetProfileSecrets(ctx, p.ID)
		if err != nil {
			return nil, fmt.Errorf("storage: load secrets for %q: %w", p.Name, err)
		}
		ep := exportedProfile{Profile: p}
		ep.Secrets.DBPassword = sec.DBPassword
		ep.Secrets.SSHPassword = sec.SSHPassword
		ep.Secrets.SSHKeyPassphrase = sec.SSHKeyPassphrase
		payload.Profiles = append(payload.Profiles, ep)
	}

	plainBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("storage: marshal export payload: %w", err)
	}

	salt := make([]byte, crypto.SaltSize)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("storage: generate export salt: %w", err)
	}
	vault, err := crypto.NewVaultFromPassphrase(passphrase, salt)
	if err != nil {
		return nil, err
	}
	ct, err := vault.Encrypt(string(plainBytes))
	if err != nil {
		return nil, fmt.Errorf("storage: encrypt export payload: %w", err)
	}

	bundle := PortableBundle{
		Version:    bundleVersion,
		KDF:        "argon2id",
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
	}
	out, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("storage: marshal export bundle: %w", err)
	}
	return out, nil
}

// ImportProfiles decrypts a PortableBundle and imports its profiles, re-encrypting
// credentials with this store's master key.
func (s *Store) ImportProfiles(ctx context.Context, bundleBytes []byte, passphrase string, overwriteExisting bool) (*models.ImportResult, error) {
	if passphrase == "" {
		return nil, errors.New("storage: import passphrase cannot be empty")
	}

	var bundle PortableBundle
	if err := json.Unmarshal(bundleBytes, &bundle); err != nil {
		return nil, fmt.Errorf("storage: parse export bundle: %w", err)
	}
	if bundle.Version != bundleVersion {
		return nil, fmt.Errorf("storage: unsupported bundle version %d", bundle.Version)
	}
	if bundle.KDF != "argon2id" {
		return nil, fmt.Errorf("storage: unsupported bundle KDF %q", bundle.KDF)
	}

	salt, err := base64.StdEncoding.DecodeString(bundle.Salt)
	if err != nil {
		return nil, fmt.Errorf("storage: decode bundle salt: %w", err)
	}
	ct, err := base64.StdEncoding.DecodeString(bundle.Ciphertext)
	if err != nil {
		return nil, fmt.Errorf("storage: decode bundle ciphertext: %w", err)
	}

	vault, err := crypto.NewVaultFromPassphrase(passphrase, salt)
	if err != nil {
		return nil, err
	}
	plainStr, err := vault.Decrypt(ct)
	if err != nil {
		return nil, errors.New("storage: failed to decrypt bundle (wrong passphrase or corrupted file)")
	}

	var payload exportedPayload
	if err := json.Unmarshal([]byte(plainStr), &payload); err != nil {
		return nil, fmt.Errorf("storage: parse decrypted payload: %w", err)
	}

	res := &models.ImportResult{}
	for _, ep := range payload.Profiles {
		if ep.Profile.RetentionMode == "" {
			ep.Profile.RetentionMode = models.RetentionModeCount
			ep.Profile.RetentionMinKeep = 1
			ep.Profile.AutoCleanup = ep.Profile.RetentionCount > 0
			if ep.Profile.RetentionDays == 0 {
				ep.Profile.RetentionDays = 30
			}
		}

		existing, err := s.GetProfileByName(ctx, ep.Profile.Name)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return res, err
		}

		dbPass := ep.Secrets.DBPassword
		sshPass := ep.Secrets.SSHPassword
		sshKeyPass := ep.Secrets.SSHKeyPassphrase

		if existing != nil {
			if !overwriteExisting {
				res.Skipped++
				continue
			}
			upd := ep.Profile
			upd.ID = existing.ID
			_, err = s.UpdateProfile(ctx, &upd, models.SecretUpdates{
				DBPassword:       &dbPass,
				SSHPassword:      &sshPass,
				SSHKeyPassphrase: &sshKeyPass,
			})
			if err != nil {
				return res, err
			}
			res.Updated++
			continue
		}

		cp := ep.Profile
		cp.ID = "" // assign a fresh UUID if conflicting IDs exist
		_, err = s.CreateProfile(ctx, &cp, models.ProfileSecrets{
			DBPassword:       dbPass,
			SSHPassword:      sshPass,
			SSHKeyPassphrase: sshKeyPass,
		})
		if err != nil {
			return res, err
		}
		res.Imported++
	}
	return res, nil
}
