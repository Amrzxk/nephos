package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store/sqlc"
)

func keyPairFromRow(row sqlc.KeyPair) model.KeyPair {
	return model.KeyPair{ID: row.ID, WorkspaceID: row.WorkspaceID, Name: row.Name, KeyType: row.KeyType,
		PublicKey: row.PublicKey, Fingerprint: row.Fingerprint, CreatedAt: time.Unix(row.CreatedAt, 0).UTC()}
}

// InsertKeyPair records a key pair's public half.
func (tx *Tx) InsertKeyPair(ctx context.Context, pair model.KeyPair) error {
	if err := tx.q.InsertKeyPair(ctx, sqlc.InsertKeyPairParams{ID: pair.ID, WorkspaceID: pair.WorkspaceID, Name: pair.Name,
		KeyType: pair.KeyType, PublicKey: pair.PublicKey, Fingerprint: pair.Fingerprint, CreatedAt: pair.CreatedAt.Unix()}); err != nil {
		return fmt.Errorf("insert key pair %s: %w", pair.ID, err)
	}
	return nil
}

// GetKeyPair reads one key pair by ID.
func (s *Store) GetKeyPair(ctx context.Context, workspaceID, id string) (model.KeyPair, error) {
	row, err := sqlc.New(s.db).GetKeyPair(ctx, sqlc.GetKeyPairParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		return model.KeyPair{}, fmt.Errorf("get key pair %s: %w", id, err)
	}
	return keyPairFromRow(row), nil
}

// GetKeyPair reads one key pair by ID within the transaction.
func (tx *Tx) GetKeyPair(ctx context.Context, workspaceID, id string) (model.KeyPair, error) {
	row, err := tx.q.GetKeyPair(ctx, sqlc.GetKeyPairParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		return model.KeyPair{}, fmt.Errorf("get key pair %s: %w", id, err)
	}
	return keyPairFromRow(row), nil
}

// GetKeyPairByName resolves a case-sensitive workspace name.
func (tx *Tx) GetKeyPairByName(ctx context.Context, workspaceID, name string) (model.KeyPair, error) {
	row, err := tx.q.GetKeyPairByName(ctx, sqlc.GetKeyPairByNameParams{WorkspaceID: workspaceID, Name: name})
	if err != nil {
		return model.KeyPair{}, fmt.Errorf("get key pair name %q: %w", name, err)
	}
	return keyPairFromRow(row), nil
}

// ListKeyPairPage reads an ID-ordered page of key pairs.
func (s *Store) ListKeyPairPage(ctx context.Context, workspaceID, afterID string, limit int) ([]model.KeyPair, error) {
	rows, err := sqlc.New(s.db).ListKeyPairPage(ctx, sqlc.ListKeyPairPageParams{WorkspaceID: workspaceID, ID: afterID, Limit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list key pairs: %w", err)
	}
	items := make([]model.KeyPair, 0, len(rows))
	for i := range rows {
		items = append(items, keyPairFromRow(rows[i]))
	}
	return items, nil
}

// DeleteKeyPair removes a key pair and records its event. Instances keep the
// public key they launched with.
func (tx *Tx) DeleteKeyPair(ctx context.Context, pair model.KeyPair, now time.Time) error {
	count, err := tx.q.DeleteKeyPair(ctx, sqlc.DeleteKeyPairParams{ID: pair.ID, WorkspaceID: pair.WorkspaceID})
	if err != nil {
		return fmt.Errorf("delete key pair %s: %w", pair.ID, err)
	}
	if count != 1 {
		return fmt.Errorf("delete key pair %s: %w", pair.ID, sql.ErrNoRows)
	}
	return tx.AppendEvent(ctx, Event{WorkspaceID: pair.WorkspaceID, ResourceType: "key_pair", ResourceID: pair.ID,
		Action: "deleted", State: "deleted", Generation: 1, CreatedAt: now.Unix()})
}

// PurgeKeyPairs deletes every key pair of a workspace, for reset, in one
// transaction, and reports how many there were.
func (s *Store) PurgeKeyPairs(ctx context.Context, workspaceID string, now time.Time) (int, error) {
	purged := 0
	err := s.WithTx(ctx, func(tx *Tx) error {
		const pageSize = 100
		for {
			rows, err := tx.q.ListKeyPairPage(ctx, sqlc.ListKeyPairPageParams{WorkspaceID: workspaceID, Limit: pageSize})
			if err != nil {
				return fmt.Errorf("list key pairs to purge: %w", err)
			}
			for i := range rows {
				if err := tx.DeleteKeyPair(ctx, keyPairFromRow(rows[i]), now); err != nil {
					return err
				}
			}
			purged += len(rows)
			if len(rows) < pageSize {
				return nil
			}
		}
	})
	if err != nil {
		return 0, err
	}
	return purged, nil
}
