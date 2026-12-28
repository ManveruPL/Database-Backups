package backup

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func genEd25519PubKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("ssh.NewPublicKey: %v", err)
	}
	return sshPub
}

func TestBuildHostKeyCallbackTOFU(t *testing.T) {
	key1 := genEd25519PubKey(t)
	key2 := genEd25519PubKey(t)
	fp1 := ssh.FingerprintSHA256(key1)
	fp2 := ssh.FingerprintSHA256(key2)
	remoteAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2222}

	// First use pins key1.
	var pinned string
	cb := BuildHostKeyCallback(HostKeyOptions{
		OnPinFingerprint: func(fp string) error {
			pinned = fp
			return nil
		},
	})
	if err := cb("example.com:2222", remoteAddr, key1); err != nil {
		t.Fatalf("expected TOFU accept on first use, got: %v", err)
	}
	if pinned != fp1 {
		t.Fatalf("expected pinned %s, got %s", fp1, pinned)
	}

	// Matching pinned key passes.
	cbPinned := BuildHostKeyCallback(HostKeyOptions{PinnedFingerprint: fp1})
	if err := cbPinned("example.com:2222", remoteAddr, key1); err != nil {
		t.Fatalf("expected matching pinned key to pass, got: %v", err)
	}

	// Mismatched pinned key returns HostKeyMismatchError.
	err := cbPinned("example.com:2222", remoteAddr, key2)
	var mismatch *HostKeyMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("expected HostKeyMismatchError, got: %v", err)
	}
	if mismatch.Expected != fp1 || mismatch.Actual != fp2 {
		t.Fatalf("unexpected mismatch fields: %+v", mismatch)
	}
}

func TestBuildHostKeyCallbackKnownHosts(t *testing.T) {
	key1 := genEd25519PubKey(t)
	key2 := genEd25519PubKey(t)
	fp1 := ssh.FingerprintSHA256(key1)
	remoteAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 22}

	khPath := filepath.Join(t.TempDir(), "known_hosts")
	line := knownhosts.Line([]string{"host.example"}, key1) + "\n"
	if err := os.WriteFile(khPath, []byte(line), 0o600); err != nil {
		t.Fatalf("write known_hosts: %v", err)
	}

	// Matching known_hosts entry passes and triggers pin callback.
	var pinned string
	cb := BuildHostKeyCallback(HostKeyOptions{
		KnownHostsPath: khPath,
		OnPinFingerprint: func(fp string) error {
			pinned = fp
			return nil
		},
	})
	if err := cb("host.example:22", remoteAddr, key1); err != nil {
		t.Fatalf("expected known_hosts match to pass, got: %v", err)
	}
	if pinned != fp1 {
		t.Fatalf("expected pinned %s, got %s", fp1, pinned)
	}

	// Changed key in known_hosts must be rejected.
	err := cb("host.example:22", remoteAddr, key2)
	var mismatch *HostKeyMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("expected HostKeyMismatchError for changed known_hosts key, got: %v", err)
	}
}
