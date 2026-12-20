package service

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store"
)

// powerChange decides one learner power request from the committed snapshot.
// It returns the intent to record, or ok=false when the request is already
// satisfied and nothing changes (AWS treats repeats as successful no-ops).
type powerChange func(current model.Instance) (intent store.PowerIntent, ok bool, err error)

// Stop asks for a clean shutdown that keeps the root filesystem, ENI and
// private IP. The instance stops holding capacity once it is stopped.
func (s *Instances) Stop(ctx context.Context, id string) (model.Instance, error) {
	return s.changePower(ctx, id, "stopping", func(current model.Instance) (store.PowerIntent, bool, error) {
		if current.StopRequested {
			return store.PowerIntent{}, false, nil
		}
		return store.PowerIntent{Stop: true, State: model.InstanceStopping}, true, nil
	})
}

// Start boots a stopped instance again on the same root and private IP. It
// needs capacity like a launch does.
func (s *Instances) Start(ctx context.Context, id string) (model.Instance, error) {
	return s.changePower(ctx, id, "starting", func(current model.Instance) (store.PowerIntent, bool, error) {
		if !current.StopRequested {
			return store.PowerIntent{}, false, nil
		}
		if current.State == model.InstanceStopping {
			return store.PowerIntent{}, false, incorrectInstanceStateCode(current.ID,
				"instance is still stopping; start it once it is stopped")
		}
		return store.PowerIntent{State: model.InstancePending}, true, nil
	})
}

// Reboot restarts a running instance. Its state stays running, as in AWS,
// and the root and private IP are kept.
func (s *Instances) Reboot(ctx context.Context, id string) (model.Instance, error) {
	return s.changePower(ctx, id, "rebooting", func(current model.Instance) (store.PowerIntent, bool, error) {
		if current.StopRequested || current.State != model.InstanceRunning {
			return store.PowerIntent{}, false, incorrectInstanceStateCode(current.ID,
				"only a running instance can be rebooted; it is "+string(current.State))
		}
		if current.RebootRequested {
			return store.PowerIntent{}, false, nil
		}
		return store.PowerIntent{Reboot: true, State: model.InstanceRunning}, true, nil
	})
}

func (s *Instances) changePower(ctx context.Context, id, action string, decide powerChange) (model.Instance, error) {
	if err := s.resets.check(); err != nil {
		return model.Instance{}, err
	}
	now := s.now().UTC()
	changed := false
	var result model.Instance
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		current, err := tx.GetInstance(ctx, defaultWorkspace, id)
		if errors.Is(err, sql.ErrNoRows) {
			if _, found, err := s.terminated(ctx, tx, id); err != nil {
				return err
			} else if found {
				return incorrectInstanceStateCode(id, "instance is terminated")
			}
			return instanceNotFound(id)
		}
		if err != nil {
			return err
		}
		if current.DeletionRequested {
			return incorrectInstanceStateCode(id, "instance is terminating")
		}
		intent, ok, err := decide(current)
		if err != nil {
			return err
		}
		if !ok {
			result = current
			return nil
		}
		if !intent.Stop {
			if err := s.checkStartCapacity(ctx, tx, current); err != nil {
				return err
			}
		}
		if err := tx.SetInstancePower(ctx, current, intent, now); err != nil {
			return err
		}
		current.Generation++
		current.StopRequested, current.RebootRequested = intent.Stop, intent.Reboot
		current.State, current.StateReason = intent.State, ""
		if err := tx.AppendEvent(ctx, store.Event{WorkspaceID: defaultWorkspace, ResourceType: "instance", ResourceID: id,
			Action: action, State: string(current.State), Generation: current.Generation, CreatedAt: now.Unix()}); err != nil {
			return err
		}
		result, changed = current, true
		return nil
	})
	if err != nil {
		return model.Instance{}, err
	}
	if changed && s.enqueue != nil {
		s.enqueue(id)
	}
	return result, nil
}

// checkStartCapacity applies the launch checks to a start. A reboot keeps
// holding the capacity it already holds, so only a stopped or failed
// instance (neither holds capacity) is checked.
func (s *Instances) checkStartCapacity(ctx context.Context, tx *store.Tx, current model.Instance) error {
	switch current.State {
	case model.InstanceStopped, model.InstanceFailed:
	default:
		return nil
	}
	spec, ok := model.LookupInstanceType(current.InstanceType)
	if !ok {
		return errors.New("stored instance has an unknown type " + current.InstanceType)
	}
	return s.checkCapacity(ctx, tx, spec)
}

// incorrectInstanceStateCode is EC2's IncorrectInstanceState: the action does
// not fit the instance's current state.
func incorrectInstanceStateCode(id, message string) error {
	return &Error{Code: "IncorrectInstanceState", Message: message, ResourceID: id, Status: 409}
}
