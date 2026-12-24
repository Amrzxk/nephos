package imds

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"time"
)

// EC2's bounds for an IMDSv2 token's lifetime, in seconds.
const (
	minTokenTTL = 1
	maxTokenTTL = 21600
)

const (
	tokenExpiryBytes  = 8
	tokenNonceBytes   = 8
	tokenPayloadBytes = tokenExpiryBytes + tokenNonceBytes
)

// tokens issues and checks IMDSv2 session tokens without storing them. A
// token is an expiry and a nonce, signed together with the instance ID, so
// one instance's token never works on another. The key lives only in this
// process: after a daemon restart clients get 401 and ask for a new token.
type tokens struct {
	key [sha256.Size]byte
	now func() time.Time
}

func newTokens(now func() time.Time) (*tokens, error) {
	t := &tokens{now: now}
	if _, err := rand.Read(t.key[:]); err != nil {
		return nil, fmt.Errorf("generate the metadata token key: %w", err)
	}
	return t, nil
}

func (t *tokens) issue(instanceID string, ttl time.Duration) (string, error) {
	payload := make([]byte, tokenPayloadBytes, tokenPayloadBytes+sha256.Size)
	binary.BigEndian.PutUint64(payload, uint64(t.now().Add(ttl).UnixNano()))
	if _, err := rand.Read(payload[tokenExpiryBytes:]); err != nil {
		return "", fmt.Errorf("generate a metadata token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(append(payload, t.sign(instanceID, payload)...)), nil
}

func (t *tokens) valid(instanceID, token string) bool {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != tokenPayloadBytes+sha256.Size {
		return false
	}
	payload, signature := raw[:tokenPayloadBytes], raw[tokenPayloadBytes:]
	if !hmac.Equal(signature, t.sign(instanceID, payload)) {
		return false
	}
	return t.now().UnixNano() < int64(binary.BigEndian.Uint64(payload))
}

func (t *tokens) sign(instanceID string, payload []byte) []byte {
	mac := hmac.New(sha256.New, t.key[:])
	mac.Write(payload)
	mac.Write([]byte(instanceID))
	return mac.Sum(nil)
}
