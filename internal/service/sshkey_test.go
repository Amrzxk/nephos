package service

import (
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/Amrzxk/nephos/internal/model"
)

// Public halves of throwaway keys. The fingerprints come from other tools:
// ssh-keygen -lf (which omits the padding EC2 keeps), and for RSA the command
// in the EC2 guide, openssl rsa -pubout -outform DER | openssl md5 -c.
const (
	testED25519Key         = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIElf8zJEogJAm93Dhgb9jnRt6fRJLh7xAwjDrbYvjU9o"
	testED25519Fingerprint = "OTyR9Q3WO8inoza8IPiUepWjqQ+GZgh1/VHAqMai7Xg="
	testRSAKey             = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQDM8wMJwYKeli4kfrNbDjNh/99b872oTPFNIUuAaX7qnQvJ/GJKxJ5htMOEEYSteSbn33enyxbTWj9+12xPMCblA92dBCO1KIU2P2xUS9FI84E48997cbKiucVL/hmuNtKZsxTYRmtuaAkgVSAF3FR8dGDqb8WGXTBQK881okyCfB0XAGFKHKgJ/ViuJA6L4GH3DGkssN+F60K5Eis2XMJdXZ2cs5w6j+mDW1u8VEpVOaA77npErzvavHd4DNSorLXJjkCBVF2TgaPVB9G1Os7WQ26W9DqBOdJyESLb/qIWpF7kfSkBjy6O8pOwPI3J32pud3FEQA80sbS1BVUeXmvP"
	testRSAFingerprint     = "67:48:80:28:a1:f8:3d:91:89:3c:8c:0e:02:aa:e8:04"
	testRSA3072Key         = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQCiaa8RwJa+Y74tN4GS9NzScCph/YQMdQTBiyk/v00+bsKiu7y8qWI/Abj9zkBoeNVU3+ZHc15y2JZgdLs9avybShuCJ81LQek73zGhfpV1bUrKjUt6FzMUjKr3DScrKRuTApLf/vR0d/GVyJCdTMRPumkI6Lx94y0YSBcWUTLwq6Dzb/ddK5TLO5tlXEfbtbVCn3rHToVpKl/xoptg9xO2ZY1n/eVwG9FUVuh/QYKoh+8M0ez4YKExq8ca06qvX9hPH9JETe+3rSJ2NbnAvxv2Xa8wOjHPtP/Ck9NUXRGHWWZwMAoaBPFTTq3Nmi7nBHzeLr6qrcjIyLAEiL4I/gSowYtc59jJAGevSBZh/K0Jb9VPgJlukZ6WmbsFyQci2U5nWly+xQtRvHq+1sBM8SZsjGS4uWr+jh4hCpTraHOzMQdXsErNswDlL/fc/QkKyRd2A4E3wYawLasMsuz/O+gM5HDurcraOg6JvSZM1oBTr10WpsQrnrQG1x154MevdFs="
	testECDSAKey           = "ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBHvLf7Pb6oerPMk3rcxAir+NJ4HBHAy5brBCET5hP9p6rYLdAHLeocdUgLNpI/EZo3JgAIhNXGixz0BFjSxgiAI="
)

func TestParseSSHPublicKey(t *testing.T) {
	for _, tc := range []struct{ name, raw, keyType, authorized, fingerprint string }{
		{"ed25519", testED25519Key, model.KeyTypeED25519, testED25519Key, testED25519Fingerprint},
		{"a .pub file", "  " + testED25519Key + " learner@laptop\r\n", model.KeyTypeED25519, testED25519Key, testED25519Fingerprint},
		{"rsa 2048", testRSAKey + " learner@laptop\n", model.KeyTypeRSA, testRSAKey, testRSAFingerprint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseSSHPublicKey(tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			if got.keyType != tc.keyType || got.authorized != tc.authorized || got.fingerprint != tc.fingerprint {
				t.Fatalf("got %+v", got)
			}
			// The learner's comment is replaced by the key pair's name, as in EC2.
			if line := got.line("my key"); line != tc.authorized+" my key" {
				t.Fatalf("line %q", line)
			}
		})
	}
}

// Whatever is accepted ends up in an instance's authorized_keys, so nothing
// but one plain key may get through.
func TestParseSSHPublicKeyRefuses(t *testing.T) {
	for _, tc := range []struct{ name, raw, message string }{
		{"empty", " \n", "OpenSSH"},
		{"garbage", "hello", "OpenSSH"},
		{"truncated", testED25519Key[:40], "OpenSSH"},
		{"two keys", testED25519Key + "\n" + testRSAKey, "one line"},
		{"carriage return", testED25519Key + "\r" + testRSAKey, "one line"},
		{"options", `command="reboot" ` + testED25519Key, "options"},
		{"comment line", "# " + testED25519Key, "OpenSSH"},
		{"rsa 3072", testRSA3072Key, "3072"},
		{"ecdsa", testECDSAKey, "ecdsa-sha2-nistp256"},
		{"private key", "-----BEGIN OPENSSH PRIVATE KEY-----\nc2VjcmV0\n-----END OPENSSH PRIVATE KEY-----\n", ".pub"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseSSHPublicKey(tc.raw)
			assertCode(t, err, "InvalidKey.Format", 400)
			if !strings.Contains(err.Error(), tc.message) || strings.Contains(err.Error(), "c2VjcmV0") {
				t.Fatalf("message %q", err)
			}
		})
	}
}

func TestGenerateSSHKeyHalvesMatch(t *testing.T) {
	key, private, err := generateSSHKey("me")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(private, "-----BEGIN OPENSSH PRIVATE KEY-----\n") {
		t.Fatal("private key is not an OpenSSH PEM")
	}
	signer, err := ssh.ParsePrivateKey([]byte(private))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))); got != key.authorized || key.keyType != model.KeyTypeED25519 {
		t.Fatalf("public half %q, private key has %q", key.authorized, got)
	}
	again, _, err := generateSSHKey("me")
	if err != nil || again.authorized == key.authorized {
		t.Fatalf("two creates share a key: %v", err)
	}
}
