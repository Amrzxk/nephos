package main

import (
	"context"
	"strings"
	"testing"
)

func TestVPCDNSCommands(t *testing.T) {
	cfg := realResourceAPI(t)
	for _, tc := range []struct {
		args []string
		code int
		want string // in stdout on success, otherwise in stderr
	}{
		{[]string{"vpc", "create", "plain", "--cidr-block", "10.0.0.0/16"}, 0, "dns_support=true\tdns_hostnames=false"},
		{[]string{"vpc", "create", "named", "--cidr-block", "10.0.0.0/16", "--enable-dns-hostnames"}, 0, "dns_support=true\tdns_hostnames=true"},
		{[]string{"vpc", "modify", "plain", "--enable-dns-hostnames"}, 0, "dns_support=true\tdns_hostnames=true"},
		{[]string{"vpc", "modify", "plain", "--enable-dns-support=false"}, 0, "dns_support=false\tdns_hostnames=true"},
		{[]string{"vpc", "describe", "plain"}, 0, "dns_support=false\tdns_hostnames=true"},
		{[]string{"vpc", "modify", "plain", "--enable-dns-hostnames"}, 1, "InvalidParameterCombination"},
		{[]string{"vpc", "modify", "plain"}, exitUsage, "--enable-dns-support or --enable-dns-hostnames is required"},
		{[]string{"vpc", "modify", "absent", "--enable-dns-support"}, 1, "not found"},
		{[]string{"subnet", "modify", "plain"}, exitUsage, `unknown subnet command "modify"`},
		{[]string{"vpc", "delete", "plain", "--enable-dns-support"}, exitUsage, "flag provided but not defined"},
	} {
		code, out, errOut := runCLIWithAPI(context.Background(), t, cfg, tc.args...)
		text := out
		if tc.code != 0 {
			text = errOut
		}
		if code != tc.code || !strings.Contains(text, tc.want) {
			t.Errorf("%v: code=%d out=%q err=%q", tc.args, code, out, errOut)
		}
	}
}
