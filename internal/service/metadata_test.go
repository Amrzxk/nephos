package service

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/Amrzxk/nephos/internal/model"
)

func TestRunWithMetadataOptionsAndUserData(t *testing.T) {
	ctx := context.Background()
	instances, _, s, path, subnet := instanceFixture(t, "10.0.1.0/24")
	script := []byte("#!/bin/sh\x00\xff\r\n")
	input := RunInstanceInput{Name: "web", SubnetID: subnet.ID, UserData: script,
		MetadataOptions: model.MetadataOptions{HTTPTokens: model.MetadataTokensRequired, HTTPPutResponseHopLimit: 2}}
	web, err := instances.Run(ctx, input, "key-1")
	if err != nil {
		t.Fatal(err)
	}
	want := model.MetadataOptions{HTTPEndpoint: "enabled", HTTPTokens: "required", HTTPPutResponseHopLimit: 2}
	if got, err := instances.Get(ctx, web.ID); err != nil || got.MetadataOptions != want || web.MetadataOptions != want {
		t.Fatalf("options = %+v and %+v, %v", web.MetadataOptions, got.MetadataOptions, err)
	}
	if replay, err := instances.Run(ctx, input, "key-1"); err != nil || replay.ID != web.ID {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	for name, change := range map[string]func(*RunInstanceInput){
		"user data": func(i *RunInstanceInput) { i.UserData = []byte("other") },
		"options":   func(i *RunInstanceInput) { i.MetadataOptions.HTTPPutResponseHopLimit = 3 },
	} {
		changed := input
		change(&changed)
		var apiErr *Error
		if _, err := instances.Run(ctx, changed, "key-1"); !errors.As(err, &apiErr) || apiErr.Code != "IdempotentParameterMismatch" {
			t.Errorf("same key with other %s: %v", name, err)
		}
	}

	metadata, found, err := s.MetadataByAddress(ctx, subnet.VPCID, web.ENI.PrivateIP)
	if err != nil || !found || metadata.Instance.ID != web.ID || !metadata.HasUserData || metadata.AvailabilityZone != subnet.AvailabilityZone ||
		metadata.VPCID != subnet.VPCID || metadata.VPCCIDRBlock != "10.0.0.0/16" || metadata.SubnetCIDRBlock != "10.0.1.0/24" || metadata.CreatedAt.IsZero() {
		t.Fatalf("metadata = %+v, %v, %v", metadata, found, err)
	}
	if data, err := s.UserData(ctx, web.ID); err != nil || !bytes.Equal(data, script) {
		t.Fatalf("user data = %q, %v", data, err)
	}
	for vpcID, address := range map[string]netip.Addr{subnet.VPCID: netip.MustParseAddr("10.0.1.200"), "vpc-other": web.ENI.PrivateIP} {
		if _, found, err := s.MetadataByAddress(ctx, vpcID, address); err != nil || found {
			t.Errorf("%s in %s found=%v err=%v", address, vpcID, found, err)
		}
	}

	plain, err := instances.Run(ctx, RunInstanceInput{Name: "plain", SubnetID: subnet.ID}, "")
	if err != nil || plain.MetadataOptions != model.DefaultMetadataOptions() {
		t.Fatalf("defaults = %+v, %v", plain.MetadataOptions, err)
	}
	if metadata, _, err := s.MetadataByAddress(ctx, subnet.VPCID, plain.ENI.PrivateIP); err != nil || metadata.HasUserData {
		t.Fatalf("plain instance metadata = %+v, %v", metadata, err)
	}

	// Terminating releases the user data with the instance.
	if got := countTable(t, path, "instance_user_data"); got != 1 {
		t.Fatalf("user data rows = %d", got)
	}
	if err := instances.Terminate(ctx, web.ID); err != nil {
		t.Fatal(err)
	}
	current, err := s.GetInstance(ctx, "default", web.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishInstanceTermination(ctx, current); err != nil {
		t.Fatal(err)
	}
	if got := countTable(t, path, "instance_user_data"); got != 0 {
		t.Fatalf("user data rows after termination = %d", got)
	}
}

func TestRunRefusesInvalidMetadata(t *testing.T) {
	instances, _, _, path, subnet := instanceFixture(t, "10.0.1.0/24")
	for name, input := range map[string]RunInstanceInput{
		"endpoint":        {MetadataOptions: model.MetadataOptions{HTTPEndpoint: "on"}},
		"tokens":          {MetadataOptions: model.MetadataOptions{HTTPTokens: "v2"}},
		"negative hops":   {MetadataOptions: model.MetadataOptions{HTTPPutResponseHopLimit: -1}},
		"too many hops":   {MetadataOptions: model.MetadataOptions{HTTPPutResponseHopLimit: 65}},
		"large user data": {UserData: make([]byte, model.MaxUserDataBytes+1)},
	} {
		input.Name, input.SubnetID = "web", subnet.ID
		var apiErr *Error
		if _, err := instances.Run(context.Background(), input, ""); !errors.As(err, &apiErr) || apiErr.Code != "InvalidParameterValue" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := countTable(t, path, "instances"); got != 0 {
		t.Fatalf("refused runs left %d instances", got)
	}
	if _, err := instances.Run(context.Background(), RunInstanceInput{Name: "web", SubnetID: subnet.ID, UserData: make([]byte, model.MaxUserDataBytes)}, ""); err != nil {
		t.Fatalf("user data at the limit: %v", err)
	}
}

func TestVPCMayNotOverlapTheMetadataAddress(t *testing.T) {
	network, _, _ := networkFixture(t)
	for _, cidr := range []string{"169.254.0.0/16", "169.254.169.0/24"} {
		var apiErr *Error
		if _, err := network.CreateVPC(context.Background(), CreateVPCInput{Name: "lab", CIDRBlock: cidr}, ""); !errors.As(err, &apiErr) || apiErr.Code != "InvalidVpc.Range" {
			t.Errorf("%s: %v", cidr, err)
		}
	}
	if _, err := network.CreateVPC(context.Background(), CreateVPCInput{Name: "lab", CIDRBlock: "169.253.0.0/16"}, ""); err != nil {
		t.Errorf("a neighboring range: %v", err)
	}
}
