package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store"
)

// KeyPairPage is one ID-ordered page of key pairs.
type KeyPairPage struct {
	Items         []model.KeyPair
	NextPageToken string
}

// KeyPairs creates, imports and deletes key pairs. They have no kernel or
// runtime state, so every operation finishes in its transaction.
type KeyPairs struct {
	store  *store.Store
	now    func() time.Time
	resets *ResetGuard
}

// NewKeyPairs wires persistence and an injectable clock.
func NewKeyPairs(s *store.Store, now func() time.Time) *KeyPairs {
	if now == nil {
		now = time.Now
	}
	return &KeyPairs{store: s, now: now}
}

// GuardResets makes Create and Import fail with ResetInProgress while guard is held.
func (k *KeyPairs) GuardResets(guard *ResetGuard) { k.resets = guard }

// Create generates an ed25519 key pair and returns its private key, which
// exists nowhere else afterwards. It takes no idempotency key, because a
// replay would have to store the private key (ADR-0012).
func (k *KeyPairs) Create(ctx context.Context, name string) (pair model.KeyPair, privateKey string, err error) {
	name, err = validateKeyName(name)
	if err != nil {
		return model.KeyPair{}, "", err
	}
	key, privateKey, err := generateSSHKey(name)
	if err != nil {
		return model.KeyPair{}, "", err
	}
	pair, err = k.insert(ctx, name, key, "")
	if err != nil {
		return model.KeyPair{}, "", err
	}
	return pair, privateKey, nil
}

// Import records a public key the learner already has.
func (k *KeyPairs) Import(ctx context.Context, name, publicKey, idempotencyKey string) (model.KeyPair, error) {
	name, err := validateKeyName(name)
	if err != nil {
		return model.KeyPair{}, err
	}
	if err := validateIdempotencyKey(idempotencyKey); err != nil {
		return model.KeyPair{}, err
	}
	key, err := parseSSHPublicKey(publicKey)
	if err != nil {
		return model.KeyPair{}, err
	}
	return k.insert(ctx, name, key, idempotencyKey)
}

func (k *KeyPairs) insert(ctx context.Context, name string, key sshPublicKey, idempotencyKey string) (model.KeyPair, error) {
	const operation = "import-key-pair"
	hash, err := hashPayload(name, key.authorized)
	if err != nil {
		return model.KeyPair{}, err
	}
	id, err := NewID("key-", nil)
	if err != nil {
		return model.KeyPair{}, err
	}
	now := k.now().UTC()
	var result model.KeyPair
	err = k.store.WithTx(ctx, func(tx *store.Tx) error {
		// Checked inside the serialized transaction, so a key pair commits
		// either before reset purges key pairs or not at all.
		if err := k.resets.check(); err != nil {
			return err
		}
		replay, found, err := loadReplay[model.KeyPair](ctx, tx, operation, idempotencyKey, hash, now)
		if err != nil {
			return err
		}
		if found {
			result = replay
			return nil
		}
		if _, err := tx.GetKeyPairByName(ctx, defaultWorkspace, name); err == nil {
			return &Error{Code: "InvalidKeyPair.Duplicate", Status: 409, Message: fmt.Sprintf("key pair %q already exists", name)}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		result = model.KeyPair{ID: id, WorkspaceID: defaultWorkspace, Name: name, KeyType: key.keyType,
			PublicKey: key.line(name), Fingerprint: key.fingerprint, CreatedAt: time.Unix(now.Unix(), 0).UTC()}
		if err := tx.InsertKeyPair(ctx, result); err != nil {
			return err
		}
		if err := tx.AppendEvent(ctx, store.Event{WorkspaceID: defaultWorkspace, ResourceType: "key_pair", ResourceID: id,
			Action: "created", State: "available", Generation: 1, CreatedAt: now.Unix()}); err != nil {
			return err
		}
		return saveReplay(ctx, tx, operation, idempotencyKey, hash, id, result, now)
	})
	if err != nil {
		return model.KeyPair{}, err
	}
	return result, nil
}

// Get reads one key pair by ID.
func (k *KeyPairs) Get(ctx context.Context, id string) (model.KeyPair, error) {
	pair, err := k.store.GetKeyPair(ctx, defaultWorkspace, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.KeyPair{}, keyPairNotFound(id, 404)
	}
	return pair, err
}

// List returns a stable ID-ordered page.
func (k *KeyPairs) List(ctx context.Context, limit int, token string) (KeyPairPage, error) {
	size, err := pageSize(limit)
	if err != nil {
		return KeyPairPage{}, err
	}
	after, err := decodePageToken("key", token)
	if err != nil {
		return KeyPairPage{}, err
	}
	items, err := k.store.ListKeyPairPage(ctx, defaultWorkspace, after, size+1)
	if err != nil {
		return KeyPairPage{}, err
	}
	page := KeyPairPage{Items: items}
	if len(items) > size {
		page.Items = items[:size]
		page.NextPageToken = encodePageToken("key", items[size-1].ID)
	}
	return page, nil
}

// Delete removes a key pair at once and returns what it removed. Instances
// launched with it keep their copy of the public key, as in EC2.
func (k *KeyPairs) Delete(ctx context.Context, id string) (model.KeyPair, error) {
	var pair model.KeyPair
	err := k.store.WithTx(ctx, func(tx *store.Tx) error {
		var err error
		pair, err = tx.GetKeyPair(ctx, defaultWorkspace, id)
		if errors.Is(err, sql.ErrNoRows) {
			return keyPairNotFound(id, 404)
		}
		if err != nil {
			return err
		}
		return tx.DeleteKeyPair(ctx, pair, k.now().UTC())
	})
	if err != nil {
		return model.KeyPair{}, err
	}
	return pair, nil
}

// resolveKeyPair turns a run request's key_name into the key pair to copy.
// Without one the instance authorizes no key, as in EC2.
func resolveKeyPair(ctx context.Context, tx *store.Tx, name string) (model.KeyPair, error) {
	if name == "" {
		return model.KeyPair{}, nil
	}
	pair, err := tx.GetKeyPairByName(ctx, defaultWorkspace, name)
	if errors.Is(err, sql.ErrNoRows) {
		return model.KeyPair{}, keyPairNotFound(name, 400)
	}
	return pair, err
}

// validateKeyName applies EC2's rule that key names are ASCII. The name is
// also the comment of an authorized_keys line, which it must not break.
func validateKeyName(raw string) (string, error) {
	name, err := ValidateName(raw)
	if err != nil {
		return "", err
	}
	for i := range len(name) {
		if name[i] < ' ' || name[i] > '~' {
			return "", invalidParameter("key pair name must have 1 to 255 printable ASCII characters")
		}
	}
	return name, nil
}

// keyPairNotFound is 400 on run, as EC2's RunInstances answers, and 404 on a read.
func keyPairNotFound(ref string, status int) error {
	return &Error{Code: "InvalidKeyPair.NotFound", Status: status, ResourceID: ref,
		Message: fmt.Sprintf("key pair %q does not exist; nephos key-pair list shows the key pairs", ref)}
}
