package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store/sqlc"
)

// InsertUserData stores an instance's user data. Deleting the instance
// deletes it.
func (tx *Tx) InsertUserData(ctx context.Context, instanceID string, data []byte) error {
	if err := tx.q.InsertInstanceUserData(ctx, sqlc.InsertInstanceUserDataParams{InstanceID: instanceID, Data: data}); err != nil {
		return fmt.Errorf("insert user data of instance %s: %w", instanceID, err)
	}
	return nil
}

// UserData reads the user data an instance launched with. It is an error to
// ask for user data that InstanceMetadata.HasUserData says is absent.
func (s *Store) UserData(ctx context.Context, instanceID string) ([]byte, error) {
	data, err := sqlc.New(s.db).GetInstanceUserData(ctx, instanceID)
	if err != nil {
		return nil, fmt.Errorf("get user data of instance %s: %w", instanceID, err)
	}
	return data, nil
}

// MetadataByAddress finds the instance that holds a private address in a VPC.
// Subnets of one VPC never overlap, so at most one instance does.
func (s *Store) MetadataByAddress(ctx context.Context, vpcID string, address netip.Addr) (model.InstanceMetadata, bool, error) {
	var metadata model.InstanceMetadata
	err := s.WithTx(ctx, func(tx *Tx) error {
		row, err := tx.q.GetInstanceMetadataByAddress(ctx, sqlc.GetInstanceMetadataByAddressParams{VpcID: vpcID, PrivateIp: address.String()})
		if err != nil {
			return fmt.Errorf("find instance at %s in %s: %w", address, vpcID, err)
		}
		instance, err := tx.GetInstance(ctx, row.WorkspaceID, row.ID)
		if err != nil {
			return err
		}
		metadata = model.InstanceMetadata{Instance: instance, VPCID: vpcID, VPCCIDRBlock: row.VpcCidrBlock,
			SubnetCIDRBlock: row.SubnetCidrBlock, AvailabilityZone: row.AvailabilityZone,
			CreatedAt: time.Unix(row.CreatedAt, 0).UTC(), HasUserData: row.HasUserData}
		return nil
	})
	if errors.Is(err, sql.ErrNoRows) {
		return model.InstanceMetadata{}, false, nil
	}
	return metadata, err == nil, err
}
