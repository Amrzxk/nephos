package model

import (
	"net/netip"
	"strings"
	"time"
)

// MetadataAddress is where every instance finds its metadata service, as in
// EC2. The VPC router holds it.
var MetadataAddress = netip.AddrFrom4([4]byte{169, 254, 169, 254})

// ResolverAddress is where every VPC's DNS resolver answers, besides the VPC
// range plus two. It is the same in every VPC, so the AMI can name it.
var ResolverAddress = netip.AddrFrom4([4]byte{169, 254, 169, 253})

// LocalRegion is the only Region; its Availability Zones are local-1a to c.
const LocalRegion = "local-1"

// LinkLocalRange holds MetadataAddress and ResolverAddress. No VPC may overlap it, or an instance
// could be given the metadata service's own address.
var LinkLocalRange = netip.PrefixFrom(netip.AddrFrom4([4]byte{169, 254, 0, 0}), 16)

// Metadata option values, named as in the EC2 API.
const (
	MetadataEnabled        = "enabled"
	MetadataDisabled       = "disabled"
	MetadataTokensOptional = "optional"
	MetadataTokensRequired = "required"
	// MaxMetadataHopLimit is EC2's upper bound for the token hop limit.
	MaxMetadataHopLimit = 64
)

// MaxUserDataBytes is EC2's user data limit, before base64 encoding.
const MaxUserDataBytes = 16 * 1024

// MetadataOptions controls an instance's metadata service.
type MetadataOptions struct {
	HTTPEndpoint string
	HTTPTokens   string
	// HTTPPutResponseHopLimit is the IP TTL of the response that carries an
	// IMDSv2 token. At 1 it cannot pass a router inside the instance.
	HTTPPutResponseHopLimit int
}

// DefaultMetadataOptions are the EC2 API's defaults.
func DefaultMetadataOptions() MetadataOptions {
	return MetadataOptions{HTTPEndpoint: MetadataEnabled, HTTPTokens: MetadataTokensOptional, HTTPPutResponseHopLimit: 1}
}

// InstanceMetadata is what the metadata service knows about one caller. User
// data is read separately, only when it is asked for.
type InstanceMetadata struct {
	Instance         Instance
	VPCID            string
	VPCCIDRBlock     string
	SubnetCIDRBlock  string
	AvailabilityZone string
	CreatedAt        time.Time
	HasUserData      bool
}

// Region is the Region of an Availability Zone: local-1 for local-1a.
func Region(availabilityZone string) string {
	return strings.TrimRight(availabilityZone, "abcdefghijklmnopqrstuvwxyz")
}

// PrivateDNSName is the private DNS name of an address in a Region, such as
// ip-10-0-1-4.local-1.compute.internal.
func PrivateDNSName(privateIP, region string) string {
	return Hostname(privateIP) + "." + region + ".compute.internal"
}
