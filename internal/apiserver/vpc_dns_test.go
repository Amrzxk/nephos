package apiserver

import (
	"net/http"
	"testing"
)

func TestModifyVpcDNS(t *testing.T) {
	h := resourceAPI(t)
	vpcs := "/v1/workspaces/default/vpcs"
	created := readObject(t, apiRequest(h, http.MethodPost, vpcs, `{"name":"lab","cidr_block":"10.0.0.0/16"}`, ""))
	if created["enable_dns_support"] != true || created["enable_dns_hostnames"] != false {
		t.Fatalf("defaults: %v", created)
	}
	id, _ := created["id"].(string)
	for _, tc := range []struct {
		path, body string
		status     int
		code       any
	}{
		{vpcs + "/" + id, `{"enable_dns_hostnames":true}`, 200, nil},
		{vpcs + "/" + id, `{}`, 400, "MissingParameter"},
		{vpcs + "/" + id, `{"cidr_block":"10.1.0.0/16"}`, 400, "InvalidParameterValue"},
		{vpcs + "/" + id, `{"enable_dns_hostnames":"yes"}`, 400, "InvalidParameterValue"},
		{vpcs + "/vpc-fffffffffffffffff", `{"enable_dns_support":true}`, 404, "InvalidVpcID.NotFound"},
		{"/v1/workspaces/other/vpcs/" + id, `{"enable_dns_support":true}`, 404, "InvalidWorkspace.NotFound"},
	} {
		rec := apiRequest(h, http.MethodPatch, tc.path, tc.body, "")
		if got := readObject(t, rec); rec.Code != tc.status || got["code"] != tc.code {
			t.Errorf("PATCH %s %s: %d %v", tc.path, tc.body, rec.Code, got)
		}
	}
	if got := readObject(t, apiRequest(h, http.MethodGet, vpcs+"/"+id, "", "")); got["enable_dns_support"] != true || got["enable_dns_hostnames"] != true {
		t.Errorf("after the change: %v", got)
	}
}
