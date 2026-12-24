package service

import (
	"context"
	"testing"
)

func TestVPCDNSAttributes(t *testing.T) {
	n, _, path := networkFixture(t)
	ctx := context.Background()
	on, off := true, false
	vpc, err := n.CreateVPC(ctx, CreateVPCInput{Name: "lab", CIDRBlock: "10.0.0.0/16"}, "")
	if err != nil || !vpc.EnableDNSSupport || vpc.EnableDNSHostnames {
		t.Fatalf("defaults: %+v, %v", vpc, err)
	}
	events := countTable(t, path, "events")
	for _, tc := range []struct {
		name               string
		input              VPCDNSInput
		support, hostnames bool
		code               string
	}{
		{"nothing to change", VPCDNSInput{}, true, false, "MissingParameter"},
		{"the current value", VPCDNSInput{EnableDNSHostnames: &off}, true, false, ""},
		{"hostnames on", VPCDNSInput{EnableDNSHostnames: &on}, true, true, ""},
		// AWS keeps the hostnames attribute when support goes.
		{"support off", VPCDNSInput{EnableDNSSupport: &off}, false, true, ""},
		{"hostnames need support", VPCDNSInput{EnableDNSHostnames: &on}, false, true, "InvalidParameterCombination"},
		{"hostnames off without support", VPCDNSInput{EnableDNSHostnames: &off}, false, false, ""},
		{"both at once", VPCDNSInput{EnableDNSSupport: &on, EnableDNSHostnames: &on}, true, true, ""},
	} {
		changed, err := n.ModifyVPC(ctx, vpc.ID, tc.input)
		if tc.code != "" {
			assertCode(t, err, tc.code, 400)
		} else if err != nil || changed.EnableDNSSupport != tc.support || changed.EnableDNSHostnames != tc.hostnames {
			t.Fatalf("%s: %+v, %v", tc.name, changed, err)
		}
		stored, err := n.GetVPC(ctx, vpc.ID)
		if err != nil || stored.EnableDNSSupport != tc.support || stored.EnableDNSHostnames != tc.hostnames {
			t.Fatalf("%s: stored %+v, %v", tc.name, stored, err)
		}
		if stored.Generation != vpc.Generation || stored.State != vpc.State {
			t.Fatalf("%s: a DNS change must not start a reconcile: %+v", tc.name, stored)
		}
	}
	if got := countTable(t, path, "events") - events; got != 4 {
		t.Errorf("%d events for 4 changes", got)
	}

	_, err = n.ModifyVPC(ctx, "vpc-fffffffffffffffff", VPCDNSInput{EnableDNSSupport: &on})
	assertCode(t, err, "InvalidVpcID.NotFound", 404)
	if _, err := n.DeleteVPC(ctx, vpc.ID); err != nil {
		t.Fatal(err)
	}
	_, err = n.ModifyVPC(ctx, vpc.ID, VPCDNSInput{EnableDNSSupport: &on})
	assertCode(t, err, "DependencyViolation", 409)
}

func TestCreateVPCWithDNSAttributes(t *testing.T) {
	n, _, _ := networkFixture(t)
	ctx := context.Background()
	on, off := true, false
	create := func(key string, dns VPCDNSInput) (bool, bool, string, error) {
		vpc, err := n.CreateVPC(ctx, CreateVPCInput{Name: "lab-" + key, CIDRBlock: "10.0.0.0/16", DNS: dns}, key)
		return vpc.EnableDNSSupport, vpc.EnableDNSHostnames, vpc.ID, err
	}
	support, hostnames, id, err := create("a", VPCDNSInput{EnableDNSHostnames: &on})
	if err != nil || !support || !hostnames {
		t.Fatalf("hostnames on: %v %v %v", support, hostnames, err)
	}
	if _, _, replayed, err := create("a", VPCDNSInput{EnableDNSSupport: &on, EnableDNSHostnames: &on}); err != nil || replayed != id {
		t.Errorf("the same request with the default spelled out: %s, %v", replayed, err)
	}
	_, _, _, err = create("a", VPCDNSInput{})
	assertCode(t, err, "IdempotentParameterMismatch", 409)
	if support, _, _, err := create("b", VPCDNSInput{EnableDNSSupport: &off}); err != nil || support {
		t.Errorf("support off: %v, %v", support, err)
	}
	_, _, _, err = create("c", VPCDNSInput{EnableDNSSupport: &off, EnableDNSHostnames: &on})
	assertCode(t, err, "InvalidParameterCombination", 400)
}
