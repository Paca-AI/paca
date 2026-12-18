package environmentsvc

import (
	"bytes"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"
)

// sshFingerprint parses an "ssh-ed25519 AAAA... comment"-style authorized-key
// line and returns its SHA256 fingerprint (the same "SHA256:base64..." form
// `ssh-keygen -lf` prints) — never trusting a client-supplied fingerprint,
// per AddSSHKeyInput's doc comment. Returns an error for anything that
// isn't a single well-formed SSH public key without options or extra lines.
func sshFingerprint(publicKey string) (string, error) {
	trimmed := strings.TrimSpace(publicKey)
	if strings.ContainsAny(trimmed, "\r\n") {
		return "", fmt.Errorf("parse SSH public key: multiple lines are not allowed")
	}
	parsed, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(trimmed))
	if err != nil {
		return "", fmt.Errorf("parse SSH public key: %w", err)
	}
	if len(options) > 0 || len(bytes.TrimSpace(rest)) > 0 {
		return "", fmt.Errorf("parse SSH public key: options and trailing keys are not allowed")
	}
	return ssh.FingerprintSHA256(parsed), nil
}
