package service

import (
	"bytes"
	"crypto/ed25519"
	"crypto/md5"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/Amrzxk/nephos/internal/model"
)

// sshPublicKey is a validated public key. authorized is "algorithm base64"
// without options or comment.
type sshPublicKey struct{ keyType, authorized, fingerprint string }

// line is the authorized_keys line stored and served for a key pair. Like
// EC2, the comment is the key pair's name, never one the learner supplied.
func (k sshPublicKey) line(name string) string { return k.authorized + " " + name }

// generateSSHKey creates an ed25519 key and returns its private half as an
// unencrypted OpenSSH PEM, the format ssh reads. The caller hands it to the
// learner once; nothing may store or log it (ADR-0012).
func generateSSHKey(name string) (sshPublicKey, string, error) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return sshPublicKey{}, "", fmt.Errorf("generate ed25519 key: %w", err)
	}
	encoded, err := ssh.NewPublicKey(public)
	if err != nil {
		return sshPublicKey{}, "", fmt.Errorf("encode public key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(private, name)
	if err != nil {
		return sshPublicKey{}, "", fmt.Errorf("encode private key: %w", err)
	}
	key, err := describeSSHKey(encoded)
	if err != nil {
		return sshPublicKey{}, "", err
	}
	return key, string(pem.EncodeToMemory(block)), nil
}

// parseSSHPublicKey accepts exactly one OpenSSH public key, as in a .pub
// file. cloud-init later writes the key into authorized_keys, so options and
// additional lines, which could change what the key authorizes, are refused.
func parseSSHPublicKey(raw string) (sshPublicKey, error) {
	text := strings.TrimSpace(raw)
	if strings.Contains(text, "PRIVATE KEY") {
		return sshPublicKey{}, invalidKeyFormat("public_key holds a private key; import the public key, usually the .pub file")
	}
	if strings.ContainsAny(text, "\r\n") {
		return sshPublicKey{}, invalidKeyFormat("public_key must be exactly one line in OpenSSH format")
	}
	parsed, _, options, _, err := ssh.ParseAuthorizedKey([]byte(text))
	if err != nil {
		return sshPublicKey{}, invalidKeyFormat("public_key is not in OpenSSH public key format, such as \"ssh-ed25519 AAAA...\"")
	}
	if len(options) != 0 {
		return sshPublicKey{}, invalidKeyFormat("public_key must not carry authorized_keys options")
	}
	return describeSSHKey(parsed)
}

func describeSSHKey(key ssh.PublicKey) (sshPublicKey, error) {
	result := sshPublicKey{authorized: string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(key)))}
	switch key.Type() {
	case ssh.KeyAlgoED25519:
		sum := sha256.Sum256(key.Marshal())
		result.keyType, result.fingerprint = model.KeyTypeED25519, base64.StdEncoding.EncodeToString(sum[:])
		return result, nil
	case ssh.KeyAlgoRSA:
		wrapped, ok := key.(ssh.CryptoPublicKey)
		if !ok {
			return sshPublicKey{}, fmt.Errorf("RSA key %T exposes no public key", key)
		}
		public, ok := wrapped.CryptoPublicKey().(*rsa.PublicKey)
		if !ok {
			return sshPublicKey{}, fmt.Errorf("RSA key %T is not an RSA public key", key)
		}
		switch bits := public.N.BitLen(); bits {
		case 1024, 2048, 4096:
		default:
			return sshPublicKey{}, invalidKeyFormat(fmt.Sprintf("RSA keys must have 1024, 2048 or 4096 bits, not %d", bits))
		}
		der, err := x509.MarshalPKIXPublicKey(public)
		if err != nil {
			return sshPublicKey{}, fmt.Errorf("encode RSA public key: %w", err)
		}
		// MD5 identifies the key exactly as EC2 displays it; nothing trusts it.
		sum := md5.Sum(der)
		result.keyType, result.fingerprint = model.KeyTypeRSA, colonHex(sum[:])
		return result, nil
	default:
		return sshPublicKey{}, invalidKeyFormat(fmt.Sprintf("key type %s is not supported; use ed25519 or RSA", key.Type()))
	}
}

func colonHex(sum []byte) string {
	parts := make([]string, len(sum))
	for i := range sum {
		parts[i] = hex.EncodeToString(sum[i : i+1])
	}
	return strings.Join(parts, ":")
}

func invalidKeyFormat(message string) error {
	return &Error{Code: "InvalidKey.Format", Message: message, Status: 400}
}
