package model

import "time"

// Key types an instance can authorize. EC2 supports the same two.
const (
	KeyTypeED25519 = "ed25519"
	KeyTypeRSA     = "rsa"
)

// KeyPair is the public half of an SSH key pair. It deliberately has no
// private key field: Nephos returns a created private key once and never
// stores it (ADR-0012).
type KeyPair struct {
	ID          string
	WorkspaceID string
	Name        string
	KeyType     string
	// PublicKey is one normalized authorized_keys line: algorithm, base64
	// key and the key pair's name as the comment, as EC2 serves it.
	PublicKey   string
	Fingerprint string
	CreatedAt   time.Time
}
