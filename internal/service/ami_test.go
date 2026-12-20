package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
)

func TestRunResolvesAMIs(t *testing.T) {
	svc, _, s, _, subnet := instanceFixture(t, "10.0.1.0/24")
	ctx := context.Background()
	// With no AMI registered, an instance records none; the runtime refuses it.
	bare, err := svc.Run(ctx, RunInstanceInput{Name: "bare", SubnetID: subnet.ID}, "")
	if err != nil || bare.AMIID != "" {
		t.Fatalf("no AMI registered: %+v %v", bare, err)
	}
	old := model.AMI{Name: model.DefaultAMIName, ImageID: strings.Repeat("1", 64)}
	other := model.AMI{Name: "debian-12", ImageID: strings.Repeat("3", 64)}
	if _, err := s.RegisterAMIs(ctx, []model.AMI{old, other}, model.DefaultAMIName, time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	rebuilt := model.AMI{Name: model.DefaultAMIName, ImageID: strings.Repeat("2", 64)}
	if _, err := s.RegisterAMIs(ctx, []model.AMI{rebuilt}, model.DefaultAMIName, time.Unix(2000, 0)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, ami, wantImage string }{
		{"default", "", rebuilt.ImageID},
		{"by-name", "debian-12", other.ImageID},
		{"by-id", model.AMIIDFor(old.ImageID), old.ImageID},
	} {
		got, err := svc.Run(ctx, RunInstanceInput{Name: tc.name, SubnetID: subnet.ID, AMI: tc.ami}, "")
		if err != nil || got.ImageID != tc.wantImage || got.AMIID != model.AMIIDFor(tc.wantImage) {
			t.Fatalf("%s: %+v %v", tc.name, got, err)
		}
		read, err := svc.Get(ctx, got.ID)
		if err != nil || read.AMIID != got.AMIID || read.ImageID != got.ImageID {
			t.Fatalf("%s read back: %+v %v", tc.name, read, err)
		}
	}
	for _, missing := range []string{"windows-2022", "ami-00000000000000000"} {
		_, err := svc.Run(ctx, RunInstanceInput{Name: "x", SubnetID: subnet.ID, AMI: missing}, "")
		var domain *Error
		if code := serviceCode(t, err); code != "InvalidAMIID.NotFound" || !asError(err, &domain) || domain.Status != 400 {
			t.Fatalf("%s: %v", missing, err)
		}
	}
	// The requested AMI is part of the idempotency hash.
	if _, err := svc.Run(ctx, RunInstanceInput{Name: "keyed", SubnetID: subnet.ID, AMI: "debian-12"}, "key-ami"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Run(ctx, RunInstanceInput{Name: "keyed", SubnetID: subnet.ID}, "key-ami"); serviceCode(t, err) != "IdempotentParameterMismatch" {
		t.Fatalf("a different AMI replayed: %v", err)
	}
}

func TestAMIReads(t *testing.T) {
	_, _, s, _, _ := instanceFixture(t, "10.0.1.0/24")
	ctx := context.Background()
	amis := NewAMIs(s)
	if _, err := s.RegisterAMIs(ctx, []model.AMI{{Name: "a", ImageID: strings.Repeat("1", 64)}, {Name: "b", ImageID: strings.Repeat("2", 64)}}, model.DefaultAMIName, time.Now()); err != nil {
		t.Fatal(err)
	}
	first, err := amis.List(ctx, 1, "")
	if err != nil || len(first.Items) != 1 || first.NextPageToken == "" {
		t.Fatalf("page 1: %+v %v", first, err)
	}
	second, err := amis.List(ctx, 1, first.NextPageToken)
	if err != nil || len(second.Items) != 1 || second.Items[0].ID == first.Items[0].ID {
		t.Fatalf("page 2: %+v %v", second, err)
	}
	if got, err := amis.Get(ctx, first.Items[0].ID); err != nil || got.Name != first.Items[0].Name {
		t.Fatalf("get: %+v %v", got, err)
	}
	_, err = amis.Get(ctx, "ami-00000000000000000")
	var domain *Error
	if !asError(err, &domain) || domain.Status != 404 || domain.Code != "InvalidAMIID.NotFound" {
		t.Fatalf("missing AMI: %v", err)
	}
}

func asError(err error, target **Error) bool { return errors.As(err, target) }
