//go:build linux && integration

package vpcsvc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
)

const lookupVariable = "NEPHOS_TEST_LOOKUP"

// TestMain turns this binary into a DNS client when lookupVariable is set, so
// that nsenter can run one inside an instance's namespace.
func TestMain(m *testing.M) {
	request := os.Getenv(lookupVariable)
	if request == "" {
		os.Exit(m.Run())
	}
	fields := strings.Fields(request) // network, server, name
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, fields[0], net.JoinHostPort(fields[1], "53"))
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	addresses, err := resolver.LookupNetIP(ctx, "ip4", fields[2])
	var failure *net.DNSError
	switch {
	case errors.As(err, &failure) && failure.IsNotFound:
		fmt.Print("no such host")
	case err != nil:
		fmt.Print("error: ", err)
	default:
		fmt.Print(addresses)
	}
}

// lookup resolves name from inside a namespace, which enter switches to.
func lookup(t *testing.T, enter []string, network, server, name string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{}, enter...)
	return mustCommand(t, append(args, "env", lookupVariable+"="+network+" "+server+" "+name, self)...)
}

// Both VPCs use the same addresses. Each must resolve only its own instances,
// at both of its resolver addresses and over both protocols. The first VPC's
// subnet contains the resolver address itself.
func TestResolverIsolationBetweenOverlappingVPCs(t *testing.T) {
	w := newRealWorld(t)
	type side struct {
		pid string
		own string
	}
	var sides []side
	for i, cidr := range []string{"10.0.0.0/24", "10.0.0.0/24"} {
		vpc, subnet := w.vpcWithSubnet(t, cidr)
		pid, _ := w.instance(t, vpc, subnet)
		// A second instance that only this VPC has.
		own := fmt.Sprintf("10.0.0.%d", 20+i)
		w.source.mu.Lock()
		w.source.instances[vpc.ID+"/"+own] = model.InstanceMetadata{AvailabilityZone: "local-1a"}
		w.source.mu.Unlock()
		sides = append(sides, side{pid, own})
	}
	name := func(address string) string {
		return model.PrivateDNSName(address, model.LocalRegion) + "."
	}
	for i, this := range sides {
		other := sides[1-i]
		enter := []string{"nsenter", "-t", this.pid, "-n"}
		for _, server := range []string{"169.254.169.253", "10.0.0.2"} {
			for _, network := range []string{"udp", "tcp"} {
				if got := lookup(t, enter, network, server, name(this.own)); got != "["+this.own+"]" {
					t.Errorf("VPC %d, %s %s: own instance = %s", i, network, server, got)
				}
				if got := lookup(t, enter, network, server, name(other.own)); got != "no such host" {
					t.Errorf("VPC %d, %s %s: the other VPC's instance = %s", i, network, server, got)
				}
			}
		}
	}
}
