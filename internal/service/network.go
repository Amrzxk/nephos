package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store"
)

const defaultWorkspace = "default"

// CreateVPCInput is the M1 subset of a VPC create request.
type CreateVPCInput struct {
	Name      string
	CIDRBlock string
	DNS       VPCDNSInput
}

// VPCDNSInput holds the requested DNS attributes of a VPC. A nil field keeps
// the current value, or on create takes AWS's default: DNS support on, DNS
// hostnames off.
type VPCDNSInput struct {
	EnableDNSSupport   *bool
	EnableDNSHostnames *bool
}

func (input VPCDNSInput) apply(vpc *model.VPC) error {
	if input.EnableDNSSupport != nil {
		vpc.EnableDNSSupport = *input.EnableDNSSupport
	}
	if input.EnableDNSHostnames != nil {
		vpc.EnableDNSHostnames = *input.EnableDNSHostnames
		if vpc.EnableDNSHostnames && !vpc.EnableDNSSupport {
			return &Error{Code: "InvalidParameterCombination", Status: 400, ResourceID: vpc.ID,
				Message: "enable_dns_hostnames can only be enabled while enable_dns_support is true"}
		}
	}
	return nil
}

// CreateSubnetInput is the M1 subset of a subnet create request.
type CreateSubnetInput struct {
	Name             string
	VPCID            string
	CIDRBlock        string
	AvailabilityZone string
}

// Network validates VPC/subnet requests and atomically records desired state.
// It never mutates the kernel; a post-commit enqueue only accelerates the
// level-triggered reconciler, whose sweep also repairs missed enqueues.
type Network struct {
	store   *store.Store
	enqueue func(string)
	now     func() time.Time
	resets  *ResetGuard
}

// NewNetwork wires persistence, post-commit enqueue, and an injectable clock.
func NewNetwork(s *store.Store, enqueue func(string), now func() time.Time) *Network {
	if now == nil {
		now = time.Now
	}
	return &Network{store: s, enqueue: enqueue, now: now}
}

// GuardResets makes creates fail with ResetInProgress while guard is held.
func (n *Network) GuardResets(guard *ResetGuard) { n.resets = guard }

// CreateVPC records a pending VPC and event atomically, then enqueues it.
func (n *Network) CreateVPC(ctx context.Context, input CreateVPCInput, key string) (model.VPC, error) {
	if err := n.resets.check(); err != nil {
		return model.VPC{}, err
	}
	name, err := ValidateName(input.Name)
	if err != nil {
		return model.VPC{}, err
	}
	cidr, err := ParseCIDR(input.CIDRBlock)
	if err != nil {
		return model.VPC{}, err
	}
	if Overlaps(cidr, model.LinkLocalRange) {
		return model.VPC{}, &Error{Code: "InvalidVpc.Range", Status: 400,
			Message: fmt.Sprintf("CIDR block %s overlaps %s, which is reserved for the instance metadata service", cidr, model.LinkLocalRange)}
	}
	if err := validateIdempotencyKey(key); err != nil {
		return model.VPC{}, err
	}
	desired := model.VPC{WorkspaceID: defaultWorkspace, Name: name, CIDRBlock: cidr,
		EnableDNSSupport: true, State: model.StatePending, Generation: 1}
	if err := input.DNS.apply(&desired); err != nil {
		return model.VPC{}, err
	}
	fields := []string{name, cidr.String()}
	// Hashed only when set, so a request from before these attributes existed
	// still matches its recorded result.
	if input.DNS.EnableDNSSupport != nil || input.DNS.EnableDNSHostnames != nil {
		fields = append(fields, fmt.Sprintf("dns:%t/%t", desired.EnableDNSSupport, desired.EnableDNSHostnames))
	}
	hash, err := hashPayload(fields...)
	if err != nil {
		return model.VPC{}, err
	}
	id, err := NewID("vpc-", nil)
	if err != nil {
		return model.VPC{}, err
	}
	now := n.now().UTC()
	var result model.VPC
	created := false
	err = n.store.WithTx(ctx, func(tx *store.Tx) error {
		replay, found, err := loadReplay[model.VPC](ctx, tx, "create-vpc", key, hash, now)
		if err != nil {
			return err
		}
		if found {
			result = replay
			return nil
		}
		if _, err := tx.GetVPCByName(ctx, defaultWorkspace, name); err == nil {
			return nameConflict("VPC", name)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		shortIndex, err := tx.AllocateIndex(ctx, "vpc", id)
		if err != nil {
			return err
		}
		result = desired
		result.ID, result.ShortIndex = id, shortIndex
		if err := tx.InsertVPC(ctx, result, now.Unix()); err != nil {
			if store.IsUniqueViolation(err) {
				return nameConflict("VPC", name)
			}
			return err
		}
		if err := tx.AppendEvent(ctx, store.Event{
			WorkspaceID: defaultWorkspace, ResourceType: "vpc", ResourceID: id,
			Action: "created", State: string(result.State), Generation: 1, CreatedAt: now.Unix(),
		}); err != nil {
			return err
		}
		if err := saveReplay(ctx, tx, "create-vpc", key, hash, id, result, now); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return model.VPC{}, err
	}
	if created && n.enqueue != nil {
		n.enqueue(result.ID)
	}
	return result, nil
}

// GetVPC returns the current persisted VPC snapshot by ID.
func (n *Network) GetVPC(ctx context.Context, id string) (model.VPC, error) {
	vpc, err := n.store.GetVPC(ctx, defaultWorkspace, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.VPC{}, vpcNotFound(id)
	}
	return vpc, err
}

// ListVPCs returns one stable ID-ordered page of VPCs.
func (n *Network) ListVPCs(ctx context.Context, limit int, token string) ([]model.VPC, string, error) {
	size, err := pageSize(limit)
	if err != nil {
		return nil, "", err
	}
	afterID, err := decodePageToken("vpc", token)
	if err != nil {
		return nil, "", err
	}
	items, err := n.store.ListVPCPage(ctx, defaultWorkspace, afterID, size+1)
	if err != nil {
		return nil, "", err
	}
	if len(items) <= size {
		return items, "", nil
	}
	next := encodePageToken("vpc", items[size-1].ID)
	return items[:size], next, nil
}

// ModifyVPC changes a VPC's DNS attributes, effective with the next query.
func (n *Network) ModifyVPC(ctx context.Context, id string, input VPCDNSInput) (model.VPC, error) {
	if input.EnableDNSSupport == nil && input.EnableDNSHostnames == nil {
		return model.VPC{}, &Error{Code: "MissingParameter", Status: 400, ResourceID: id,
			Message: "set enable_dns_support, enable_dns_hostnames or both"}
	}
	now := n.now().UTC()
	var result model.VPC
	err := n.store.WithTx(ctx, func(tx *store.Tx) error {
		current, err := tx.GetVPC(ctx, defaultWorkspace, id)
		if errors.Is(err, sql.ErrNoRows) {
			return vpcNotFound(id)
		}
		if err != nil {
			return err
		}
		if current.DeletionRequested {
			return dependencyViolation(id, "VPC is deleting")
		}
		result = current
		if err := input.apply(&result); err != nil {
			return err
		}
		if result == current {
			return nil
		}
		if result, err = tx.UpdateVPCDNS(ctx, result, now.Unix()); err != nil {
			return err
		}
		return tx.AppendEvent(ctx, store.Event{
			WorkspaceID: defaultWorkspace, ResourceType: "vpc", ResourceID: id,
			Action: "modified", State: string(result.State), Generation: result.Generation,
			CreatedAt: now.Unix(),
		})
	})
	return result, err
}

// DeleteVPC validates dependencies and requests asynchronous teardown.
func (n *Network) DeleteVPC(ctx context.Context, id string) (model.VPC, error) {
	now := n.now().UTC()
	var result model.VPC
	changed := false
	err := n.store.WithTx(ctx, func(tx *store.Tx) error {
		vpc, err := tx.GetVPC(ctx, defaultWorkspace, id)
		if errors.Is(err, sql.ErrNoRows) {
			return vpcNotFound(id)
		}
		if err != nil {
			return err
		}
		children, err := tx.ListSubnetsByVPC(ctx, id)
		if err != nil {
			return err
		}
		if len(children) != 0 {
			return dependencyViolation(id, "VPC still has subnets")
		}
		if vpc.DeletionRequested {
			result = vpc
			return nil
		}
		result, err = tx.MarkVPCDeleting(ctx, defaultWorkspace, id, now.Unix())
		if err != nil {
			return err
		}
		if err := tx.AppendEvent(ctx, store.Event{
			WorkspaceID: defaultWorkspace, ResourceType: "vpc", ResourceID: id,
			Action: "deleting", State: string(result.State), Generation: result.Generation,
			CreatedAt: now.Unix(),
		}); err != nil {
			return err
		}
		changed = true
		return nil
	})
	if err != nil {
		return model.VPC{}, err
	}
	if changed && n.enqueue != nil {
		n.enqueue(id)
	}
	return result, nil
}

// CreateSubnet validates its VPC and siblings inside one transaction.
func (n *Network) CreateSubnet(ctx context.Context, input CreateSubnetInput, key string) (model.Subnet, error) {
	if err := n.resets.check(); err != nil {
		return model.Subnet{}, err
	}
	name, err := ValidateName(input.Name)
	if err != nil {
		return model.Subnet{}, err
	}
	cidr, err := ParseCIDR(input.CIDRBlock)
	if err != nil {
		return model.Subnet{}, err
	}
	if input.AvailabilityZone != "local-1a" && input.AvailabilityZone != "local-1b" && input.AvailabilityZone != "local-1c" {
		return model.Subnet{}, invalidParameter("availability_zone must be local-1a, local-1b, or local-1c")
	}
	if err := validateIdempotencyKey(key); err != nil {
		return model.Subnet{}, err
	}
	hash, err := hashPayload(name, input.VPCID, cidr.String(), input.AvailabilityZone)
	if err != nil {
		return model.Subnet{}, err
	}
	id, err := NewID("subnet-", nil)
	if err != nil {
		return model.Subnet{}, err
	}
	now := n.now().UTC()
	var result model.Subnet
	created := false
	err = n.store.WithTx(ctx, func(tx *store.Tx) error {
		replay, found, err := loadReplay[model.Subnet](ctx, tx, "create-subnet", key, hash, now)
		if err != nil {
			return err
		}
		if found {
			result = replay
			return nil
		}
		vpc, err := tx.GetVPC(ctx, defaultWorkspace, input.VPCID)
		if errors.Is(err, sql.ErrNoRows) {
			return vpcNotFound(input.VPCID)
		}
		if err != nil {
			return err
		}
		if vpc.DeletionRequested {
			return dependencyViolation(vpc.ID, "VPC is deleting")
		}
		if err := ValidateSubnetRange(vpc.CIDRBlock, cidr); err != nil {
			return err
		}
		siblings, err := tx.ListSubnetsByVPC(ctx, vpc.ID)
		if err != nil {
			return err
		}
		siblingCIDRs := make([]netip.Prefix, 0, len(siblings))
		for i := range siblings {
			siblingCIDRs = append(siblingCIDRs, siblings[i].CIDRBlock)
		}
		if err := ValidateSubnetDisjoint(cidr, siblingCIDRs); err != nil {
			return err
		}
		if _, err := tx.GetSubnetByName(ctx, defaultWorkspace, name); err == nil {
			return nameConflict("subnet", name)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		shortIndex, err := tx.AllocateIndex(ctx, "subnet", id)
		if err != nil {
			return err
		}
		result = model.Subnet{
			ID: id, WorkspaceID: defaultWorkspace, VPCID: vpc.ID,
			Name: name, CIDRBlock: cidr, AvailabilityZone: input.AvailabilityZone,
			ShortIndex: shortIndex, State: model.StatePending, Generation: 1,
		}
		if err := tx.InsertSubnet(ctx, result, now.Unix()); err != nil {
			if store.IsUniqueViolation(err) {
				return nameConflict("subnet", name)
			}
			if store.IsForeignKeyViolation(err) {
				return vpcNotFound(input.VPCID)
			}
			return err
		}
		if err := tx.AppendEvent(ctx, store.Event{
			WorkspaceID: defaultWorkspace, ResourceType: "subnet", ResourceID: id,
			Action: "created", State: string(result.State), Generation: 1, CreatedAt: now.Unix(),
		}); err != nil {
			return err
		}
		if err := saveReplay(ctx, tx, "create-subnet", key, hash, id, result, now); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return model.Subnet{}, err
	}
	if created && n.enqueue != nil {
		n.enqueue(result.VPCID)
	}
	return result, nil
}

// GetSubnet returns the current persisted subnet snapshot by ID.
func (n *Network) GetSubnet(ctx context.Context, id string) (model.Subnet, error) {
	subnet, err := n.store.GetSubnet(ctx, defaultWorkspace, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Subnet{}, subnetNotFound(id)
	}
	return subnet, err
}

// ListSubnets returns one stable ID-ordered page of subnets.
func (n *Network) ListSubnets(ctx context.Context, limit int, token string) ([]model.Subnet, string, error) {
	size, err := pageSize(limit)
	if err != nil {
		return nil, "", err
	}
	afterID, err := decodePageToken("subnet", token)
	if err != nil {
		return nil, "", err
	}
	items, err := n.store.ListSubnetPage(ctx, defaultWorkspace, afterID, size+1)
	if err != nil {
		return nil, "", err
	}
	if len(items) <= size {
		return items, "", nil
	}
	next := encodePageToken("subnet", items[size-1].ID)
	return items[:size], next, nil
}

// DeleteSubnet validates dependencies and requests gateway teardown.
func (n *Network) DeleteSubnet(ctx context.Context, id string) (model.Subnet, error) {
	now := n.now().UTC()
	var result model.Subnet
	changed := false
	err := n.store.WithTx(ctx, func(tx *store.Tx) error {
		subnet, err := tx.GetSubnet(ctx, defaultWorkspace, id)
		if errors.Is(err, sql.ErrNoRows) {
			return subnetNotFound(id)
		}
		if err != nil {
			return err
		}
		instances, err := tx.CountInstancesInSubnet(ctx, id)
		if err != nil {
			return err
		}
		if instances != 0 {
			return dependencyViolation(id, "subnet still has instances")
		}
		if subnet.DeletionRequested {
			result = subnet
			return nil
		}
		result, err = tx.MarkSubnetDeleting(ctx, defaultWorkspace, id, now.Unix())
		if err != nil {
			return err
		}
		if err := tx.AppendEvent(ctx, store.Event{
			WorkspaceID: defaultWorkspace, ResourceType: "subnet", ResourceID: id,
			Action: "deleting", State: string(result.State), Generation: result.Generation,
			CreatedAt: now.Unix(),
		}); err != nil {
			return err
		}
		changed = true
		return nil
	})
	if err != nil {
		return model.Subnet{}, err
	}
	if changed && n.enqueue != nil {
		n.enqueue(result.VPCID)
	}
	return result, nil
}

func nameConflict(kind, name string) error {
	return &Error{
		Code: "InvalidParameterValue", Message: fmt.Sprintf("%s name %q already exists", kind, name),
		Status: 409,
	}
}

func dependencyViolation(id, message string) error {
	return &Error{Code: "DependencyViolation", Message: message, ResourceID: id, Status: 409}
}

func vpcNotFound(id string) error {
	return &Error{Code: "InvalidVpcID.NotFound", Message: "VPC does not exist", ResourceID: id, Status: 404}
}

func subnetNotFound(id string) error {
	return &Error{Code: "InvalidSubnetID.NotFound", Message: "subnet does not exist", ResourceID: id, Status: 404}
}
