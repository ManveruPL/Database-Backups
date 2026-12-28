package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

const (
	defaultSSHDialTimeout = 30 * time.Second
	sshKeepaliveInterval  = 30 * time.Second
	maxStderrBytes        = 64 * 1024
)

// HostKeyMismatchError indicates a remote SSH server presented a host key
// different from the pinned TOFU fingerprint or known_hosts entry.
type HostKeyMismatchError struct {
	Host     string
	Expected string
	Actual   string
}

func (e *HostKeyMismatchError) Error() string {
	return fmt.Sprintf("SSH host key mismatch for %s: expected %s, got %s (possible MITM or server rebuild)", e.Host, e.Expected, e.Actual)
}

// HostKeyOptions configures SSH host key verification (known_hosts + TOFU pinning).
type HostKeyOptions struct {
	PinnedFingerprint string
	KnownHostsPath    string
	OnPinFingerprint  func(fp string) error
}

// DefaultKnownHostsPath returns ~/.ssh/known_hosts when available.
func DefaultKnownHostsPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".ssh", "known_hosts")
}

// BuildHostKeyCallback constructs an ssh.HostKeyCallback enforcing pinned TOFU fingerprints
// and OpenSSH known_hosts verification. Never uses ssh.InsecureIgnoreHostKey().
func BuildHostKeyCallback(opts HostKeyOptions) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		actualFP := ssh.FingerprintSHA256(key)

		if opts.PinnedFingerprint != "" {
			if actualFP != opts.PinnedFingerprint {
				return &HostKeyMismatchError{
					Host:     hostname,
					Expected: opts.PinnedFingerprint,
					Actual:   actualFP,
				}
			}
			return nil
		}

		if opts.KnownHostsPath != "" {
			if _, err := os.Stat(opts.KnownHostsPath); err == nil {
				khCallback, err := knownhosts.New(opts.KnownHostsPath)
				if err != nil {
					return fmt.Errorf("parse known_hosts %s: %w", opts.KnownHostsPath, err)
				}
				if err := khCallback(hostname, remote, key); err != nil {
					var keyErr *knownhosts.KeyError
					if errors.As(err, &keyErr) && len(keyErr.Want) > 0 {
						expected := ssh.FingerprintSHA256(keyErr.Want[0].Key)
						return &HostKeyMismatchError{
							Host:     hostname,
							Expected: expected,
							Actual:   actualFP,
						}
					}
					// Unknown host (len(Want) == 0): proceed with TOFU pinning below.
					if !errors.As(err, &keyErr) {
						return err
					}
				}
			}
		}

		if opts.OnPinFingerprint != nil {
			if err := opts.OnPinFingerprint(actualFP); err != nil {
				return fmt.Errorf("pin SSH host key fingerprint: %w", err)
			}
		}
		return nil
	}
}

// SSHConnection wraps an active *ssh.Client along with its keepalive goroutine lifecycle.
type SSHConnection struct {
	Client            *ssh.Client
	PinnedFingerprint string
	stopKeepalive     context.CancelFunc
	closeOnce         sync.Once
}

// Close stops the keepalive ticker and closes the SSH client connection.
func (c *SSHConnection) Close() error {
	var err error
	c.closeOnce.Do(func() {
		if c.stopKeepalive != nil {
			c.stopKeepalive()
		}
		if c.Client != nil {
			err = c.Client.Close()
		}
	})
	return err
}

func buildSSHAuthMethods(p models.Profile, secrets models.ProfileSecrets) ([]ssh.AuthMethod, error) {
	switch p.SSHAuthType {
	case models.SSHAuthPassword:
		if secrets.SSHPassword == "" {
			return nil, errors.New("SSH password is required for password authentication")
		}
		pw := secrets.SSHPassword
		return []ssh.AuthMethod{
			ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = pw
				}
				return answers, nil
			}),
		}, nil
	case models.SSHAuthKey:
		if p.SSHKeyPath == "" {
			return nil, errors.New("SSH private key path is required for key authentication")
		}
		keyBytes, err := os.ReadFile(p.SSHKeyPath)
		if err != nil {
			return nil, fmt.Errorf("read SSH private key: %w", err)
		}
		var signer ssh.Signer
		if secrets.SSHKeyPassphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(secrets.SSHKeyPassphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(keyBytes)
		}
		if err != nil {
			return nil, fmt.Errorf("parse SSH private key: %w", err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	default:
		return nil, fmt.Errorf("unsupported SSH auth type %q", p.SSHAuthType)
	}
}

// DialSSH connects to the SSH server with context-aware dial/handshake timeouts,
// host key verification (TOFU + known_hosts), and a 30s keepalive goroutine.
func DialSSH(ctx context.Context, p models.Profile, secrets models.ProfileSecrets, hkOpts HostKeyOptions) (*SSHConnection, error) {
	authMethods, err := buildSSHAuthMethods(p, secrets)
	if err != nil {
		return nil, err
	}

	pinnedFP := hkOpts.PinnedFingerprint
	origPin := hkOpts.OnPinFingerprint
	hkOpts.OnPinFingerprint = func(fp string) error {
		pinnedFP = fp
		if origPin != nil {
			return origPin(fp)
		}
		return nil
	}

	port := p.SSHPort
	if port == 0 {
		port = 22
	}
	addr := net.JoinHostPort(p.SSHHost, strconv.Itoa(port))

	dialer := &net.Dialer{Timeout: defaultSSHDialTimeout}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("SSH connect %s: %w", addr, err)
	}

	handshakeDeadline := time.Now().Add(defaultSSHDialTimeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(handshakeDeadline) {
		handshakeDeadline = dl
	}
	_ = rawConn.SetDeadline(handshakeDeadline)

	cfg := &ssh.ClientConfig{
		User:            p.SSHUser,
		Auth:            authMethods,
		HostKeyCallback: BuildHostKeyCallback(hkOpts),
		Timeout:         defaultSSHDialTimeout,
	}

	type handshakeResult struct {
		client *ssh.Client
		err    error
	}
	resCh := make(chan handshakeResult, 1)
	go func() {
		sshConn, chans, reqs, hsErr := ssh.NewClientConn(rawConn, addr, cfg)
		if hsErr != nil {
			_ = rawConn.Close()
			resCh <- handshakeResult{err: hsErr}
			return
		}
		resCh <- handshakeResult{client: ssh.NewClient(sshConn, chans, reqs)}
	}()

	var client *ssh.Client
	select {
	case <-ctx.Done():
		_ = rawConn.Close()
		return nil, ctx.Err()
	case res := <-resCh:
		if res.err != nil {
			return nil, fmt.Errorf("SSH handshake %s: %w", addr, res.err)
		}
		client = res.client
	}

	_ = rawConn.SetDeadline(time.Time{})

	kaCtx, stopKA := context.WithCancel(context.Background())
	go func() {
		ticker := time.NewTicker(sshKeepaliveInterval)
		defer ticker.Stop()
		for {
			select {
			case <-kaCtx.Done():
				return
			case <-ticker.C:
				_, _, _ = client.SendRequest("keepalive@openssh.com", true, nil)
			}
		}
	}()

	return &SSHConnection{
		Client:            client,
		PinnedFingerprint: pinnedFP,
		stopKeepalive:     stopKA,
	}, nil
}

// boundedBuffer retains up to max bytes written to it (used for stderr diagnostics).
type boundedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	rem := b.max - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	return b.buf.String()
}

// RunSSHCommand executes a non-PTY SSH command, optionally writing a single stdinLine + newline
// before closing stdin, and returns stdout, bounded stderr, and any exit/context error.
func RunSSHCommand(ctx context.Context, client *ssh.Client, cmd string, stdinLine string) (stdout string, stderr string, err error) {
	session, err := client.NewSession()
	if err != nil {
		return "", "", fmt.Errorf("SSH new session: %w", err)
	}
	defer session.Close()

	var outBuf bytes.Buffer
	errBuf := &boundedBuffer{max: maxStderrBytes}
	session.Stdout = &outBuf
	session.Stderr = errBuf

	var stdinPipe interface {
		Write([]byte) (int, error)
		Close() error
	}
	if stdinLine != "" {
		stdinPipe, err = session.StdinPipe()
		if err != nil {
			return "", "", fmt.Errorf("SSH stdin pipe: %w", err)
		}
	}

	if err := session.Start(cmd); err != nil {
		return "", "", fmt.Errorf("SSH start command: %w", err)
	}

	if stdinPipe != nil {
		_, wErr := stdinPipe.Write([]byte(stdinLine + "\n"))
		cErr := stdinPipe.Close()
		if wErr != nil {
			_ = session.Close()
			return "", errBuf.String(), fmt.Errorf("SSH write stdin: %w", wErr)
		}
		if cErr != nil {
			_ = session.Close()
			return "", errBuf.String(), fmt.Errorf("SSH close stdin: %w", cErr)
		}
	}

	done := make(chan error, 1)
	go func() { done <- session.Wait() }()

	select {
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
		<-done
		return outBuf.String(), errBuf.String(), ctx.Err()
	case err = <-done:
		return outBuf.String(), errBuf.String(), err
	}
}
