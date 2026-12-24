package api

import (
	"net/http"
	"slices"
	"testing"
)

func TestKeyPairContract(t *testing.T) {
	doc := contract(t)
	collection := "/v1/workspaces/{workspace}/key-pairs"
	for _, tc := range []struct {
		method, path, id, schema string
		status                   int
	}{
		{http.MethodPost, collection, "createKeyPair", "CreatedKeyPair", 201},
		{http.MethodPost, collection + "/import", "importKeyPair", "KeyPair", 201},
		{http.MethodGet, collection, "listKeyPairs", "KeyPairsPage", 200},
		{http.MethodGet, collection + "/{id}", "getKeyPair", "KeyPair", 200},
		{http.MethodDelete, collection + "/{id}", "deleteKeyPair", "KeyPair", 200},
	} {
		t.Run(tc.id, func(t *testing.T) {
			op := operation(t, doc, tc.path, tc.method)
			if op.OperationID != tc.id {
				t.Errorf("operationId=%q, want %q", op.OperationID, tc.id)
			}
			if op.Security == nil || len(*op.Security) != 1 {
				t.Fatal("key pair operations must require bearer authentication")
			}
			response := op.Responses.Status(tc.status)
			if response == nil || response.Value == nil {
				t.Fatalf("missing %d response", tc.status)
			}
			if media := response.Value.Content["application/json"]; media == nil || media.Schema == nil || media.Schema.Ref != "#/components/schemas/"+tc.schema {
				t.Errorf("response must reference %s", tc.schema)
			}
			for _, status := range []int{400, 401, 404, 409} {
				if op.Responses.Status(status) == nil {
					t.Errorf("missing typed %d error", status)
				}
			}
			// ADR-0012: a create replay would have to store the private key.
			if got, want := hasParameter(op, "header", "Idempotency-Key"), tc.id == "importKeyPair"; got != want {
				t.Errorf("Idempotency-Key offered=%v, want %v", got, want)
			}
		})
	}
	// A private key may appear in the create response and nowhere else.
	for name, ref := range doc.Components.Schemas {
		if got, want := ref.Value.Properties["private_key"] != nil, name == "CreatedKeyPair"; got != want {
			t.Errorf("schema %s has private_key=%v", name, got)
		}
	}
	pair := doc.Components.Schemas["KeyPair"].Value
	for _, field := range []string{"id", "name", "key_type", "public_key", "fingerprint", "created_at"} {
		if !slices.Contains(pair.Required, field) {
			t.Errorf("KeyPair.%s must be required", field)
		}
	}
}
