package apiserver

import (
	"context"
	"net/http"

	"github.com/Amrzxk/nephos/internal/apiserver/generated"
	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/service"
)

func (s *server) checkInstances(w http.ResponseWriter) bool {
	if s.instances != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "ServiceUnavailable", "instance service is not ready", "")
	return false
}

func instanceResponse(instance model.Instance) generated.Instance {
	response := generated.Instance{Id: instance.ID, Name: instance.Name,
		InstanceType: generated.InstanceType(instance.InstanceType), State: generated.InstanceState(instance.State),
		StateReason: instance.StateReason, Generation: instance.Generation, ObservedGeneration: instance.ObservedGeneration}
	if instance.AMIID != "" {
		ami := instance.AMIID
		response.Ami = &ami
	}
	if instance.KeyName != "" {
		keyName := instance.KeyName
		response.KeyName = &keyName
	}
	response.MetadataOptions = metadataOptionsResponse(instance.MetadataOptions)
	// A terminated instance has released its subnet placement, ENI and IP.
	if instance.ENI.ID != "" {
		subnet, address, eni := instance.SubnetID, instance.ENI.PrivateIP.String(), instance.ENI.ID
		response.SubnetId, response.PrivateIp, response.EniId = &subnet, &address, &eni
	}
	return response
}

func (s *server) RunInstance(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, params generated.RunInstanceParams) {
	if !checkWorkspace(w, workspace) || !s.checkInstances(w) {
		return
	}
	var body generated.RunInstanceRequest
	if !decodeBody(w, r, &body) || !required(w, body.Name, body.SubnetId) {
		return
	}
	key := ""
	if params.IdempotencyKey != nil {
		key = *params.IdempotencyKey
	}
	input := service.RunInstanceInput{Name: body.Name, SubnetID: body.SubnetId}
	if body.InstanceType != nil {
		input.InstanceType = string(*body.InstanceType)
	}
	if body.Ami != nil {
		input.AMI = *body.Ami
	}
	if body.KeyName != nil {
		input.KeyName = *body.KeyName
	}
	var ok bool
	if input.UserData, ok = decodeUserData(w, &body); !ok {
		return
	}
	if input.MetadataOptions, ok = requestedMetadataOptions(w, body.MetadataOptions); !ok {
		return
	}
	instance, err := s.instances.Run(r.Context(), input, key)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, instanceResponse(instance))
}

func (s *server) ListInstances(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, params generated.ListInstancesParams) {
	if !checkWorkspace(w, workspace) || !s.checkInstances(w) {
		return
	}
	limit, token := 0, ""
	if params.Limit != nil {
		limit = *params.Limit
	}
	if params.PageToken != nil {
		token = *params.PageToken
	}
	page, err := s.instances.List(r.Context(), limit, token)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	response := generated.InstancesPage{Items: make([]generated.Instance, 0, len(page.Items))}
	for i := range page.Items {
		response.Items = append(response.Items, instanceResponse(page.Items[i]))
	}
	if page.NextPageToken != "" {
		response.NextPageToken = &page.NextPageToken
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *server) GetInstance(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, id generated.ResourceID) {
	if !checkWorkspace(w, workspace) || !s.checkInstances(w) {
		return
	}
	instance, err := s.instances.Get(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, instanceResponse(instance))
}

func (s *server) TerminateInstance(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, id generated.ResourceID) {
	if !checkWorkspace(w, workspace) || !s.checkInstances(w) {
		return
	}
	instance, err := s.instances.TerminateSnapshot(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, instanceResponse(instance))
}

func (s *server) StopInstance(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, id generated.ResourceID) {
	s.instancePower(w, r, workspace, id, s.instances.Stop)
}

func (s *server) StartInstance(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, id generated.ResourceID) {
	s.instancePower(w, r, workspace, id, s.instances.Start)
}

func (s *server) RebootInstance(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, id generated.ResourceID) {
	s.instancePower(w, r, workspace, id, s.instances.Reboot)
}

// instancePower serves one stop, start or reboot request. Taking a method
// value of a nil *service.Instances is safe; checkInstances runs before it is
// called.
func (s *server) instancePower(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, id generated.ResourceID,
	change func(context.Context, string) (model.Instance, error)) {
	if !checkWorkspace(w, workspace) || !s.checkInstances(w) {
		return
	}
	instance, err := change(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, instanceResponse(instance))
}
