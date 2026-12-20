package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store/sqlc"
)

func amiFromRow(row sqlc.Ami) model.AMI {
	return model.AMI{ID: row.ID, Name: row.Name, Description: row.Description, ImageID: row.ImageID, CreatedAt: time.Unix(row.CreatedAt, 0).UTC()}
}

// RegisterAMIs records the AMIs the appliance ships, keeping every earlier
// build so instances keep the AMI they launched from. M1 instances that never
// got a root launch from the newest AMI named defaultName; instances with a
// root keep theirs and stay without an AMI. It returns the registered AMIs.
func (s *Store) RegisterAMIs(ctx context.Context, amis []model.AMI, defaultName string, now time.Time) ([]model.AMI, error) {
	registered := make([]model.AMI, 0, len(amis))
	err := s.WithTx(ctx, func(tx *Tx) error {
		for i := range amis {
			ami := amis[i]
			if !model.ValidImageID(ami.ImageID) || ami.Name == "" {
				return fmt.Errorf("register AMI %q: invalid name or image ID", ami.Name)
			}
			if err := tx.q.InsertAMI(ctx, sqlc.InsertAMIParams{ID: model.AMIIDFor(ami.ImageID), Name: ami.Name,
				Description: ami.Description, ImageID: ami.ImageID, CreatedAt: now.Unix()}); err != nil {
				return fmt.Errorf("register AMI %s: %w", ami.Name, err)
			}
			row, err := tx.q.GetAMIByImageID(ctx, ami.ImageID)
			if err != nil {
				return fmt.Errorf("read registered AMI %s: %w", ami.Name, err)
			}
			registered = append(registered, amiFromRow(row))
		}
		newest, err := tx.q.GetNewestAMIByName(ctx, defaultName)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find default AMI %s: %w", defaultName, err)
		}
		if _, err := tx.q.AdoptUnprovisionedInstances(ctx, sql.NullString{String: newest.ID, Valid: true}); err != nil {
			return fmt.Errorf("assign the default AMI to unlaunched M1 instances: %w", err)
		}
		return nil
	})
	return registered, err
}

// GetAMI reads one AMI by ID.
func (tx *Tx) GetAMI(ctx context.Context, id string) (model.AMI, error) {
	row, err := tx.q.GetAMI(ctx, id)
	if err != nil {
		return model.AMI{}, fmt.Errorf("get AMI %s: %w", id, err)
	}
	return amiFromRow(row), nil
}

// GetAMI reads one AMI by ID.
func (s *Store) GetAMI(ctx context.Context, id string) (model.AMI, error) {
	row, err := sqlc.New(s.db).GetAMI(ctx, id)
	if err != nil {
		return model.AMI{}, fmt.Errorf("get AMI %s: %w", id, err)
	}
	return amiFromRow(row), nil
}

// NewestAMI resolves an AMI name to its newest build.
func (tx *Tx) NewestAMI(ctx context.Context, name string) (model.AMI, error) {
	row, err := tx.q.GetNewestAMIByName(ctx, name)
	if err != nil {
		return model.AMI{}, fmt.Errorf("find AMI %q: %w", name, err)
	}
	return amiFromRow(row), nil
}

// ListAMIPage reads an ID-ordered page of AMIs.
func (s *Store) ListAMIPage(ctx context.Context, afterID string, limit int) ([]model.AMI, error) {
	rows, err := sqlc.New(s.db).ListAMIPage(ctx, sqlc.ListAMIPageParams{ID: afterID, Limit: int64(limit)})
	if err != nil {
		return nil, fmt.Errorf("list AMIs: %w", err)
	}
	items := make([]model.AMI, 0, len(rows))
	for i := range rows {
		items = append(items, amiFromRow(rows[i]))
	}
	return items, nil
}
