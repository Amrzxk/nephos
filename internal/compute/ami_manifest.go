package compute

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/Amrzxk/nephos/internal/model"
)

// AMIManifestPath lists the AMIs the appliance image ships (written by
// `make ami`). The entrypoint imports them; nephosd registers them.
const AMIManifestPath = "/usr/local/share/nephos/amis.json"

// BuiltinAMITag is the local tag of the built-in AMI. Only test fixtures that
// run Podman directly use it; instances run by image ID.
const BuiltinAMITag = "localhost/nephos-ami/ubuntu-24.04:latest"

// ReadAMIManifest parses an AMI manifest and validates every entry.
func ReadAMIManifest(path string) ([]model.AMI, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read AMI manifest: %w", err)
	}
	var entries []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		ImageID     string `json:"image_id"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("decode AMI manifest %s: %w", path, err)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("AMI manifest %s lists no AMIs", path)
	}
	amis := make([]model.AMI, 0, len(entries))
	for _, entry := range entries {
		if entry.Name == "" || !model.ValidImageID(entry.ImageID) {
			return nil, fmt.Errorf("AMI manifest %s has an invalid entry %q", path, entry.Name)
		}
		amis = append(amis, model.AMI{Name: entry.Name, Description: entry.Description, ImageID: entry.ImageID})
	}
	return amis, nil
}
