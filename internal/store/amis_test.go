package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
)

func TestRegisterAMIs(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seedRecoveryRows(t, s.db) // instance i-a, pending, never provisioned, no AMI
	if _, err := s.db.ExecContext(ctx, "INSERT INTO kernel_indexes(resource_kind,resource_id) VALUES ('instance','i-b'),('eni','eni-b')"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO instances(id,workspace_id,subnet_id,short_index,name,provisioned,state) VALUES ('i-b','default','subnet-a',5,'b',1,'running')"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO enis(id,workspace_id,instance_id,subnet_id,short_index,private_ip,mac_address) VALUES ('eni-b','default','i-b','subnet-a',6,'10.0.1.5','02:00:00:00:00:02')"); err != nil {
		t.Fatal(err)
	}
	first := model.AMI{Name: "ubuntu-24.04", Description: "one", ImageID: strings.Repeat("1", 64)}
	t0 := time.Unix(1000, 0)
	got, err := s.RegisterAMIs(ctx, []model.AMI{first}, model.DefaultAMIName, t0)
	if err != nil || len(got) != 1 || got[0].ID != "ami-"+strings.Repeat("1", 17) || got[0].ImageID != first.ImageID {
		t.Fatalf("register: %+v %v", got, err)
	}
	// Only the M1 instance that never got a root adopts the default AMI.
	pending, err := s.GetInstance(ctx, "default", "i-a")
	if err != nil || pending.AMIID != got[0].ID || pending.ImageID != first.ImageID {
		t.Fatalf("unprovisioned M1 instance: %+v %v", pending, err)
	}
	legacy, err := s.GetInstance(ctx, "default", "i-b")
	if err != nil || legacy.AMIID != "" || legacy.ImageID != "" {
		t.Fatalf("an M1 root must keep running without an AMI: %+v %v", legacy, err)
	}
	// Registering the same image again changes nothing, even its time.
	again, err := s.RegisterAMIs(ctx, []model.AMI{first}, model.DefaultAMIName, time.Unix(2000, 0))
	if err != nil || len(again) != 1 || again[0].ID != got[0].ID || !again[0].CreatedAt.Equal(t0) {
		t.Fatalf("re-register: %+v %v", again, err)
	}
	// A rebuild adds a row; the name resolves to the newest.
	rebuilt := model.AMI{Name: "ubuntu-24.04", ImageID: strings.Repeat("2", 64)}
	if _, err := s.RegisterAMIs(ctx, []model.AMI{rebuilt}, model.DefaultAMIName, time.Unix(3000, 0)); err != nil {
		t.Fatal(err)
	}
	var newest model.AMI
	if err := s.WithTx(ctx, func(tx *Tx) error { var err error; newest, err = tx.NewestAMI(ctx, "ubuntu-24.04"); return err }); err != nil || newest.ImageID != rebuilt.ImageID {
		t.Fatalf("newest: %+v %v", newest, err)
	}
	page, err := s.ListAMIPage(ctx, "", 10)
	if err != nil || len(page) != 2 {
		t.Fatalf("both builds stay listed: %+v %v", page, err)
	}
	if _, err := s.RegisterAMIs(ctx, []model.AMI{{Name: "bad", ImageID: "nephos-ubuntu:dev"}}, model.DefaultAMIName, t0); err == nil {
		t.Fatal("a tag was registered as an image ID")
	}
}
