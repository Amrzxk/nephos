package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Amrzxk/nephos/internal/service"
)

// applianceCapacity derives the instance capacity from the appliance's own
// cgroup memory limit, so the check does not depend on the host's memory.
// Instance limits may overcommit that memory DefaultMemoryOvercommit times
// (ARCHITECTURE §12). The entrypoint refuses to start without a finite
// limit; outside the appliance the limit may be "max", and MemTotal is used.
func applianceCapacity(memoryMaxPath, meminfoPath string) (service.Capacity, error) {
	capacity := service.Capacity{MaxInstances: service.DefaultMaxInstances}
	raw, err := os.ReadFile(memoryMaxPath)
	if err != nil {
		return capacity, fmt.Errorf("read appliance memory limit: %w", err)
	}
	var memory int64
	if value := strings.TrimSpace(string(raw)); value != "max" {
		memory, err = strconv.ParseInt(value, 10, 64)
		if err != nil || memory <= 0 {
			return capacity, fmt.Errorf("parse appliance memory limit %q: invalid value", value)
		}
	} else if memory, err = memTotal(meminfoPath); err != nil {
		return capacity, err
	}
	capacity.InstanceMemoryBytes = memory * service.DefaultMemoryOvercommit
	return capacity, nil
}

// daemonOOMScoreAdj makes the kernel prefer instance processes over nephosd
// when overcommitted instances exhaust the appliance's memory together. Only
// nephosd and the short-lived nft and ip helpers it starts inherit it; Podman
// and the instances are started by the entrypoint's Podman service.
const daemonOOMScoreAdj = "-900"

func protectFromOOM(path string) error {
	if err := os.WriteFile(path, []byte(daemonOOMScoreAdj), 0); err != nil {
		return fmt.Errorf("lower nephosd OOM score: %w", err)
	}
	return nil
}

func memTotal(path string) (int64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", path, err)
	}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 3 && fields[0] == "MemTotal:" && fields[2] == "kB" {
			kb, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil || kb <= 0 {
				return 0, fmt.Errorf("parse MemTotal %q: invalid value", fields[1])
			}
			return kb << 10, nil
		}
	}
	return 0, fmt.Errorf("%s has no MemTotal line", path)
}
