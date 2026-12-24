// Package model holds immutable resource snapshots shared by services,
// reconcilers, and kernel adapters without importing their implementations.
package model

import "net/netip"

// State is a VPC or subnet reconciliation state.
type State string

const (
	// StatePending is desired state not yet observed in the kernel.
	StatePending State = "pending"
	// StateAvailable is the converged resource state.
	StateAvailable State = "available"
	// StateDeleting awaits reverse-order teardown.
	StateDeleting State = "deleting"
	// StateFailed records an observed error for retry.
	StateFailed State = "failed"
)

// VPC is a desired/observed network resource snapshot from SQLite.
type VPC struct {
	ID          string
	WorkspaceID string
	Name        string
	CIDRBlock   netip.Prefix
	ShortIndex  int64
	// EnableDNSSupport and EnableDNSHostnames are read by the VPC's resolver
	// for every query, so changing them needs no reconcile. Private names
	// resolve only while both are true.
	EnableDNSSupport   bool
	EnableDNSHostnames bool
	State              State
	StateReason        string
	DeletionRequested  bool
	Generation         int64
	ObservedGeneration int64
}

// ResolverAddress is the VPC range plus two, where AWS puts the DNS server.
// IPAM reserves it in every subnet.
func (v *VPC) ResolverAddress() netip.Addr { return v.CIDRBlock.Masked().Addr().Next().Next() }

// Subnet is a logical range whose gateway belongs to its VPC namespace.
type Subnet struct {
	ID                 string
	WorkspaceID        string
	VPCID              string
	Name               string
	CIDRBlock          netip.Prefix
	AvailabilityZone   string
	ShortIndex         int64
	State              State
	StateReason        string
	DeletionRequested  bool
	Generation         int64
	ObservedGeneration int64
}
