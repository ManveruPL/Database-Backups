package crypto

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/zalando/go-keyring"
)

type mockKeyring struct {
	store map[string]string
	err   error
}

func (m *mockKeyring) Get(service, user string) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	val, ok := m.store[service+"/"+user]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return val, nil
}

func (m *mockKeyring) Set(service, user, secret string) error {
	if m.err != nil {
		return m.err
	}
	m.store[service+"/"+user] = secret
	return nil
}

func randomKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, KeySize)
	if _, err := rand.Read(k); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	return k
}

func TestVaultRoundTrip(t *testing.T) {
	v, err := NewVaultWithKey(randomKey(t))
	if err != nil {
		t.Fatalf("NewVaultWithKey: %v", err)
	}

	cases := []string{
		"",
		"simple-password",
		"p@ss'w\"ord$!&;`\\|with\nnewline",
		"zażółć gęślą jaźń 🚀🔥✅",
	}

	for _, tc := range cases {
		enc, err := v.Encrypt(tc)
		if err != nil {
			t.Fatalf("Encrypt(%q): %v", tc, err)
		}
		if tc == "" && len(enc) != 0 {
			t.Fatalf("expected empty ciphertext for empty plaintext, got %d bytes", len(enc))
		}
		dec, err := v.Decrypt(enc)
		if err != nil {
			t.Fatalf("Decrypt(%q): %v", tc, err)
		}
		if dec != tc {
			t.Fatalf("round-trip mismatch: got %q, want %q", dec, tc)
		}
	}
}

func TestVaultUniqueNonces(t *testing.T) {
	v, err := NewVaultWithKey(randomKey(t))
	if err != nil {
		t.Fatalf("NewVaultWithKey: %v", err)
	}

	b1, err := v.Encrypt("same-secret")
	if err != nil {
		t.Fatalf("Encrypt 1: %v", err)
	}
	b2, err := v.Encrypt("same-secret")
	if err != nil {
		t.Fatalf("Encrypt 2: %v", err)
	}
	if bytes.Equal(b1, b2) {
		t.Fatal("expected distinct ciphertexts for repeated encryption of the same plaintext")
	}
}

func TestVaultTamperAndWrongKey(t *testing.T) {
	v1, err := NewVaultWithKey(randomKey(t))
	if err != nil {
		t.Fatalf("NewVaultWithKey 1: %v", err)
	}
	v2, err := NewVaultWithKey(randomKey(t))
	if err != nil {
		t.Fatalf("NewVaultWithKey 2: %v", err)
	}

	blob, err := v1.Encrypt("top-secret-password")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	// Wrong key must fail.
	if _, err := v2.Decrypt(blob); !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("expected ErrInvalidCiphertext for wrong key, got %v", err)
	}

	// Flipping a bit in nonce, ciphertext, or auth tag must fail.
	for _, idx := range []int{0, len(blob) / 2, len(blob) - 1} {
		tampered := append([]byte(nil), blob...)
		tampered[idx] ^= 0x01
		if _, err := v1.Decrypt(tampered); !errors.Is(err, ErrInvalidCiphertext) {
			t.Fatalf("expected ErrInvalidCiphertext for tampered byte %d, got %v", idx, err)
		}
	}

	// Truncated blob must fail.
	if _, err := v1.Decrypt(blob[:10]); !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("expected ErrInvalidCiphertext for truncated blob, got %v", err)
	}
}

func TestVaultInvalidKeySize(t *testing.T) {
	if _, err := NewVaultWithKey([]byte("too-short")); !errors.Is(err, ErrInvalidKeySize) {
		t.Fatalf("expected ErrInvalidKeySize, got %v", err)
	}
}

func TestOpenVaultWithKeyring(t *testing.T) {
	kr := &mockKeyring{store: map[string]string{}}

	v1, err := OpenVaultWithKeyring(kr)
	if err != nil {
		t.Fatalf("first OpenVaultWithKeyring: %v", err)
	}
	if len(kr.store) != 1 {
		t.Fatalf("expected 1 stored key in mock keyring, got %d", len(kr.store))
	}

	enc, err := v1.Encrypt("db-secret")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	// Reopening must reuse the same master key.
	v2, err := OpenVaultWithKeyring(kr)
	if err != nil {
		t.Fatalf("second OpenVaultWithKeyring: %v", err)
	}
	dec, err := v2.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt with reopened vault: %v", err)
	}
	if dec != "db-secret" {
		t.Fatalf("got %q, want %q", dec, "db-secret")
	}

	// Unavailable keyring must return ErrKeyringUnavailable.
	krErr := &mockKeyring{err: errors.New("dbus unavailable")}
	if _, err := OpenVaultWithKeyring(krErr); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("expected ErrKeyringUnavailable, got %v", err)
	}
}

func TestPassphraseVaultAndFallback(t *testing.T) {
	saltPath := filepath.Join(t.TempDir(), "vault.salt")
	t.Setenv(PassphraseEnvVar, "correct-horse-battery-staple")

	v1, err := OpenDefaultVault(saltPath)
	if err != nil {
		t.Fatalf("OpenDefaultVault 1: %v", err)
	}
	enc, err := v1.Encrypt("hello-vault")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	// Same passphrase + persisted salt must decrypt.
	v2, err := OpenDefaultVault(saltPath)
	if err != nil {
		t.Fatalf("OpenDefaultVault 2: %v", err)
	}
	dec, err := v2.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if dec != "hello-vault" {
		t.Fatalf("got %q, want %q", dec, "hello-vault")
	}

	// Wrong passphrase must fail.
	t.Setenv(PassphraseEnvVar, "wrong-passphrase")
	v3, err := OpenDefaultVault(saltPath)
	if err != nil {
		t.Fatalf("OpenDefaultVault 3: %v", err)
	}
	if _, err := v3.Decrypt(enc); !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("expected ErrInvalidCiphertext for wrong passphrase, got %v", err)
	}
}

func TestKeyFileInitAndOpenDefaultVault(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, KeyFileName)
	saltPath := filepath.Join(dir, "vault.salt")

	created, err := InitKeyFile(keyPath, 0o600)
	if err != nil {
		t.Fatalf("InitKeyFile create: %v", err)
	}
	if !created {
		t.Fatal("expected InitKeyFile to report created=true on first call")
	}

	// Second call must be idempotent and preserve the existing key.
	before, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key file: %v", err)
	}
	created, err = InitKeyFile(keyPath, 0o600)
	if err != nil {
		t.Fatalf("InitKeyFile idempotent: %v", err)
	}
	if created {
		t.Fatal("expected InitKeyFile to report created=false on existing valid key")
	}
	after, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("re-read key file: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("InitKeyFile modified an existing valid key file")
	}

	// OpenDefaultVault must select vault.key when no passphrase env var is set.
	t.Setenv(AltPassphraseEnvVar, "")
	t.Setenv(PassphraseEnvVar, "")
	v1, err := OpenDefaultVault(saltPath)
	if err != nil {
		t.Fatalf("OpenDefaultVault with key file: %v", err)
	}
	enc, err := v1.Encrypt("shared-service-secret")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	v2, err := OpenVaultWithKeyFile(keyPath)
	if err != nil {
		t.Fatalf("OpenVaultWithKeyFile: %v", err)
	}
	dec, err := v2.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if dec != "shared-service-secret" {
		t.Fatalf("got %q, want %q", dec, "shared-service-secret")
	}

	// DATABASE_BACKUPS_VAULT_PASSPHRASE must override vault.key.
	t.Setenv(AltPassphraseEnvVar, "override-passphrase")
	v3, err := OpenDefaultVault(saltPath)
	if err != nil {
		t.Fatalf("OpenDefaultVault with AltPassphraseEnvVar: %v", err)
	}
	if _, err := v3.Decrypt(enc); !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("expected ErrInvalidCiphertext when overridden by AltPassphraseEnvVar, got %v", err)
	}

	// Corrupt key file must fail InitKeyFile without overwriting.
	corruptPath := filepath.Join(t.TempDir(), KeyFileName)
	if err := os.WriteFile(corruptPath, []byte("not-valid-base64!!!"), 0o600); err != nil {
		t.Fatalf("write corrupt key: %v", err)
	}
	if _, err := InitKeyFile(corruptPath, 0o600); err == nil {
		t.Fatal("expected InitKeyFile to fail on corrupt existing key file")
	}
}
