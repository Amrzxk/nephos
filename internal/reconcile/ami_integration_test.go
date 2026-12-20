//go:build integration

package reconcile

import (
	"testing"

	"github.com/Amrzxk/nephos/internal/compute"
	"github.com/Amrzxk/nephos/internal/model"
)

// builtinAMI reads the AMI the fixture appliance imported at start.
func builtinAMI(t *testing.T) model.AMI {
	t.Helper()
	amis, err := compute.ReadAMIManifest(compute.AMIManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	return amis[0]
}
