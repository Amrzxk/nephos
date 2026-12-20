package apiserver

import (
	"net/http"

	"github.com/Amrzxk/nephos/internal/apiserver/generated"
	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/service"
)

// WithAMIs enables the AMI endpoints.
func WithAMIs(amis *service.AMIs) Option {
	return func(s *server) { s.amis = amis }
}

func (s *server) checkAMIs(w http.ResponseWriter) bool {
	if s.amis != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "ServiceUnavailable", "AMI service is not ready", "")
	return false
}

func amiResponse(ami model.AMI) generated.Ami {
	return generated.Ami{Id: ami.ID, Name: ami.Name, Description: ami.Description, State: generated.AmiStateAvailable,
		ImageDigest: "sha256:" + ami.ImageID, CreatedAt: ami.CreatedAt}
}

func (s *server) ListAmis(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, params generated.ListAmisParams) {
	if !checkWorkspace(w, workspace) || !s.checkAMIs(w) {
		return
	}
	limit, token := 0, ""
	if params.Limit != nil {
		limit = *params.Limit
	}
	if params.PageToken != nil {
		token = *params.PageToken
	}
	page, err := s.amis.List(r.Context(), limit, token)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	response := generated.AmisPage{Items: make([]generated.Ami, 0, len(page.Items))}
	for i := range page.Items {
		response.Items = append(response.Items, amiResponse(page.Items[i]))
	}
	if page.NextPageToken != "" {
		response.NextPageToken = &page.NextPageToken
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *server) GetAmi(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, id generated.ResourceID) {
	if !checkWorkspace(w, workspace) || !s.checkAMIs(w) {
		return
	}
	ami, err := s.amis.Get(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, amiResponse(ami))
}
