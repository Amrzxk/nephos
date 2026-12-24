// Package imds is the instance metadata service: IMDSv1 and IMDSv2 on
// 169.254.169.254 inside each VPC namespace, as in EC2.
package imds

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Amrzxk/nephos/internal/model"
)

const (
	tokenHeader    = "X-aws-ec2-metadata-token"
	tokenTTLHeader = "X-aws-ec2-metadata-token-ttl-seconds"
	tokenPath      = "/latest/api/token"
)

// Source answers from current state. Found is false for an address that no
// instance in the VPC has.
type Source interface {
	MetadataByAddress(ctx context.Context, vpcID string, address netip.Addr) (metadata model.InstanceMetadata, found bool, err error)
	UserData(ctx context.Context, instanceID string) ([]byte, error)
}

// handler serves one VPC. The caller is identified only by its source
// address: the ENI policy drops forged sources and every VPC has its own
// listener, so (VPC, source address) names exactly one instance.
type handler struct {
	vpcID    string
	source   Source
	tokens   *tokens
	hopLimit func(*http.Request, int) error
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	caller, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		h.fail(w, r, fmt.Errorf("parse caller address: %w", err))
		return
	}
	metadata, found, err := h.source.MetadataByAddress(r.Context(), h.vpcID, caller.Addr().Unmap())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	options := metadata.Instance.MetadataOptions
	switch {
	case !found:
		refuse(w, http.StatusNotFound)
	case options.HTTPEndpoint != model.MetadataEnabled:
		refuse(w, http.StatusForbidden)
	case r.URL.Path == tokenPath:
		h.issueToken(w, r, metadata)
	case r.Method != http.MethodGet && r.Method != http.MethodHead:
		refuse(w, http.StatusMethodNotAllowed)
	case !h.authorized(r, metadata):
		refuse(w, http.StatusUnauthorized)
	default:
		h.serve(w, r, metadata)
	}
}

// issueToken starts an IMDSv2 session. A request that a proxy forwarded is
// refused, and the response's hop limit keeps the token inside the instance.
func (h *handler) issueToken(w http.ResponseWriter, r *http.Request, m model.InstanceMetadata) {
	if r.Method != http.MethodPut {
		refuse(w, http.StatusMethodNotAllowed)
		return
	}
	if len(r.Header.Values("X-Forwarded-For")) != 0 {
		refuse(w, http.StatusForbidden)
		return
	}
	seconds, err := strconv.Atoi(r.Header.Get(tokenTTLHeader))
	if err != nil || seconds < minTokenTTL || seconds > maxTokenTTL {
		refuse(w, http.StatusBadRequest)
		return
	}
	token, err := h.tokens.issue(m.Instance.ID, time.Duration(seconds)*time.Second)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.hopLimit(r, m.Instance.MetadataOptions.HTTPPutResponseHopLimit); err != nil {
		h.fail(w, r, err)
		return
	}
	// AWS SDKs read the granted lifetime from the response.
	w.Header().Set(tokenTTLHeader, strconv.Itoa(seconds))
	respond(w, "text/plain", []byte(token))
}

// authorized accepts IMDSv1 only while tokens are optional. A token that is
// sent must be valid either way.
func (h *handler) authorized(r *http.Request, m model.InstanceMetadata) bool {
	token := r.Header.Get(tokenHeader)
	if token == "" {
		return m.Instance.MetadataOptions.HTTPTokens == model.MetadataTokensOptional
	}
	return h.tokens.valid(m.Instance.ID, token)
}

func (h *handler) serve(w http.ResponseWriter, r *http.Request, m model.InstanceMetadata) {
	version, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if version == "" && path == "" {
		respond(w, "text/plain", []byte(strings.Join(apiVersions, "\n")))
		return
	}
	if !slices.Contains(apiVersions, version) {
		refuse(w, http.StatusNotFound)
		return
	}
	if path == userDataPath {
		if !m.HasUserData {
			refuse(w, http.StatusNotFound)
			return
		}
		data, err := h.source.UserData(r.Context(), m.Instance.ID)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		respond(w, "application/octet-stream", data)
		return
	}
	tree, err := leaves(m)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	value, found := tree[path]
	if !found {
		value, found = listing(tree, path, m)
	}
	if !found {
		refuse(w, http.StatusNotFound)
		return
	}
	respond(w, "text/plain", []byte(value))
}

// fail answers 503, which EC2 documents as "retry the request".
func (h *handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() == nil {
		slog.Error("metadata request failed", slog.String("vpc_id", h.vpcID), slog.String("path", r.URL.Path), slog.Any("error", err))
	}
	refuse(w, http.StatusServiceUnavailable)
}

func refuse(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, strconv.Itoa(status)+" - "+http.StatusText(status)+"\n")
}

func respond(w http.ResponseWriter, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}
