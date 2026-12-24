package api

import (
	"net/http"
	"slices"
	"testing"
)

func TestInstanceContract(t *testing.T) {
	doc := contract(t)
	collection := "/v1/workspaces/{workspace}/instances"
	for _, tc := range []struct {
		method, path, id, schema string
		status                   int
	}{
		{http.MethodPost, collection, "runInstance", "Instance", 201},
		{http.MethodGet, collection, "listInstances", "InstancesPage", 200},
		{http.MethodGet, collection + "/{id}", "getInstance", "Instance", 200},
		{http.MethodDelete, collection + "/{id}", "terminateInstance", "Instance", 202},
		{http.MethodPost, collection + "/{id}/stop", "stopInstance", "Instance", 202},
		{http.MethodPost, collection + "/{id}/start", "startInstance", "Instance", 202},
		{http.MethodPost, collection + "/{id}/reboot", "rebootInstance", "Instance", 202},
		{http.MethodGet, collection + "/{id}/console-output", "getInstanceConsoleOutput", "ConsoleOutput", 200},
		{http.MethodGet, "/v1/workspaces/{workspace}/amis", "listAmis", "AmisPage", 200},
		{http.MethodGet, "/v1/workspaces/{workspace}/amis/{id}", "getAmi", "Ami", 200},
	} {
		t.Run(tc.id, func(t *testing.T) {
			op := operation(t, doc, tc.path, tc.method)
			if op.OperationID != tc.id {
				t.Errorf("operationId=%q, want %q", op.OperationID, tc.id)
			}
			if op.Security == nil || len(*op.Security) != 1 {
				t.Fatal("instance operation must require bearer authentication")
			}
			if _, ok := (*op.Security)[0]["bearerAuth"]; !ok {
				t.Error("bearerAuth absent")
			}
			response := op.Responses.Status(tc.status)
			if response == nil || response.Value == nil {
				t.Fatalf("missing %d response", tc.status)
			}
			media := response.Value.Content["application/json"]
			if media == nil || media.Schema == nil || media.Schema.Ref != "#/components/schemas/"+tc.schema {
				t.Errorf("response must reference %s", tc.schema)
			}
			for _, status := range []int{400, 401, 404, 409} {
				ref := op.Responses.Status(status)
				if ref == nil || ref.Value == nil || ref.Value.Content["application/json"] == nil {
					t.Errorf("missing typed %d error", status)
				}
			}
			if tc.id == "runInstance" {
				if !hasParameter(op, "header", "Idempotency-Key") {
					t.Error("Idempotency-Key absent")
				}
				if op.RequestBody == nil || op.RequestBody.Value == nil || !op.RequestBody.Value.Required {
					t.Fatal("required request body absent")
				}
				media := op.RequestBody.Value.Content["application/json"]
				if media == nil || media.Schema == nil || media.Schema.Ref != "#/components/schemas/RunInstanceRequest" {
					t.Error("RunInstanceRequest absent")
				}
			}
			if tc.id != "runInstance" && op.RequestBody != nil {
				t.Error("instance actions take no request body")
			}
			if tc.id == "runInstance" || tc.id == "startInstance" {
				ref := op.Responses.Status(503)
				if ref == nil || ref.Value == nil || ref.Value.Content["application/json"] == nil {
					t.Error("missing typed 503 for InsufficientInstanceCapacity")
				}
			}
			if tc.id == "listInstances" || tc.id == "listAmis" {
				for _, parameter := range []string{"limit", "page_token"} {
					if !hasParameter(op, "query", parameter) {
						t.Errorf("missing %s", parameter)
					}
				}
			}
		})
	}
	for _, tc := range []struct {
		name   string
		fields []string
	}{
		{"RunInstanceRequest", []string{"name", "subnet_id"}},
		{"Instance", []string{"id", "name", "instance_type", "state", "state_reason", "generation", "observed_generation"}},
		{"InstancesPage", []string{"items"}},
		{"ConsoleOutput", []string{"instance_id", "output", "timestamp"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := doc.Components.Schemas[tc.name]
			if ref == nil || ref.Value == nil {
				t.Fatalf("schema %s absent", tc.name)
			}
			schema := ref.Value
			if schema.AdditionalProperties.Has == nil || *schema.AdditionalProperties.Has {
				t.Error("schema permits unknown fields")
			}
			for _, field := range tc.fields {
				if schema.Properties[field] == nil || !slices.Contains(schema.Required, field) {
					t.Errorf("%s must be present and required", field)
				}
			}
			if tc.name == "RunInstanceRequest" {
				if len(schema.Properties) != 8 || len(schema.Required) != 2 {
					t.Error("run request must be name and subnet_id plus optional instance_type, ami, key_name, user_data, user_data_base64 and metadata_options")
				}
				for _, field := range []string{"user_data", "user_data_base64", "metadata_options"} {
					if schema.Properties[field] == nil {
						t.Errorf("%s must be an optional run field (Terraform's aws_instance.%s)", field, field)
					}
				}
				if schema.Properties["key_name"] == nil {
					t.Error("key_name must be an optional run field (Terraform's aws_instance.key_name)")
				}
				if ami := schema.Properties["ami"]; ami == nil || slices.Contains(schema.Required, "ami") {
					t.Error("ami must be an optional run field (Terraform's aws_instance.ami)")
				}
				if instanceType := schema.Properties["instance_type"]; instanceType == nil || instanceType.Value == nil ||
					len(instanceType.Value.AllOf) != 1 || instanceType.Value.AllOf[0].Ref != "#/components/schemas/InstanceType" {
					t.Error("instance_type must reference InstanceType")
				}
			}
			if tc.name == "Instance" {
				if schema.Properties["user_data"] != nil || schema.Properties["user_data_base64"] != nil {
					t.Error("an instance response must not return user data")
				}
				// A terminated instance has released these; they are optional.
				for _, field := range []string{"subnet_id", "private_ip", "eni_id"} {
					if schema.Properties[field] == nil || slices.Contains(schema.Required, field) {
						t.Errorf("%s must be present and optional", field)
					}
				}
			}
			if tc.name == "InstancesPage" && schema.Properties["next_page_token"] == nil {
				t.Error("next_page_token absent")
			}
		})
	}
}

func TestConsoleContract(t *testing.T) {
	doc := contract(t)
	op := operation(t, doc, "/v1/workspaces/{workspace}/instances/{id}/console", http.MethodGet)
	if op.OperationID != "getInstanceConsole" {
		t.Errorf("operationId=%q", op.OperationID)
	}
	if op.Security == nil || len(*op.Security) != 1 {
		t.Fatal("console must require bearer authentication")
	}
	if _, ok := (*op.Security)[0]["bearerAuth"]; !ok {
		t.Error("bearerAuth absent")
	}
	if op.Responses.Status(http.StatusSwitchingProtocols) == nil {
		t.Error("WebSocket 101 response absent")
	}
	for _, status := range []int{400, 401, 404, 409} {
		if op.Responses.Status(status) == nil {
			t.Errorf("typed %d error absent", status)
		}
	}
}

func TestInstanceTypeContract(t *testing.T) {
	ref := contract(t).Components.Schemas["InstanceType"]
	if ref == nil || ref.Value == nil {
		t.Fatal("InstanceType schema absent")
	}
	var got []string
	for _, value := range ref.Value.Enum {
		name, _ := value.(string)
		got = append(got, name)
	}
	if want := []string{"t3.nano", "t3.micro", "t3.small", "t3.medium"}; !slices.Equal(got, want) {
		t.Fatalf("InstanceType enum = %v, want %v", got, want)
	}
}
