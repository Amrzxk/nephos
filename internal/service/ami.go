package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store"
)

// AMIPage is one ID-ordered page of AMIs.
type AMIPage struct {
	Items         []model.AMI
	NextPageToken string
}

// AMIs reads the launchable images the appliance registered at startup.
type AMIs struct{ store *store.Store }

// NewAMIs wires AMI reads.
func NewAMIs(s *store.Store) *AMIs { return &AMIs{store: s} }

// Get reads one AMI by ID.
func (a *AMIs) Get(ctx context.Context, id string) (model.AMI, error) {
	ami, err := a.store.GetAMI(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.AMI{}, amiNotFound(id, 404)
	}
	return ami, err
}

// List returns a stable ID-ordered page.
func (a *AMIs) List(ctx context.Context, limit int, token string) (AMIPage, error) {
	size, err := pageSize(limit)
	if err != nil {
		return AMIPage{}, err
	}
	after, err := decodePageToken("ami", token)
	if err != nil {
		return AMIPage{}, err
	}
	items, err := a.store.ListAMIPage(ctx, after, size+1)
	if err != nil {
		return AMIPage{}, err
	}
	page := AMIPage{Items: items}
	if len(items) > size {
		page.Items = items[:size]
		page.NextPageToken = encodePageToken("ami", items[size-1].ID)
	}
	return page, nil
}

// resolveAMI turns a run request's ami (an ami- ID or a name, which selects
// the newest build) into an AMI. An empty request selects the default; if no
// AMI is registered at all, as in a daemon started without its manifest, the
// instance has none and the runtime refuses to create it.
func resolveAMI(ctx context.Context, tx *store.Tx, requested string) (model.AMI, error) {
	if requested == "" {
		ami, err := tx.NewestAMI(ctx, model.DefaultAMIName)
		if errors.Is(err, sql.ErrNoRows) {
			return model.AMI{}, nil
		}
		return ami, err
	}
	var ami model.AMI
	var err error
	if strings.HasPrefix(requested, "ami-") {
		ami, err = tx.GetAMI(ctx, requested)
	} else {
		ami, err = tx.NewestAMI(ctx, requested)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return model.AMI{}, amiNotFound(requested, 400)
	}
	return ami, err
}

// amiNotFound is 400 on run, as EC2's RunInstances answers, and 404 on a read.
func amiNotFound(ref string, status int) error {
	return &Error{Code: "InvalidAMIID.NotFound", Status: status, ResourceID: ref,
		Message: fmt.Sprintf("AMI %q does not exist; nephos ami list shows the available AMIs", ref)}
}
