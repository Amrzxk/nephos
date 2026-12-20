package model

import (
	"strings"
	"testing"
)

func TestAMIHelpers(t *testing.T) {
	id := "0123456789abcdef" + strings.Repeat("e", 48)
	if !ValidImageID(id) || ValidImageID("nephos-ubuntu:dev") || ValidImageID(strings.ToUpper(id)) || ValidImageID(id[:63]) {
		t.Fatal("image ID validation")
	}
	if got := AMIIDFor(id); got != "ami-0123456789abcdefe" {
		t.Fatalf("AMIIDFor=%s", got)
	}
	if got := Hostname("10.0.1.4"); got != "ip-10-0-1-4" {
		t.Fatalf("Hostname=%s", got)
	}
}
