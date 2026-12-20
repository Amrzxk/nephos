package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/Amrzxk/nephos/internal/compute"
	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/store"
)

// registerAMIs records the AMIs the appliance image ships. Each must already
// be in runtime storage (the entrypoint imports it), or the daemon refuses to
// start: an AMI row whose image is missing would only fail later, per launch.
func registerAMIs(ctx context.Context, s *store.Store, runtime compute.Runtime, manifest string) error {
	amis, err := compute.ReadAMIManifest(manifest)
	if err != nil {
		return err
	}
	for i := range amis {
		if err := runtime.EnsureImage(ctx, amis[i].ImageID); err != nil {
			return fmt.Errorf("built-in AMI %s: %w", amis[i].Name, err)
		}
	}
	registered, err := s.RegisterAMIs(ctx, amis, model.DefaultAMIName, time.Now().UTC())
	if err != nil {
		return err
	}
	for i := range registered {
		slog.Info("AMI available", "ami_id", registered[i].ID, "name", registered[i].Name, "image_id", registered[i].ImageID)
	}
	return nil
}
