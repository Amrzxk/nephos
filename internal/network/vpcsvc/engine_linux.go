// Package vpcsvc runs the services that a VPC's router offers its instances:
// instance metadata and DNS. Their sockets live inside the VPC's namespace, so
// they open after it converges and close before it goes.
package vpcsvc

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"

	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/network/dns"
	"github.com/Amrzxk/nephos/internal/network/imds"
	"github.com/Amrzxk/nephos/internal/network/netns"
	"github.com/Amrzxk/nephos/internal/network/topology"
)

const (
	metadataPort = 80
	dnsPort      = 53
)

// Topology is the network engine that owns the namespaces.
type Topology interface {
	EnsureVPC(context.Context, model.VPC, []model.Subnet) error
	DeleteVPC(context.Context, model.VPC) error
	ListVPCNames(context.Context) ([]string, error)
	EnsureENI(context.Context, model.VPC, model.Subnet, model.ENI, *netns.InstanceTarget) error
	DeleteENI(context.Context, model.VPC, model.ENI) error
	Inventory(context.Context) (topology.Inventory, error)
	CollectOrphans(context.Context, []model.VPC, []model.Subnet, []model.ENI) error
}

// Engine is a Topology whose VPCs also serve metadata and DNS. A VPC converges
// only when its services are listening, and instances start only in converged
// VPCs, so cloud-init can never miss them and quietly do nothing.
type Engine struct {
	Topology
	// lifetime outlives every reconcile: it is the daemon's, and carries the
	// registry that the leak checker and shutdown read.
	lifetime context.Context
	metadata *imds.Service
	dns      *dns.Service
	stopped  func(vpcID string)

	mu      sync.Mutex
	servers map[string]*server // by VPC ID
}

// New adds metadata and DNS services to a topology engine.
func New(lifetime context.Context, engine Topology, metadata *imds.Service, resolvers *dns.Service) *Engine {
	return &Engine{Topology: engine, lifetime: lifetime, metadata: metadata, dns: resolvers, servers: make(map[string]*server)}
}

// OnStopped registers a callback for a service that stops by itself, so that
// its VPC is reconciled at once. It must be set before the first EnsureVPC
// and must not block.
func (e *Engine) OnStopped(fn func(vpcID string)) { e.stopped = fn }

// EnsureVPC converges the namespace, then its services.
func (e *Engine) EnsureVPC(ctx context.Context, vpc model.VPC, subnets []model.Subnet) error {
	if err := e.Topology.EnsureVPC(ctx, vpc, subnets); err != nil {
		return err
	}
	name, err := netns.Name(vpc.ShortIndex)
	if err != nil {
		return err
	}
	inode, err := netns.Inode(ctx, name)
	if err != nil {
		return fmt.Errorf("identify VPC %s namespace: %w", vpc.ID, err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if current := e.servers[vpc.ID]; current != nil {
		// A namespace deleted by hand is recreated with another inode, while
		// the old sockets would go on listening where nobody can reach them.
		if current.inode == inode && current.serving() {
			return nil
		}
		if err := e.stopLocked(ctx, vpc.ID); err != nil {
			return err
		}
	}
	resolvers := []netip.AddrPort{netip.AddrPortFrom(model.ResolverAddress, dnsPort), netip.AddrPortFrom(vpc.ResolverAddress(), dnsPort)}
	sockets, err := netns.Listen(ctx, name, append([]netip.AddrPort{netip.AddrPortFrom(model.MetadataAddress, metadataPort)}, resolvers...), resolvers)
	if err != nil {
		return fmt.Errorf("start the services of VPC %s: %w", vpc.ID, err)
	}
	e.servers[vpc.ID] = serve(e.lifetime, "services:"+vpc.ID, sockets.Inode, e.parts(&vpc, sockets), func() {
		if e.stopped != nil {
			e.stopped(vpc.ID)
		}
	})
	return nil
}

// parts gives each socket its protocol. The first TCP socket is the metadata
// service's; the others, and all UDP sockets, are the resolver's.
func (e *Engine) parts(vpc *model.VPC, sockets *netns.Sockets) []part {
	resolver := e.dns.Resolver(vpc.WorkspaceID, vpc.ID)
	parts := []part{newHTTPPart(sockets.TCP[0], e.metadata.Handler(vpc.ID))}
	for _, listener := range sockets.TCP[1:] {
		parts = append(parts, newTCPPart(listener, resolver))
	}
	limit := newSourceLimit(maxDNSQueriesPerSource, maxDNSQueriesPerVPC)
	for _, conn := range sockets.UDP {
		parts = append(parts, &udpPart{conn: conn, resolver: resolver, limit: limit})
	}
	return parts
}

// DeleteVPC stops the services first: their sockets would keep the namespace
// alive after the name is gone.
func (e *Engine) DeleteVPC(ctx context.Context, vpc model.VPC) error {
	e.mu.Lock()
	err := e.stopLocked(ctx, vpc.ID)
	e.mu.Unlock()
	if err != nil {
		return err
	}
	return e.Topology.DeleteVPC(ctx, vpc)
}

// CollectOrphans also stops the services of VPCs that have no row anymore.
func (e *Engine) CollectOrphans(ctx context.Context, vpcs []model.VPC, subnets []model.Subnet, enis []model.ENI) error {
	desired := make(map[string]bool, len(vpcs))
	for i := range vpcs {
		desired[vpcs[i].ID] = true
	}
	var errs []error
	e.mu.Lock()
	for id := range e.servers {
		if !desired[id] {
			errs = append(errs, e.stopLocked(ctx, id))
		}
	}
	e.mu.Unlock()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return e.Topology.CollectOrphans(ctx, vpcs, subnets, enis)
}

func (e *Engine) stopLocked(ctx context.Context, vpcID string) error {
	current := e.servers[vpcID]
	if current == nil {
		return nil
	}
	if err := current.stop(ctx); err != nil {
		return fmt.Errorf("stop the services of VPC %s: %w", vpcID, err)
	}
	delete(e.servers, vpcID)
	return nil
}
