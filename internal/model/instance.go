package model

import (
	"net/netip"
	"time"
)

// InstanceState is an instance's persisted lifecycle state.
type InstanceState string

// Persisted instance lifecycle states.
const (
	InstancePending      InstanceState = "pending"
	InstanceRunning      InstanceState = "running"
	InstanceStopping     InstanceState = "stopping"
	InstanceStopped      InstanceState = "stopped"
	InstanceShuttingDown InstanceState = "shutting-down"
	InstanceTerminated   InstanceState = "terminated"
	InstanceFailed       InstanceState = "failed"
)

// TerminatedInstanceRetention is how long a terminated instance stays
// visible, as in AWS. Its resources are released at termination.
const TerminatedInstanceRetention = time.Hour

// Instance is a consistent desired/observed snapshot, including its primary ENI.
// RuntimeID is an observed runtime cache identity, not a desired API attribute.
type Instance struct {
	ID           string
	WorkspaceID  string
	SubnetID     string
	ShortIndex   int64
	Name         string
	InstanceType string
	// AMIID is the AMI the instance launched from; empty for an M1 instance
	// whose root predates AMIs. ImageID is that AMI's Podman image ID.
	AMIID   string
	ImageID string
	// KeyName and PublicKey are copied from the key pair at launch, so
	// deleting or recreating the key pair never changes the instance. A
	// terminated instance keeps only the name.
	KeyName            string
	PublicKey          string
	MetadataOptions    MetadataOptions
	State              InstanceState
	StateReason        string
	Generation         int64
	ObservedGeneration int64
	DeletionRequested  bool
	// StopRequested is the desired power state: the learner stopped the
	// instance and has not started it again.
	StopRequested bool
	// RebootRequested is a one-shot request, cleared once the reconciler
	// observes the instance running again at the requesting generation.
	RebootRequested bool
	RuntimeID       string
	Provisioned     bool // internal preservation history, never a learner API option
	ENI             ENI
}

// ENI owns an instance's stable private address and link identity.
type ENI struct {
	ID                 string
	WorkspaceID        string
	InstanceID         string
	SubnetID           string
	ShortIndex         int64
	PrivateIP          netip.Addr
	MACAddress         string
	Generation         int64
	ObservedGeneration int64
	State              State
	StateReason        string
}
