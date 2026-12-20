package model

import (
	"regexp"
	"time"
)

// DefaultAMIName is the built-in AMI a run without --ami launches.
const DefaultAMIName = "ubuntu-24.04"

// AMI is a launchable image. ImageID is the Podman image ID (the OCI config
// digest), which Podman runs by ID, never by tag.
type AMI struct {
	ID, Name, Description, ImageID string
	CreatedAt                      time.Time
}

var imageIDPattern = regexp.MustCompile("^[0-9a-f]{64}$")

// ValidImageID reports whether id is a full 64-hex image ID.
func ValidImageID(id string) bool { return imageIDPattern.MatchString(id) }

// AMIIDFor derives the stable ami- ID of an image: identical builds share it.
func AMIIDFor(imageID string) string { return "ami-" + imageID[:17] }

// Hostname is the instance hostname EC2 gives a private IPv4 address,
// ip-10-0-1-4 for 10.0.1.4. It is set when the container is created.
func Hostname(privateIP string) string {
	b := []byte("ip-" + privateIP)
	for i := range b {
		if b[i] == '.' {
			b[i] = '-'
		}
	}
	return string(b)
}
