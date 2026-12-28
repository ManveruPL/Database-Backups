package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/zalando/go-keyring"
	"golang.org/x/crypto/argon2"
)

const (
	// KeyringService is the OS keyring service identifier.
	KeyringService = "DatabaseBackups"
	// KeyringUser is the OS keyring account identifier for the master key.
	KeyringUser = "master-key"
	// KeySize is the AES-256 master key length in bytes.
	KeySize = 32
	// SaltSize is the Argon2id salt length in bytes for passphrase fallback mode.
	SaltSize = 16
	// PassphraseEnvVar configures the headless/keychain-less fallback passphrase.
	PassphraseEnvVar = "NETIVO_VAULT_PASSPHRASE"
)

var (
	ErrInvalidKeySize     = errors.New("crypto: master key must be 32 bytes")
	ErrInvalidCiphertext  = errors.New("crypto: invalid or corrupted ciphertext")
	ErrKeyringUnavailable = errors.New("crypto: OS keyring unavailable")
)

// KeyringBackend abstracts OS keyring access for testability.
type KeyringBackend interface {
	Get(service, user string) (string, error)
	Set(service, user, secret string) error
}

type osKeyring struct{}

func (osKeyring) Get(service, user string) (string, error) {
	return keyring.Get(service, user)
}

func (osKeyring) Set(service, user, secret string) error {
	return keyring.Set(service, user, secret)
}

// Vault encrypts and decrypts credential fields using AES-256-GCM.
type Vault struct {
	aead cipher.AEAD
}

// NewVaultWithKey constructs a Vault using a raw 32-byte AES-256 key.
func NewVaultWithKey(key []byte) (*Vault, error) {
	if len(key) != KeySize {
		return nil, ErrInvalidKeySize
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("crypto: create aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: create gcm aead: %w", err)
	}
	return &Vault{aead: aead}, nil
}

// NewVaultFromPassphrase derives an AES-256 key from a passphrase and salt using Argon2id.
func NewVaultFromPassphrase(passphrase string, salt []byte) (*Vault, error) {
	if passphrase == "" {
		return nil, errors.New("crypto: passphrase cannot be empty")
	}
	if len(salt) < 8 {
		return nil, errors.New("crypto: salt must be at least 8 bytes")
	}
	key := argon2.IDKey([]byte(passphrase), salt, 3, 64*1024, 4, KeySize)
	return NewVaultWithKey(key)
}

// OpenVaultWithKeyring loads the master key from the provided keyring backend,
// generating and storing a new random 256-bit key on first launch.
func OpenVaultWithKeyring(kr KeyringBackend) (*Vault, error) {
	if kr == nil {
		return nil, ErrKeyringUnavailable
	}
	encoded, err := kr.Get(KeyringService, KeyringUser)
	if err == nil && encoded != "" {
		key, decErr := base64.StdEncoding.DecodeString(encoded)
		if decErr != nil {
			return nil, fmt.Errorf("crypto: decode master key from keyring: %w", decErr)
		}
		return NewVaultWithKey(key)
	}
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return nil, fmt.Errorf("%w: %v", ErrKeyringUnavailable, err)
	}

	key := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("crypto: generate master key: %w", err)
	}
	if err := kr.Set(KeyringService, KeyringUser, base64.StdEncoding.EncodeToString(key)); err != nil {
		return nil, fmt.Errorf("%w: store master key: %v", ErrKeyringUnavailable, err)
	}
	return NewVaultWithKey(key)
}

// OpenDefaultVault tries the OS keyring first, and falls back to NETIVO_VAULT_PASSPHRASE
// with a persisted random salt file at saltPath when the keyring is unavailable or when
// explicitly overridden by the passphrase environment variable.
func OpenDefaultVault(saltPath string) (*Vault, error) {
	if passphrase := os.Getenv(PassphraseEnvVar); passphrase != "" {
		return openPassphraseVault(passphrase, saltPath)
	}

	vault, err := OpenVaultWithKeyring(osKeyring{})
	if err == nil {
		return vault, nil
	}
	return nil, fmt.Errorf("failed to open OS keychain vault (%w); set %s for headless/passphrase mode", err, PassphraseEnvVar)
}

func openPassphraseVault(passphrase, saltPath string) (*Vault, error) {
	if saltPath == "" {
		return nil, errors.New("crypto: salt path required for passphrase vault")
	}
	salt, err := os.ReadFile(saltPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("crypto: read vault salt file: %w", err)
		}
		salt = make([]byte, SaltSize)
		if _, randErr := io.ReadFull(rand.Reader, salt); randErr != nil {
			return nil, fmt.Errorf("crypto: generate vault salt: %w", randErr)
		}
		if mkErr := os.MkdirAll(filepath.Dir(saltPath), 0o700); mkErr != nil {
			return nil, fmt.Errorf("crypto: create salt dir: %w", mkErr)
		}
		if wrErr := os.WriteFile(saltPath, salt, 0o600); wrErr != nil {
			return nil, fmt.Errorf("crypto: write vault salt file: %w", wrErr)
		}
	}
	return NewVaultFromPassphrase(passphrase, salt)
}

// Encrypt encrypts plaintext into nonce || ciphertext || tag.
// An empty plaintext returns (nil, nil).
func (v *Vault) Encrypt(plaintext string) ([]byte, error) {
	if plaintext == "" {
		return nil, nil
	}
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("crypto: generate nonce: %w", err)
	}
	return v.aead.Seal(nonce, nonce, []byte(plaintext), nil), nil
}

// Decrypt decrypts a nonce || ciphertext || tag blob back into plaintext.
// An empty blob returns ("", nil).
func (v *Vault) Decrypt(blob []byte) (string, error) {
	if len(blob) == 0 {
		return "", nil
	}
	nonceSize := v.aead.NonceSize()
	if len(blob) < nonceSize+v.aead.Overhead() {
		return "", ErrInvalidCiphertext
	}
	nonce := blob[:nonceSize]
	ciphertext := blob[nonceSize:]
	plaintext, err := v.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", ErrInvalidCiphertext
	}
	return string(plaintext), nil
}
