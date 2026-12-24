package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store"
)

// RunInstanceInput is one run request. An empty InstanceType selects
// model.DefaultInstanceType; an empty AMI (a name or ami- ID) selects the
// newest model.DefaultAMIName. An empty KeyName launches without an SSH key.
// Zero fields of MetadataOptions select the EC2 API's defaults.
type RunInstanceInput struct {
	Name, SubnetID, InstanceType, AMI, KeyName string
	UserData                                   []byte
	MetadataOptions                            model.MetadataOptions
}

// Capacity bounds what the appliance accepts (ARCHITECTURE §12). Zero
// values disable the matching check, which only unit tests rely on.
type Capacity struct {
	// InstanceMemoryBytes bounds the sum of the memory limits of instances
	// that hold capacity. It is the appliance's memory times
	// DefaultMemoryOvercommit: a limit is a ceiling, not a reservation.
	InstanceMemoryBytes int64
	// MaxInstances caps instances that hold capacity (AWS: InstanceLimitExceeded).
	MaxInstances int
}

// DefaultMemoryOvercommit and DefaultMaxInstances are the ARCHITECTURE §12
// defaults.
const (
	DefaultMemoryOvercommit = 4
	DefaultMaxInstances     = 20
)

// InstancePage is one ID-ordered page of current instance snapshots.
type InstancePage struct {
	Items         []model.Instance
	NextPageToken string
}

// Instances commits lifecycle decisions without kernel or runtime I/O.
type Instances struct {
	store   *store.Store
	enqueue func(string)
	now     func() time.Time
	resets  *ResetGuard
	limits  Capacity
}

// NewInstances wires persistence and optional post-commit acceleration.
func NewInstances(s *store.Store, enqueue func(string), now func() time.Time) *Instances {
	if now == nil {
		now = time.Now
	}
	return &Instances{store: s, enqueue: enqueue, now: now}
}

// GuardResets makes Run fail with ResetInProgress while guard is held.
func (s *Instances) GuardResets(guard *ResetGuard) { s.resets = guard }

// LimitCapacity enables the capacity and quota checks on Run.
func (s *Instances) LimitCapacity(limits Capacity) { s.limits = limits }

// Run atomically reserves the primary ENI, private IP, indexes, event and replay.
func (s *Instances) Run(ctx context.Context, input RunInstanceInput, key string) (model.Instance, error) {
	if err := s.resets.check(); err != nil {
		return model.Instance{}, err
	}
	name, err := ValidateName(input.Name)
	if err != nil {
		return model.Instance{}, err
	}
	if err := validateIdempotencyKey(key); err != nil {
		return model.Instance{}, err
	}
	instanceType := input.InstanceType
	if instanceType == "" {
		instanceType = model.DefaultInstanceType
	}
	spec, ok := model.LookupInstanceType(instanceType)
	if !ok {
		return model.Instance{}, &Error{Code: "InvalidParameterValue", Status: 400,
			Message: fmt.Sprintf("instance type %q is not supported; choose t3.nano, t3.micro, t3.small or t3.medium", instanceType)}
	}
	// The default type keeps the pre-M2 two-field hash, so replays recorded
	// before the upgrade still match.
	hashFields := []string{name, input.SubnetID}
	if instanceType != model.DefaultInstanceType {
		hashFields = append(hashFields, instanceType)
	}
	// The requested AMI, not the resolved one, so a replay after a rebuild
	// still matches; prefixed so it can never read as an instance type.
	if input.AMI != "" {
		hashFields = append(hashFields, "ami:"+input.AMI)
	}
	if input.KeyName != "" {
		hashFields = append(hashFields, "key:"+input.KeyName)
	}
	options, err := resolveMetadataOptions(input.MetadataOptions)
	if err != nil {
		return model.Instance{}, err
	}
	if options != model.DefaultMetadataOptions() {
		hashFields = append(hashFields, fmt.Sprintf("metadata:%s,%s,%d", options.HTTPEndpoint, options.HTTPTokens, options.HTTPPutResponseHopLimit))
	}
	if len(input.UserData) > model.MaxUserDataBytes {
		return model.Instance{}, invalidParameter(fmt.Sprintf("user data is limited to %d bytes before base64 encoding", model.MaxUserDataBytes))
	}
	if len(input.UserData) > 0 {
		hashFields = append(hashFields, fmt.Sprintf("user-data:%x", sha256.Sum256(input.UserData)))
	}
	hash, err := hashPayload(hashFields...)
	if err != nil {
		return model.Instance{}, err
	}
	id, err := NewID("i-", nil)
	if err != nil {
		return model.Instance{}, err
	}
	eniID, err := NewID("eni-", nil)
	if err != nil {
		return model.Instance{}, err
	}
	now := s.now().UTC()
	var result model.Instance
	created := false
	err = s.store.WithTx(ctx, func(tx *store.Tx) error {
		replay, found, err := loadReplay[model.Instance](ctx, tx, "run-instance", key, hash, now)
		if err != nil {
			return err
		}
		if found {
			result = replay
			return nil
		}
		subnet, err := tx.GetSubnet(ctx, defaultWorkspace, input.SubnetID)
		if errors.Is(err, sql.ErrNoRows) {
			return subnetNotFound(input.SubnetID)
		}
		if err != nil {
			return err
		}
		if subnet.DeletionRequested {
			return incorrectInstanceState(subnet.ID, "subnet is being deleted")
		}
		if _, err := tx.GetInstanceByName(ctx, defaultWorkspace, name); err == nil {
			return nameConflict("instance", name)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := s.checkCapacity(ctx, tx, spec); err != nil {
			return err
		}
		ami, err := resolveAMI(ctx, tx, input.AMI)
		if err != nil {
			return err
		}
		keyPair, err := resolveKeyPair(ctx, tx, input.KeyName)
		if err != nil {
			return err
		}
		used, err := tx.ENIAddresses(ctx, subnet.ID)
		if err != nil {
			return err
		}
		address, err := nextPrivateIP(subnet.CIDRBlock, used)
		if errors.Is(err, errAddressExhausted) {
			return &Error{Code: "AddressLimitExceeded", Message: "subnet has no free private addresses", ResourceID: subnet.ID, Status: 409}
		}
		if err != nil {
			return err
		}
		index, err := tx.AllocateIndex(ctx, "instance", id)
		if err != nil {
			return err
		}
		eniIndex, err := tx.AllocateIndex(ctx, "eni", eniID)
		if err != nil {
			return err
		}
		digest := sha256.Sum256([]byte(eniID))
		mac := net.HardwareAddr(digest[:6])
		mac[0] = (mac[0] & 0xfc) | 0x02
		eni := model.ENI{ID: eniID, WorkspaceID: defaultWorkspace, InstanceID: id, SubnetID: subnet.ID,
			ShortIndex: eniIndex, PrivateIP: address, MACAddress: mac.String(), Generation: 1, State: model.StatePending}
		result = model.Instance{ID: id, WorkspaceID: defaultWorkspace, SubnetID: subnet.ID, Name: name, ShortIndex: index,
			InstanceType: spec.Name, AMIID: ami.ID, ImageID: ami.ImageID,
			KeyName: keyPair.Name, PublicKey: keyPair.PublicKey, MetadataOptions: options,
			State: model.InstancePending, Generation: 1, ENI: eni}
		if err := tx.InsertInstanceWithENI(ctx, result, eni, now); err != nil {
			return err
		}
		if len(input.UserData) > 0 {
			if err := tx.InsertUserData(ctx, id, input.UserData); err != nil {
				return err
			}
		}
		if err := tx.AppendEvent(ctx, store.Event{WorkspaceID: defaultWorkspace, ResourceType: "instance", ResourceID: id,
			Action: "created", State: string(result.State), Generation: 1, CreatedAt: now.Unix()}); err != nil {
			return err
		}
		if err := saveReplay(ctx, tx, "run-instance", key, hash, id, result, now); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return model.Instance{}, err
	}
	if created && s.enqueue != nil {
		s.enqueue(result.ID)
	}
	return result, nil
}

// Get reads the committed snapshot by ID, including a terminated instance
// that is still visible.
func (s *Instances) Get(ctx context.Context, id string) (model.Instance, error) {
	result, err := s.store.GetInstance(ctx, defaultWorkspace, id)
	if errors.Is(err, sql.ErrNoRows) {
		result, err = s.store.GetTerminatedInstance(ctx, defaultWorkspace, id, s.visibleSince())
		if errors.Is(err, sql.ErrNoRows) {
			return model.Instance{}, instanceNotFound(id)
		}
	}
	return result, err
}

// visibleSince is the oldest termination time still visible.
func (s *Instances) visibleSince() time.Time {
	return s.now().UTC().Add(-model.TerminatedInstanceRetention)
}

// terminated reports a visible terminated instance inside a transaction, so
// actions on it answer like AWS instead of InvalidInstanceID.NotFound.
func (s *Instances) terminated(ctx context.Context, tx *store.Tx, id string) (model.Instance, bool, error) {
	result, err := tx.GetTerminatedInstance(ctx, defaultWorkspace, id, s.visibleSince())
	if errors.Is(err, sql.ErrNoRows) {
		return model.Instance{}, false, nil
	}
	return result, err == nil, err
}

// List returns a stable ID-ordered page with a resource-specific cursor.
func (s *Instances) List(ctx context.Context, limit int, token string) (InstancePage, error) {
	size, err := pageSize(limit)
	if err != nil {
		return InstancePage{}, err
	}
	after, err := decodePageToken("instance", token)
	if err != nil {
		return InstancePage{}, err
	}
	live, err := s.store.ListInstancePage(ctx, defaultWorkspace, after, size+1)
	if err != nil {
		return InstancePage{}, err
	}
	terminated, err := s.store.ListTerminatedInstancePage(ctx, defaultWorkspace, after, s.visibleSince(), size+1)
	if err != nil {
		return InstancePage{}, err
	}
	items := mergeByID(live, terminated, size+1)
	page := InstancePage{Items: items}
	if len(items) > size {
		page.Items = items[:size]
		page.NextPageToken = encodePageToken("instance", items[size-1].ID)
	}
	return page, nil
}

// mergeByID merges two ID-ordered lists into at most limit items. IDs are
// random and unique across both tables, so no item appears twice.
func mergeByID(a, b []model.Instance, limit int) []model.Instance {
	merged := make([]model.Instance, 0, min(limit, len(a)+len(b)))
	for len(merged) < limit && (len(a) > 0 || len(b) > 0) {
		if len(b) == 0 || (len(a) > 0 && a[0].ID < b[0].ID) {
			merged, a = append(merged, a[0]), a[1:]
		} else {
			merged, b = append(merged, b[0]), b[1:]
		}
	}
	return merged
}

// Terminate records asynchronous deletion intent; the lease is not freed yet.
func (s *Instances) Terminate(ctx context.Context, id string) error {
	_, err := s.TerminateSnapshot(ctx, id)
	return err
}

// TerminateSnapshot returns the committed transitional state even if a worker
// removes the row immediately after this transaction commits.
func (s *Instances) TerminateSnapshot(ctx context.Context, id string) (model.Instance, error) {
	now := s.now().UTC()
	changed := false
	var result model.Instance
	err := s.store.WithTx(ctx, func(tx *store.Tx) error {
		current, err := tx.GetInstance(ctx, defaultWorkspace, id)
		if errors.Is(err, sql.ErrNoRows) {
			// Terminating a terminated instance succeeds without change, as in AWS.
			gone, found, err := s.terminated(ctx, tx, id)
			if err != nil {
				return err
			}
			if !found {
				return instanceNotFound(id)
			}
			result = gone
			return nil
		}
		if err != nil {
			return err
		}
		if current.DeletionRequested {
			result = current
			return nil
		}
		if err := tx.MarkInstanceTerminating(ctx, defaultWorkspace, id, now); err != nil {
			return err
		}
		if err := tx.AppendEvent(ctx, store.Event{WorkspaceID: defaultWorkspace, ResourceType: "instance", ResourceID: id,
			Action: "terminating", State: string(model.InstanceShuttingDown), Generation: current.Generation + 1, CreatedAt: now.Unix()}); err != nil {
			return err
		}
		current.DeletionRequested = true
		current.Generation++
		current.State = model.InstanceShuttingDown
		current.StateReason = ""
		result = current
		changed = true
		return nil
	})
	if err == nil && changed && s.enqueue != nil {
		s.enqueue(id)
	}
	return result, err
}

func instanceNotFound(id string) error {
	return &Error{Code: "InvalidInstanceID.NotFound", Message: "instance does not exist", ResourceID: id, Status: 404}
}

func incorrectInstanceState(id, message string) error {
	return &Error{Code: "IncorrectState", Message: message, ResourceID: id, Status: 409}
}

// checkCapacity runs inside the run transaction, so concurrent launches see
// each other's reservations and can never jointly overcommit the appliance.
func (s *Instances) checkCapacity(ctx context.Context, tx *store.Tx, spec model.InstanceTypeSpec) error {
	if s.limits.InstanceMemoryBytes == 0 && s.limits.MaxInstances == 0 {
		return nil
	}
	types, err := tx.CapacityInstanceTypes(ctx, defaultWorkspace)
	if err != nil {
		return err
	}
	if s.limits.MaxInstances > 0 && len(types) >= s.limits.MaxInstances {
		return &Error{Code: "InstanceLimitExceeded", Status: 400,
			Message: fmt.Sprintf("you have reached the limit of %d instances; stop or terminate one first", s.limits.MaxInstances)}
	}
	if s.limits.InstanceMemoryBytes == 0 {
		return nil
	}
	used := spec.MemoryBytes
	for _, name := range types {
		held, ok := model.LookupInstanceType(name)
		if !ok {
			return fmt.Errorf("stored instance has unknown type %q", name)
		}
		used += held.MemoryBytes
	}
	if available := s.limits.InstanceMemoryBytes; used > available {
		return &Error{Code: "InsufficientInstanceCapacity", Status: 503,
			Message: fmt.Sprintf("instances on this appliance may hold %d MiB of memory in total and %d MiB is already allocated; a %s needs %d MiB. Stop or terminate an instance, choose a smaller instance type, or give the appliance more memory with nephos up --memory",
				available>>20, (used-spec.MemoryBytes)>>20, spec.Name, spec.MemoryBytes>>20)}
	}
	return nil
}
