package imds

import (
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
)

// apiVersions is the index served at "/". cloud-init reads it and then asks
// for a dated version, never "latest"; without the dated paths it gives up
// and still reports success (SP4 finding 1). Every version serves the same
// tree.
var apiVersions = []string{
	"1.0", "2007-01-19", "2007-03-01", "2007-08-29", "2007-10-10", "2007-12-15",
	"2008-02-01", "2008-09-01", "2009-04-04", "2011-01-01", "2011-05-01", "2012-01-12",
	"2014-02-25", "2014-11-05", "2015-10-20", "2016-04-19", "2016-06-30", "2016-09-02",
	"2018-03-28", "2018-08-17", "2018-09-24", "2019-10-01", "2020-10-27", "2021-01-03",
	"2021-03-23", "2021-07-15", "2022-09-24", "2024-04-11", "latest",
}

const (
	userDataPath         = "user-data"
	identityDocumentPath = "dynamic/instance-identity/document"
	// accountID stands for the account every EC2 resource belongs to; Nephos
	// has none.
	accountID = "000000000000"
)

// leaves maps every metadata path below a version to its value. Only facts
// Nephos knows are listed: there are no IAM credentials, no signed identity
// and, until security groups exist, no security-groups entry.
func leaves(m model.InstanceMetadata) (map[string]string, error) {
	instance := &m.Instance
	region := model.Region(m.AvailabilityZone)
	address := instance.ENI.PrivateIP.String()
	name := model.PrivateDNSName(address, region)
	tree := map[string]string{
		"meta-data/hostname":                    name,
		"meta-data/instance-id":                 instance.ID,
		"meta-data/instance-type":               instance.InstanceType,
		"meta-data/local-hostname":              name,
		"meta-data/local-ipv4":                  address,
		"meta-data/mac":                         instance.ENI.MACAddress,
		"meta-data/placement/availability-zone": m.AvailabilityZone,
		"meta-data/placement/region":            region,
	}
	// cloud-init warns when the primary interface is missing here.
	for key, value := range map[string]string{
		"device-number":          "0",
		"interface-id":           instance.ENI.ID,
		"local-hostname":         name,
		"local-ipv4s":            address,
		"mac":                    instance.ENI.MACAddress,
		"owner-id":               accountID,
		"subnet-id":              instance.ENI.SubnetID,
		"subnet-ipv4-cidr-block": m.SubnetCIDRBlock,
		"vpc-id":                 m.VPCID,
		"vpc-ipv4-cidr-block":    m.VPCCIDRBlock,
		"vpc-ipv4-cidr-blocks":   m.VPCCIDRBlock,
	} {
		tree["meta-data/network/interfaces/macs/"+instance.ENI.MACAddress+"/"+key] = value
	}
	// An M1 instance predates AMIs and has none to report.
	if instance.AMIID != "" {
		tree["meta-data/ami-id"] = instance.AMIID
	}
	if instance.PublicKey != "" {
		tree["meta-data/public-keys/0/openssh-key"] = instance.PublicKey
	}
	document, err := identityDocument(m, region)
	if err != nil {
		return nil, err
	}
	tree[identityDocumentPath] = document
	return tree, nil
}

func identityDocument(m model.InstanceMetadata, region string) (string, error) {
	architecture := runtime.GOARCH
	if architecture == "amd64" {
		architecture = "x86_64"
	}
	document, err := json.MarshalIndent(struct {
		AccountID        string  `json:"accountId"`
		Architecture     string  `json:"architecture"`
		AvailabilityZone string  `json:"availabilityZone"`
		ImageID          *string `json:"imageId"`
		InstanceID       string  `json:"instanceId"`
		InstanceType     string  `json:"instanceType"`
		PendingTime      string  `json:"pendingTime"`
		PrivateIP        string  `json:"privateIp"`
		Region           string  `json:"region"`
		Version          string  `json:"version"`
	}{
		AccountID: accountID, Architecture: architecture, AvailabilityZone: m.AvailabilityZone,
		ImageID: optional(m.Instance.AMIID), InstanceID: m.Instance.ID, InstanceType: m.Instance.InstanceType,
		PendingTime: m.CreatedAt.UTC().Format(time.RFC3339), PrivateIP: m.Instance.ENI.PrivateIP.String(),
		Region: region, Version: "2017-09-30",
	}, "", "  ")
	return string(document), err
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// listing returns a directory's entries, or false when path is not one. A
// subdirectory's name ends in a slash. public-keys is EC2's exception: it
// lists index=name, and cloud-init relies on that form.
func listing(tree map[string]string, path string, m model.InstanceMetadata) (string, bool) {
	if path == "/" {
		return "", false // "/latest//" names nothing
	}
	path = strings.TrimSuffix(path, "/")
	if path == "meta-data/public-keys" && m.Instance.PublicKey != "" {
		return "0=" + m.Instance.KeyName, true
	}
	prefix := path + "/"
	if path == "" {
		prefix = ""
	}
	var entries []string
	for leaf := range tree {
		rest, ok := strings.CutPrefix(leaf, prefix)
		if !ok {
			continue
		}
		entry, _, isDirectory := strings.Cut(rest, "/")
		// The top level lists "meta-data" without a slash, as EC2 does.
		if isDirectory && path != "" {
			entry += "/"
		}
		entries = append(entries, entry)
	}
	if path == "" && m.HasUserData {
		entries = append(entries, userDataPath)
	}
	if len(entries) == 0 {
		return "", false
	}
	slices.Sort(entries)
	return strings.Join(slices.Compact(entries), "\n"), true
}
