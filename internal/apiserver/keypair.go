package apiserver

import (
	"net/http"

	"github.com/Amrzxk/nephos/internal/apiserver/generated"
	"github.com/Amrzxk/nephos/internal/model"
	"github.com/Amrzxk/nephos/internal/service"
)

// WithKeyPairs enables the key pair endpoints.
func WithKeyPairs(keyPairs *service.KeyPairs) Option {
	return func(s *server) { s.keyPairs = keyPairs }
}

func (s *server) checkKeyPairs(w http.ResponseWriter) bool {
	if s.keyPairs != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "ServiceUnavailable", "key pair service is not ready", "")
	return false
}

func keyPairResponse(pair model.KeyPair) generated.KeyPair {
	return generated.KeyPair{Id: pair.ID, Name: pair.Name, KeyType: generated.KeyType(pair.KeyType),
		PublicKey: pair.PublicKey, Fingerprint: pair.Fingerprint, CreatedAt: pair.CreatedAt}
}

func (s *server) CreateKeyPair(w http.ResponseWriter, r *http.Request, workspace generated.Workspace) {
	if !checkWorkspace(w, workspace) || !s.checkKeyPairs(w) {
		return
	}
	// Ignoring the header would promise a replay that never comes: a retry
	// after a lost response would fail as a duplicate (ADR-0012).
	if len(r.Header.Values("Idempotency-Key")) != 0 {
		writeAPIError(w, http.StatusBadRequest, "InvalidParameterValue",
			"creating a key pair cannot be made idempotent, because Nephos never stores the private key; send the request without Idempotency-Key", "")
		return
	}
	var body generated.CreateKeyPairRequest
	if !decodeBody(w, r, &body) || !required(w, body.Name) {
		return
	}
	pair, privateKey, err := s.keyPairs.Create(r.Context(), body.Name)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, generated.CreatedKeyPair{KeyPair: keyPairResponse(pair), PrivateKey: privateKey})
}

func (s *server) ImportKeyPair(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, params generated.ImportKeyPairParams) {
	if !checkWorkspace(w, workspace) || !s.checkKeyPairs(w) {
		return
	}
	var body generated.ImportKeyPairRequest
	if !decodeBody(w, r, &body) || !required(w, body.Name, body.PublicKey) {
		return
	}
	key := ""
	if params.IdempotencyKey != nil {
		key = *params.IdempotencyKey
	}
	pair, err := s.keyPairs.Import(r.Context(), body.Name, body.PublicKey, key)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, keyPairResponse(pair))
}

func (s *server) ListKeyPairs(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, params generated.ListKeyPairsParams) {
	if !checkWorkspace(w, workspace) || !s.checkKeyPairs(w) {
		return
	}
	limit, token := 0, ""
	if params.Limit != nil {
		limit = *params.Limit
	}
	if params.PageToken != nil {
		token = *params.PageToken
	}
	page, err := s.keyPairs.List(r.Context(), limit, token)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	response := generated.KeyPairsPage{Items: make([]generated.KeyPair, 0, len(page.Items))}
	for i := range page.Items {
		response.Items = append(response.Items, keyPairResponse(page.Items[i]))
	}
	if page.NextPageToken != "" {
		response.NextPageToken = &page.NextPageToken
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *server) GetKeyPair(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, id generated.ResourceID) {
	if !checkWorkspace(w, workspace) || !s.checkKeyPairs(w) {
		return
	}
	pair, err := s.keyPairs.Get(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, keyPairResponse(pair))
}

func (s *server) DeleteKeyPair(w http.ResponseWriter, r *http.Request, workspace generated.Workspace, id generated.ResourceID) {
	if !checkWorkspace(w, workspace) || !s.checkKeyPairs(w) {
		return
	}
	pair, err := s.keyPairs.Delete(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, keyPairResponse(pair))
}
