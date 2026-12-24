package dns

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/Amrzxk/nephos/internal/model"
)

type fakeSource struct {
	vpc       model.VPC
	addresses map[string]string // address to Availability Zone
	err       error
}

func (f *fakeSource) GetVPC(context.Context, string, string) (model.VPC, error) { return f.vpc, f.err }

func (f *fakeSource) MetadataByAddress(_ context.Context, _ string, address netip.Addr) (model.InstanceMetadata, bool, error) {
	zone, found := f.addresses[address.String()]
	return model.InstanceMetadata{AvailabilityZone: zone}, found, nil
}

func newSource(support, hostnames bool) *fakeSource {
	return &fakeSource{vpc: model.VPC{ID: "vpc-a", WorkspaceID: "default", CIDRBlock: netip.MustParsePrefix("10.0.0.0/16"),
		EnableDNSSupport: support, EnableDNSHostnames: hostnames},
		// 10.9.0.4 cannot be in this VPC; it must not be answered even if the
		// store were wrong.
		addresses: map[string]string{"10.0.1.4": "local-1a", "10.0.2.4": "local-1b", "10.9.0.4": "local-1a"}}
}

func query(t *testing.T, name string, kind dnsmessage.Type, change func(*dnsmessage.Message)) []byte {
	t.Helper()
	message := dnsmessage.Message{Header: dnsmessage.Header{ID: 0xbeef, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: kind, Class: dnsmessage.ClassINET}}}
	if change != nil {
		change(&message)
	}
	packed, err := message.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return packed
}

const (
	webName  = "ip-10-0-1-4.local-1.compute.internal."
	typeA    = dnsmessage.TypeA
	typeAAAA = dnsmessage.TypeAAAA
	typePTR  = dnsmessage.TypePTR

	ok       = dnsmessage.RCodeSuccess
	nxdomain = dnsmessage.RCodeNameError
	refused  = dnsmessage.RCodeRefused
)

func TestAnswers(t *testing.T) {
	for _, tc := range []struct {
		name               string
		support, hostnames bool
		question           string
		kind               dnsmessage.Type
		code               dnsmessage.RCode
		record             string // the only answer; empty for none
		forward            bool
	}{
		{"private name", true, true, webName, typeA, ok, "10.0.1.4", false},
		{"in another zone's subnet", true, true, "ip-10-0-2-4.local-1.compute.internal.", typeA, ok, "10.0.2.4", false},
		{"any case", true, true, "IP-10-0-1-4.Local-1.Compute.INTERNAL.", typeA, ok, "10.0.1.4", false},
		{"any type", true, true, webName, dnsmessage.TypeALL, ok, "10.0.1.4", false},
		{"no IPv6 address, but the name exists", true, true, webName, typeAAAA, ok, "", false},
		{"no instance has the address", true, true, "ip-10-0-1-5.local-1.compute.internal.", typeA, nxdomain, "", false},
		{"address outside the VPC", true, true, "ip-10-9-0-4.local-1.compute.internal.", typeA, nxdomain, "", false},
		{"another region", true, true, "ip-10-0-1-4.local-2.compute.internal.", typeA, nxdomain, "", false},
		{"below an instance's name", true, true, "www." + webName, typeA, nxdomain, "", false},
		{"not an address", true, true, "ip-10-0-1-400.local-1.compute.internal.", typeA, nxdomain, "", false},
		{"parent name", true, true, "local-1.compute.internal.", typeA, ok, "", false},
		{"Docker's name for the host", true, true, "host.docker.internal.", typeA, nxdomain, "", false},
		{"reverse", true, true, "4.1.0.10.in-addr.arpa.", typePTR, ok, webName, false},
		{"reverse without an instance", true, true, "5.1.0.10.in-addr.arpa.", typePTR, nxdomain, "", false},
		{"reverse of a parent", true, true, "0.10.in-addr.arpa.", typePTR, ok, "", false},
		{"reverse of another private range", true, true, "1.1.168.192.in-addr.arpa.", typePTR, nxdomain, "", false},
		{"reverse of another VPC's address", true, true, "4.0.9.10.in-addr.arpa.", typePTR, nxdomain, "", false},
		{"reverse of a private IPv6 address", true, true, "1.0.0.0.d.f.ip6.arpa.", typePTR, nxdomain, "", false},
		{"public reverse", true, true, "8.8.8.8.in-addr.arpa.", typePTR, ok, "", true},
		{"public name", true, true, "example.com.", typeA, ok, "", true},
		{"public name that looks private", true, true, "ip-10-0-1-4.example.com.", typeA, ok, "", true},
		{"single label", true, true, "database.", typeA, nxdomain, "", false},
		{"top-level domain", true, true, "com.", dnsmessage.TypeNS, ok, "", true},
		{"zone transfer", true, true, "example.com.", dnsmessage.TypeAXFR, refused, "", false},

		{"hostnames off: private name", true, false, webName, typeA, nxdomain, "", false},
		{"hostnames off: reverse", true, false, "4.1.0.10.in-addr.arpa.", typePTR, nxdomain, "", false},
		{"hostnames off: public name", true, false, "example.com.", typeA, ok, "", true},
		{"support off: private name", false, true, webName, typeA, refused, "", false},
		{"support off: public name", false, true, "example.com.", typeA, refused, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := answer(context.Background(), newSource(tc.support, tc.hostnames), "default", "vpc-a", query(t, tc.question, tc.kind, nil))
			if err != nil || got.forward != tc.forward {
				t.Fatalf("forward=%v, %v", got.forward, err)
			}
			if tc.forward {
				if got.message != nil {
					t.Fatal("a forwarded query was also answered")
				}
				return
			}
			var response dnsmessage.Message
			if err := response.Unpack(got.message); err != nil {
				t.Fatal(err)
			}
			if response.ID != 0xbeef || !response.Response || !response.RecursionDesired || response.RCode != tc.code ||
				len(response.Questions) != 1 || response.Questions[0].Name.String() != tc.question {
				t.Fatalf("response %+v", response)
			}
			record := ""
			for _, answer := range response.Answers {
				switch body := answer.Body.(type) {
				case *dnsmessage.AResource:
					record += netip.AddrFrom4(body.A).String()
				case *dnsmessage.PTRResource:
					record += body.PTR.String()
				}
				if answer.Header.TTL != answerTTL {
					t.Errorf("TTL %d", answer.Header.TTL)
				}
			}
			if record != tc.record {
				t.Fatalf("answered %q, want %q", record, tc.record)
			}
			if wantSOA := tc.record == "" && tc.code != refused; wantSOA != (len(response.Authorities) == 1) {
				t.Fatalf("authorities %v", response.Authorities)
			}
		})
	}
}

func TestMalformedQueries(t *testing.T) {
	source := newSource(true, true)
	for name, message := range map[string][]byte{
		"empty": nil, "short": []byte("hello"),
		"a response": query(t, "example.com.", typeA, func(m *dnsmessage.Message) { m.Response = true }),
	} {
		if got, err := answer(context.Background(), source, "default", "vpc-a", message); err != nil || got.message != nil || got.forward {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	two := query(t, "example.com.", typeA, func(m *dnsmessage.Message) { m.Questions = append(m.Questions, m.Questions[0]) })
	whole := query(t, "example.com.", typeA, nil)
	for name, tc := range map[string]struct {
		message []byte
		code    dnsmessage.RCode
	}{
		"two questions":      {two, dnsmessage.RCodeFormatError},
		"truncated question": {whole[:len(whole)-3], dnsmessage.RCodeFormatError},
		"status request":     {query(t, "example.com.", typeA, func(m *dnsmessage.Message) { m.OpCode = 2 }), dnsmessage.RCodeNotImplemented},
		"chaos class":        {query(t, "version.bind.", dnsmessage.TypeTXT, func(m *dnsmessage.Message) { m.Questions[0].Class = dnsmessage.ClassCHAOS }), refused},
	} {
		got, err := answer(context.Background(), source, "default", "vpc-a", tc.message)
		var response dnsmessage.Message
		if err != nil || response.Unpack(got.message) != nil || response.RCode != tc.code || response.ID != 0xbeef {
			t.Errorf("%s: %+v, %v", name, response.Header, err)
		}
	}
}

func TestStateErrorsAnswerServerFailure(t *testing.T) {
	source := newSource(true, true)
	source.err = errors.New("database is closed")
	response := New(source).Resolver("default", "vpc-a").Respond(context.Background(), "udp", query(t, webName, typeA, nil))
	var message dnsmessage.Message
	if err := message.Unpack(response); err != nil || message.RCode != dnsmessage.RCodeServerFailure || message.ID != 0xbeef || len(message.Questions) != 1 {
		t.Fatalf("%+v, %v", message, err)
	}
}

func FuzzAnswer(f *testing.F) {
	f.Add([]byte("\xbe\xef\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x03www\x07example\x03com\x00\x00\x01\x00\x01"))
	f.Fuzz(func(t *testing.T, message []byte) {
		got, err := answer(context.Background(), newSource(true, true), "default", "vpc-a", message)
		if err != nil {
			t.Fatal(err)
		}
		if got.message != nil && messageID(got.message) != messageID(message) {
			t.Fatal("the response has another ID")
		}
		serverFailure(message)
	})
}
