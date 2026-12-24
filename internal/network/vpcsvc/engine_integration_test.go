//go:build linux && integration

package vpcsvc

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/lifecycle"
	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/network/dns"
	"github.com/Amrzxk/nephos/internal/network/imds"
	"github.com/Amrzxk/nephos/internal/network/netns"
	"github.com/Amrzxk/nephos/internal/network/topology"
)

type mapSource struct {
	mu        sync.Mutex
	instances map[string]model.InstanceMetadata
}

func (m *mapSource) MetadataByAddress(_ context.Context, vpcID string, address netip.Addr) (model.InstanceMetadata, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	metadata, found := m.instances[vpcID+"/"+address.String()]
	return metadata, found, nil
}

func (m *mapSource) GetVPC(_ context.Context, _, id string) (model.VPC, error) {
	return model.VPC{ID: id, CIDRBlock: netip.MustParsePrefix("10.0.0.0/16"), EnableDNSSupport: true, EnableDNSHostnames: true}, nil
}

func (m *mapSource) UserData(context.Context, string) ([]byte, error) {
	return []byte("#!/bin/sh\n"), nil
}

func (m *mapSource) set(vpcID string, eni model.ENI, hops int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	options := model.DefaultMetadataOptions()
	options.HTTPPutResponseHopLimit = hops
	m.instances[vpcID+"/"+eni.PrivateIP.String()] = model.InstanceMetadata{AvailabilityZone: "local-1a",
		Instance: model.Instance{ID: eni.InstanceID, InstanceType: "t3.micro", MetadataOptions: options, ENI: eni}}
}

type realWorld struct {
	ctx      context.Context
	engine   *Engine
	source   *mapSource
	registry *lifecycle.Registry
}

func newRealWorld(t *testing.T) realWorld {
	t.Helper()
	if os.Getenv("NEPHOS_IN_APPLIANCE") != "1" {
		t.Skip("requires the isolated privileged Nephos test appliance")
	}
	registry := lifecycle.NewRegistry()
	ctx, cancel := context.WithTimeout(lifecycle.WithRegistry(context.Background(), registry), 60*time.Second)
	t.Cleanup(cancel)
	source := &mapSource{instances: make(map[string]model.InstanceMetadata)}
	metadata, err := imds.New(source)
	if err != nil {
		t.Fatal(err)
	}
	return realWorld{ctx, New(ctx, topology.New(), metadata, dns.New(source)), source, registry}
}

func randomIndex(t *testing.T) int64 {
	t.Helper()
	n, err := rand.Int(rand.Reader, big.NewInt(89999999))
	if err != nil {
		t.Fatal(err)
	}
	return n.Int64() + 10000000
}

func (w realWorld) vpc(t *testing.T) (model.VPC, model.Subnet) {
	t.Helper()
	return w.vpcWithSubnet(t, "10.0.1.0/24")
}

func (w realWorld) vpcWithSubnet(t *testing.T, cidr string) (model.VPC, model.Subnet) {
	t.Helper()
	index := randomIndex(t)
	vpc := model.VPC{ID: fmt.Sprintf("vpc-%017x", index), WorkspaceID: "default", ShortIndex: index, CIDRBlock: netip.MustParsePrefix("10.0.0.0/16")}
	subnet := model.Subnet{ID: fmt.Sprintf("subnet-%017x", index), WorkspaceID: "default", VPCID: vpc.ID, CIDRBlock: netip.MustParsePrefix(cidr)}
	if err := w.engine.EnsureVPC(w.ctx, vpc, []model.Subnet{subnet}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.engine.DeleteVPC(context.Background(), vpc); err != nil {
			t.Error(err)
		}
	})
	return vpc, subnet
}

func (w realWorld) services() int {
	count := 0
	for _, reference := range w.registry.Outstanding("default") {
		if reference.Kind == "vpc-service" {
			count++
		}
	}
	return count
}

func command(t *testing.T, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, args[0], args[1:]...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func mustCommand(t *testing.T, args ...string) string {
	t.Helper()
	out, err := command(t, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out
}

// instance launches a container with an ENI at the subnet's first free
// address, as IPAM would, and returns its PID.
func (w realWorld) instance(t *testing.T, vpc model.VPC, subnet model.Subnet) (string, model.ENI) {
	t.Helper()
	index := randomIndex(t)
	name := fmt.Sprintf("i-%017x", index)
	id := mustCommand(t, "podman", "run", "-d", "--name", name, "--label", "io.nephos.test=imds-integration",
		"--userns=auto:size=65536", "--network=none", "--cap-add=NET_ADMIN", "localhost/nephos-ami/ubuntu-24.04:latest", "/bin/sleep", "300")
	t.Cleanup(func() {
		if out, err := command(t, "podman", "rm", "-f", "--time=0", id); err != nil {
			t.Errorf("remove test-owned instance: %v %s", err, out)
		}
	})
	pidText := mustCommand(t, "podman", "inspect", "--format", "{{.State.Pid}}", id)
	pid, err := strconv.Atoi(pidText)
	if err != nil {
		t.Fatal(err)
	}
	target, err := netns.OpenInstance(w.ctx, pid, id)
	if err != nil {
		t.Fatal(err)
	}
	eni := model.ENI{ID: fmt.Sprintf("eni-%017x", index), WorkspaceID: "default", InstanceID: name, SubnetID: subnet.ID, ShortIndex: index,
		PrivateIP: subnet.CIDRBlock.Addr().Next().Next().Next().Next(), MACAddress: fmt.Sprintf("02:00:%02x:%02x:%02x:%02x", byte(index>>24), byte(index>>16), byte(index>>8), byte(index))}
	if err := errors.Join(w.engine.EnsureENI(w.ctx, vpc, subnet, eni, target), target.Close()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.engine.DeleteENI(context.Background(), vpc, eni); err != nil {
			t.Error(err)
		}
	})
	w.source.set(vpc.ID, eni, 1)
	return pidText, eni
}

const metadataURL = "http://169.254.169.254"

// Two VPCs may use the same addresses. Each instance must see only itself.
func TestMetadataIsolationBetweenOverlappingVPCs(t *testing.T) {
	w := newRealWorld(t)
	want := make(map[string]string) // PID to instance ID
	for range 2 {
		vpc, subnet := w.vpc(t)
		pid, eni := w.instance(t, vpc, subnet)
		want[pid] = eni.InstanceID
	}
	if got := w.services(); got != 2 {
		t.Fatalf("%d services for 2 VPCs", got)
	}
	for pid, id := range want {
		if got := mustCommand(t, "nsenter", "-t", pid, "-n", "curl", "-sS", "-m", "5", metadataURL+"/2009-04-04/meta-data/instance-id"); got != id {
			t.Errorf("instance %s was told it is %q", id, got)
		}
	}
}

// A container inside the instance sits one more hop away. IMDSv1 reaches it,
// as in EC2, but a token must not at the default hop limit. The request runs
// long enough to cover several retransmissions of the token response.
func TestTokenStaysWithinItsHopLimit(t *testing.T) {
	w := newRealWorld(t)
	vpc, subnet := w.vpc(t)
	pid, eni := w.instance(t, vpc, subnet)
	nested := fmt.Sprintf("test-hop-%d", eni.ShortIndex)
	mustCommand(t, "ip", "netns", "add", nested)
	t.Cleanup(func() { mustCommand(t, "ip", "netns", "delete", nested) })
	inInstance := func(args ...string) []string { return append([]string{"nsenter", "-t", pid, "-n"}, args...) }
	inNested := func(args ...string) []string { return append([]string{"ip", "netns", "exec", nested}, args...) }
	for _, args := range [][]string{
		inInstance("ip", "link", "add", "nest0", "type", "veth", "peer", "name", "nest1", "netns", nested),
		inInstance("ip", "address", "add", "192.168.77.1/24", "dev", "nest0"),
		inInstance("ip", "link", "set", "nest0", "up"),
		inInstance("sh", "-c", "echo 1 > /proc/sys/net/ipv4/ip_forward"),
		inInstance("nft", "add table ip nest; add chain ip nest post { type nat hook postrouting priority 100; }; add rule ip nest post oifname eth0 masquerade"),
		inNested("ip", "address", "add", "192.168.77.2/24", "dev", "nest1"),
		inNested("ip", "link", "set", "nest1", "up"),
		inNested("ip", "route", "add", "default", "via", "192.168.77.1"),
	} {
		mustCommand(t, args...)
	}
	put := []string{"curl", "-sS", "-m", "3", "-o", "/dev/null", "-w", "%{http_code}", "-X", "PUT", "-H", "X-aws-ec2-metadata-token-ttl-seconds: 60", metadataURL + "/latest/api/token"}
	if got := mustCommand(t, inNested("curl", "-sS", "-m", "5", metadataURL+"/latest/meta-data/instance-id")...); got != eni.InstanceID {
		t.Fatalf("the nested network does not reach the service at all: %q", got)
	}
	if got := mustCommand(t, inInstance(put...)...); got != "200" {
		t.Fatalf("token request from the instance = %s", got)
	}
	out, err := command(t, inNested(put...)...)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 28 {
		t.Fatalf("token request from a nested network did not time out at hop limit 1: %v %s", err, out)
	}
	w.source.set(vpc.ID, eni, 2)
	if got := mustCommand(t, inNested(put...)...); got != "200" {
		t.Fatalf("token request from a nested network at hop limit 2 = %s", got)
	}
}

// answers asks from the router itself, which is no instance: a 404 and a name
// that does not exist prove that both services are listening in the namespace
// that carries the name now.
func answers(t *testing.T, name string) bool {
	t.Helper()
	out, err := command(t, "ip", "netns", "exec", name, "curl", "-sS", "-m", "5", "-o", "/dev/null", "-w", "%{http_code}", metadataURL+"/")
	return err == nil && out == "404" &&
		lookup(t, []string{"ip", "netns", "exec", name}, "udp", "169.254.169.253", "ip-10-0-1-9.local-1.compute.internal.") == "no such host"
}

func TestServiceFollowsItsNamespace(t *testing.T) {
	w := newRealWorld(t)
	vpc, subnet := w.vpc(t)
	name, err := netns.Name(vpc.ShortIndex)
	if err != nil {
		t.Fatal(err)
	}
	first := w.engine.servers[vpc.ID]
	if err := w.engine.EnsureVPC(w.ctx, vpc, []model.Subnet{subnet}); err != nil || w.engine.servers[vpc.ID] != first {
		t.Fatalf("a healthy service was replaced: %v", err)
	}
	if !answers(t, name) {
		t.Fatal("the service does not answer")
	}
	// Someone deletes the namespace by hand; the resync creates another.
	if err := netns.Delete(w.ctx, name); err != nil {
		t.Fatal(err)
	}
	if err := w.engine.EnsureVPC(w.ctx, vpc, []model.Subnet{subnet}); err != nil {
		t.Fatal(err)
	}
	if first.serving() || !answers(t, name) || w.services() != 1 {
		t.Fatalf("old serving=%v, new answers=%v, services=%d", first.serving(), answers(t, name), w.services())
	}
}

func TestServiceEndsWithItsVPC(t *testing.T) {
	w := newRealWorld(t)
	deleted, _ := w.vpc(t)
	orphan, _ := w.vpc(t)
	if err := w.engine.DeleteVPC(w.ctx, deleted); err != nil {
		t.Fatal(err)
	}
	if got := w.services(); got != 1 {
		t.Fatalf("%d services after deleting one of two VPCs", got)
	}
	if err := w.engine.CollectOrphans(w.ctx, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := w.services(); got != 0 {
		t.Fatalf("%d services after collecting the orphan %s", got, orphan.ID)
	}
	if outstanding := w.registry.Outstanding("default"); len(outstanding) != 0 {
		t.Fatalf("references remain: %v", outstanding)
	}
	names, err := w.engine.ListVPCNames(w.ctx)
	if err != nil || len(names) != 0 {
		t.Fatalf("namespaces remain: %v %v", names, err)
	}
}
