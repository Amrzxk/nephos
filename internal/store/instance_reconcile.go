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

func sameInstanceDecision(current, snapshot model.Instance) bool {
	return current.ID == snapshot.ID && current.WorkspaceID == snapshot.WorkspaceID &&
		current.Generation == snapshot.Generation && current.DeletionRequested == snapshot.DeletionRequested &&
		current.SubnetID == snapshot.SubnetID && current.ShortIndex == snapshot.ShortIndex &&
		current.RuntimeID == snapshot.RuntimeID && current.ENI.ID == snapshot.ENI.ID &&
		current.ENI.ShortIndex == snapshot.ENI.ShortIndex && current.ENI.PrivateIP == snapshot.ENI.PrivateIP && current.ENI.MACAddress == snapshot.ENI.MACAddress
}

// RetainTerminatingRuntimeID makes a create/terminate race recoverable if
// immediate runtime teardown fails. It never changes a live generation.
func (s *Store) RetainTerminatingRuntimeID(ctx context.Context, instanceID, runtimeID string) error {
	if runtimeID == "" {
		return fmt.Errorf("cannot retain an empty runtime ID")
	}
	count, err := sqlc.New(s.db).RetainTerminatingRuntimeID(ctx, sqlc.RetainTerminatingRuntimeIDParams{RuntimeID: sql.NullString{String: runtimeID, Valid: true}, ID: instanceID})
	if err != nil {
		return fmt.Errorf("retain terminating runtime %s: %w", instanceID, err)
	}
	if count != 1 {
		return ErrStaleSnapshot
	}
	return nil
}

// RecordInstance commits a generation-checked observed lifecycle status and event.
func (s *Store) RecordInstance(ctx context.Context, snapshot model.Instance, status model.InstanceState, reason string, observed bool) error {
	switch {
	case status == model.InstanceFailed && !observed:
	case status == model.InstanceRunning && observed && snapshot.RuntimeID != "" && !snapshot.DeletionRequested && !snapshot.StopRequested:
	case status == model.InstanceStopped && observed && !snapshot.DeletionRequested && snapshot.StopRequested:
	default:
		return fmt.Errorf("cannot record instance %s as %s (observed=%t)", snapshot.ID, status, observed)
	}
	return s.WithTx(ctx, func(tx *Tx) error {
		current, err := tx.GetInstance(ctx, snapshot.WorkspaceID, snapshot.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrStaleSnapshot
		}
		if err != nil {
			return err
		}
		if !sameInstanceDecision(current, snapshot) {
			return ErrStaleSnapshot
		}
		generation := current.ObservedGeneration
		// Only an observed running root proves the instance was provisioned;
		// stopping a never-created instance leaves nothing to retain.
		provisioned := int64(0)
		if current.Provisioned || (observed && status == model.InstanceRunning) {
			provisioned = 1
		}
		// Observing the converged generation serves any reboot request at
		// that generation; a later request bumps the generation again.
		reboot := current.RebootRequested
		if observed {
			generation = current.Generation
			reboot = false
		}
		if current.State == status && current.StateReason == reason && current.ObservedGeneration == generation &&
			current.Provisioned == (provisioned != 0) && current.RebootRequested == reboot {
			return nil
		}
		now := time.Now().UTC().Unix()
		if err := tx.q.UpdateInstanceStatus(ctx, sqlc.UpdateInstanceStatusParams{State: string(status), StateReason: reason,
			ObservedGeneration: generation, UpdatedAt: now, Provisioned: provisioned, RebootRequested: boolInt(reboot),
			ID: current.ID, WorkspaceID: current.WorkspaceID}); err != nil {
			return fmt.Errorf("record instance %s status: %w", current.ID, err)
		}
		if !current.DeletionRequested {
			eniState := model.StateFailed
			eniGeneration := current.ENI.ObservedGeneration
			if observed {
				eniState = model.StateAvailable
				eniGeneration = current.ENI.Generation
			}
			if err := tx.q.UpdateInstanceENIStatus(ctx, sqlc.UpdateInstanceENIStatusParams{State: string(eniState),
				StateReason: reason, ObservedGeneration: eniGeneration, UpdatedAt: now,
				ID: current.ENI.ID, WorkspaceID: current.WorkspaceID}); err != nil {
				return fmt.Errorf("record ENI %s status: %w", current.ENI.ID, err)
			}
		}
		return tx.AppendEvent(ctx, Event{WorkspaceID: current.WorkspaceID, ResourceType: "instance", ResourceID: current.ID,
			Action: "status", State: string(status), Generation: current.Generation, Message: reason, CreatedAt: now})
	})
}

// FinishInstanceTermination releases its lease only after owned runtime and ENI
// teardown, and keeps a terminated record without any of the released resources.
func (s *Store) FinishInstanceTermination(ctx context.Context, snapshot model.Instance) error {
	return s.WithTx(ctx, func(tx *Tx) error {
		current, err := tx.GetInstance(ctx, snapshot.WorkspaceID, snapshot.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrStaleSnapshot
		}
		if err != nil {
			return err
		}
		if !sameInstanceDecision(current, snapshot) || !current.DeletionRequested {
			return ErrStaleSnapshot
		}
		if err := tx.q.DeleteInstanceENI(ctx, sqlc.DeleteInstanceENIParams{ID: current.ENI.ID, WorkspaceID: current.WorkspaceID}); err != nil {
			return fmt.Errorf("delete ENI %s row: %w", current.ENI.ID, err)
		}
		if err := tx.q.DeleteInstance(ctx, sqlc.DeleteInstanceParams{ID: current.ID, WorkspaceID: current.WorkspaceID}); err != nil {
			return fmt.Errorf("delete instance %s row: %w", current.ID, err)
		}
		// The record stays visible as terminated until it expires; the
		// "deleted" event follows when it is purged.
		now := time.Now().UTC().Unix()
		if err := tx.q.InsertTerminatedInstance(ctx, sqlc.InsertTerminatedInstanceParams{ID: current.ID, WorkspaceID: current.WorkspaceID,
			Name: current.Name, InstanceType: current.InstanceType, AmiID: sql.NullString{String: current.AMIID, Valid: current.AMIID != ""},
			KeyName: current.KeyName, Generation: current.Generation, TerminatedAt: now}); err != nil {
			return fmt.Errorf("record terminated instance %s: %w", current.ID, err)
		}
		return tx.AppendEvent(ctx, Event{WorkspaceID: current.WorkspaceID, ResourceType: "instance", ResourceID: current.ID,
			Action: "status", State: string(model.InstanceTerminated), Generation: current.Generation, CreatedAt: now})
	})
}

// PowerIntent is one learner stop, start or reboot request.
type PowerIntent struct {
	Stop, Reboot bool
	State        model.InstanceState
}

// SetInstancePower records a power request against the exact generation the
// caller validated, so a concurrent request or termination makes it stale.
func (tx *Tx) SetInstancePower(ctx context.Context, snapshot model.Instance, intent PowerIntent, now time.Time) error {
	count, err := tx.q.SetInstancePower(ctx, sqlc.SetInstancePowerParams{StopRequested: boolInt(intent.Stop),
		RebootRequested: boolInt(intent.Reboot), State: string(intent.State), UpdatedAt: now.Unix(),
		ID: snapshot.ID, WorkspaceID: snapshot.WorkspaceID, Generation: snapshot.Generation})
	if err != nil {
		return fmt.Errorf("set instance %s power: %w", snapshot.ID, err)
	}
	if count != 1 {
		return ErrStaleSnapshot
	}
	return nil
}

func boolInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
