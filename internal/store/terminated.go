package store

import (
	"context"
	"fmt"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store/sqlc"
)

func terminatedFromRow(row sqlc.TerminatedInstance) model.Instance {
	return model.Instance{ID: row.ID, WorkspaceID: row.WorkspaceID, Name: row.Name, InstanceType: row.InstanceType, AMIID: row.AmiID.String, KeyName: row.KeyName,
		State: model.InstanceTerminated, Generation: row.Generation, ObservedGeneration: row.Generation}
}

// GetTerminatedInstance reads a terminated record still visible at notBefore.
func (s *Store) GetTerminatedInstance(ctx context.Context, workspaceID, id string, notBefore time.Time) (model.Instance, error) {
	row, err := sqlc.New(s.db).GetTerminatedInstance(ctx, sqlc.GetTerminatedInstanceParams{ID: id, WorkspaceID: workspaceID, TerminatedAt: notBefore.Unix()})
	if err != nil {
		return model.Instance{}, fmt.Errorf("get terminated instance %s: %w", id, err)
	}
	return terminatedFromRow(row), nil
}

// GetTerminatedInstance reads a visible terminated record within the transaction.
func (tx *Tx) GetTerminatedInstance(ctx context.Context, workspaceID, id string, notBefore time.Time) (model.Instance, error) {
	row, err := tx.q.GetTerminatedInstance(ctx, sqlc.GetTerminatedInstanceParams{ID: id, WorkspaceID: workspaceID, TerminatedAt: notBefore.Unix()})
	if err != nil {
		return model.Instance{}, fmt.Errorf("get terminated instance %s: %w", id, err)
	}
	return terminatedFromRow(row), nil
}

// ListTerminatedInstancePage reads an ID-ordered page of visible terminated records.
func (s *Store) ListTerminatedInstancePage(ctx context.Context, workspaceID, afterID string, notBefore time.Time, limit int) ([]model.Instance, error) {
	rows, err := sqlc.New(s.db).ListTerminatedInstancePage(ctx, sqlc.ListTerminatedInstancePageParams{
		WorkspaceID: workspaceID, ID: afterID, TerminatedAt: notBefore.Unix(), Limit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list terminated instances: %w", err)
	}
	items := make([]model.Instance, 0, len(rows))
	for i := range rows {
		items = append(items, terminatedFromRow(rows[i]))
	}
	return items, nil
}

// PurgeTerminatedInstances deletes terminated records that became invisible
// before the cutoff, each with its final "deleted" event, and reports how many.
func (s *Store) PurgeTerminatedInstances(ctx context.Context, workspaceID string, before time.Time) (int, error) {
	purged := 0
	for {
		count := 0
		err := s.WithTx(ctx, func(tx *Tx) error {
			rows, err := tx.q.ListExpiredTerminatedInstances(ctx, sqlc.ListExpiredTerminatedInstancesParams{
				WorkspaceID: workspaceID, TerminatedAt: before.Unix(), Limit: 100})
			if err != nil {
				return fmt.Errorf("list expired terminated instances: %w", err)
			}
			now := time.Now().UTC().Unix()
			for i := range rows {
				row := &rows[i]
				if err := tx.q.DeleteTerminatedInstance(ctx, sqlc.DeleteTerminatedInstanceParams{ID: row.ID, WorkspaceID: row.WorkspaceID}); err != nil {
					return fmt.Errorf("purge terminated instance %s: %w", row.ID, err)
				}
				if err := tx.AppendEvent(ctx, Event{WorkspaceID: row.WorkspaceID, ResourceType: "instance", ResourceID: row.ID,
					Action: "deleted", State: "deleted", Generation: row.Generation, CreatedAt: now}); err != nil {
					return err
				}
			}
			count = len(rows)
			return nil
		})
		if err != nil {
			return purged, err
		}
		purged += count
		if count < 100 {
			return purged, nil
		}
	}
}
