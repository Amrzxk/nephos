// Package dns is the VPC resolver: the private DNS names of a VPC's instances
// from current state, and everything else forwarded to the appliance's own
// resolvers, as Amazon's DNS server does in a VPC.
package dns

import (
	"context"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/Amrzxk/nephos/internal/model"
)

const (
	// answerTTL is the lifetime in seconds of every answer, positive or not.
	answerTTL    = 60
	headerLength = 12

	typeIXFR = dnsmessage.Type(251)
)

// Source answers from current state, so a changed attribute or a new instance
// shows in the next query.
type Source interface {
	GetVPC(ctx context.Context, workspaceID, id string) (model.VPC, error)
	MetadataByAddress(ctx context.Context, vpcID string, address netip.Addr) (metadata model.InstanceMetadata, found bool, err error)
}

// reply is what to do with a query: send message, forward it, or, when both
// are empty, drop it.
type reply struct {
	message []byte
	forward bool
}

// answer decides one query. An error means that state could not be read.
func answer(ctx context.Context, source Source, workspaceID, vpcID string, query []byte) (reply, error) {
	var parser dnsmessage.Parser
	header, err := parser.Start(query)
	if isQuery := err == nil && !header.Response; !isQuery {
		return reply{}, nil // Answering could start a loop.
	}
	if header.OpCode != 0 {
		return respond(header, nil, dnsmessage.RCodeNotImplemented)
	}
	questions, err := parser.AllQuestions()
	if err != nil || len(questions) != 1 {
		return respond(header, nil, dnsmessage.RCodeFormatError)
	}
	question := &questions[0]
	vpc, err := source.GetVPC(ctx, workspaceID, vpcID)
	if err != nil {
		return reply{}, fmt.Errorf("read DNS attributes of VPC %s: %w", vpcID, err)
	}
	if !vpc.EnableDNSSupport || question.Class != dnsmessage.ClassINET || question.Type == dnsmessage.TypeAXFR || question.Type == typeIXFR {
		return respond(header, question, dnsmessage.RCodeRefused)
	}
	name := strings.ToLower(strings.TrimSuffix(question.Name.String(), "."))
	if zone, ok := privateZone(name); ok {
		address, exists := parsePrivateName(name)
		if exists {
			exists, err = nameExists(ctx, source, &vpc, address, name)
			if err != nil {
				return reply{}, err
			}
		}
		if !exists {
			return respondNegative(header, question, zone, !isPrivateParent(name))
		}
		return respondRecord(header, question, zone, dnsmessage.TypeA, &dnsmessage.AResource{A: address.As4()})
	}
	if address, octets, ok := parseReverse(name); ok && (vpc.CIDRBlock.Contains(address) || neverPublic(address)) {
		return answerReverse(ctx, source, &vpc, header, question, address, octets)
	}
	if privateIPv6Reverse(name) {
		return respondNegative(header, question, "ip6.arpa.", true)
	}
	if !strings.Contains(name, ".") && (question.Type == dnsmessage.TypeA || question.Type == dnsmessage.TypeAAAA) {
		// A host name without a domain: a neighbor of the appliance might
		// have it, but nothing in the VPC does.
		return respondNegative(header, question, ".", true)
	}
	return reply{forward: true}, nil
}

func answerReverse(ctx context.Context, source Source, vpc *model.VPC, header dnsmessage.Header, question *dnsmessage.Question, address netip.Addr, octets int) (reply, error) {
	const zone = "in-addr.arpa."
	if octets < 4 {
		return respondNegative(header, question, zone, false) // A parent of names that may exist.
	}
	if !vpc.EnableDNSHostnames || !vpc.CIDRBlock.Contains(address) {
		return respondNegative(header, question, zone, true)
	}
	metadata, found, err := source.MetadataByAddress(ctx, vpc.ID, address)
	if err != nil {
		return reply{}, err
	}
	if !found {
		return respondNegative(header, question, zone, true)
	}
	target, err := dnsmessage.NewName(model.PrivateDNSName(address.String(), model.Region(metadata.AvailabilityZone)) + ".")
	if err != nil {
		return reply{}, fmt.Errorf("name of %s: %w", address, err)
	}
	return respondRecord(header, question, zone, dnsmessage.TypePTR, &dnsmessage.PTRResource{PTR: target})
}

// nameExists reports whether an instance of the VPC has this private name.
// A stopped instance keeps its address, and so its name.
func nameExists(ctx context.Context, source Source, vpc *model.VPC, address netip.Addr, name string) (bool, error) {
	if !vpc.EnableDNSHostnames || !vpc.CIDRBlock.Contains(address) {
		return false, nil
	}
	metadata, found, err := source.MetadataByAddress(ctx, vpc.ID, address)
	if err != nil || !found {
		return false, err
	}
	return model.PrivateDNSName(address.String(), model.Region(metadata.AvailabilityZone)) == name, nil
}

// privateZone claims everything under .internal, which is reserved for
// private use, so none of it is ever forwarded.
func privateZone(name string) (zone string, ok bool) {
	switch {
	case name == "compute.internal" || strings.HasSuffix(name, ".compute.internal"):
		return "compute.internal.", true
	case name == "internal" || strings.HasSuffix(name, ".internal"):
		return "internal.", true
	}
	return "", false
}

// isPrivateParent reports the names above the private names of instances.
// They exist, so a question for one gets an empty answer, not NXDOMAIN, which
// would deny the names below it too (RFC 8020).
func isPrivateParent(name string) bool {
	return name == "internal" || name == "compute.internal" || name == model.LocalRegion+".compute.internal"
}

// parsePrivateName reads the address in ip-10-0-1-4.<region>.compute.internal.
func parsePrivateName(name string) (netip.Addr, bool) {
	host, _, _ := strings.Cut(name, ".")
	digits, ok := strings.CutPrefix(host, "ip-")
	if !ok || strings.Count(digits, "-") != 3 {
		return netip.Addr{}, false
	}
	address, err := netip.ParseAddr(strings.ReplaceAll(digits, "-", "."))
	return address, err == nil && address.Is4()
}

// parseReverse reads 4.1.0.10.in-addr.arpa, or a parent of such a name with
// fewer octets, whose missing octets are zero.
func parseReverse(name string) (address netip.Addr, octets int, ok bool) {
	digits, ok := strings.CutSuffix(name, ".in-addr.arpa")
	if !ok {
		return netip.Addr{}, 0, false
	}
	labels := strings.Split(digits, ".")
	if len(labels) > 4 {
		return netip.Addr{}, 0, false
	}
	var bytes [4]byte
	for i, label := range labels {
		octet, err := strconv.ParseUint(label, 10, 8)
		if err != nil || strconv.FormatUint(octet, 10) != label {
			return netip.Addr{}, 0, false
		}
		bytes[len(labels)-1-i] = byte(octet)
	}
	return netip.AddrFrom4(bytes), len(labels), true
}

var carrierGradeNAT = netip.PrefixFrom(netip.AddrFrom4([4]byte{100, 64, 0, 0}), 10)

// neverPublic reports addresses that no public DNS server knows, so asking
// one would only reveal them.
func neverPublic(address netip.Addr) bool {
	return address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() || carrierGradeNAT.Contains(address)
}

// privateIPv6Reverse reports reverse names below fc00::/7 and fe80::/10.
func privateIPv6Reverse(name string) bool {
	for _, zone := range []string{"c.f", "d.f", "8.e.f", "9.e.f", "a.e.f", "b.e.f"} {
		if strings.HasSuffix("."+name, "."+zone+".ip6.arpa") {
			return true
		}
	}
	return false
}
