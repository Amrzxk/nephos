package service

import (
	"fmt"

	"github.com/Amrzxk/nephos/internal/model"
)

// resolveMetadataOptions fills unset fields with the EC2 API's defaults and
// validates the rest.
func resolveMetadataOptions(requested model.MetadataOptions) (model.MetadataOptions, error) {
	options := model.DefaultMetadataOptions()
	switch requested.HTTPEndpoint {
	case "":
	case model.MetadataEnabled, model.MetadataDisabled:
		options.HTTPEndpoint = requested.HTTPEndpoint
	default:
		return options, invalidParameter(fmt.Sprintf("http_endpoint must be enabled or disabled, not %q", requested.HTTPEndpoint))
	}
	switch requested.HTTPTokens {
	case "":
	case model.MetadataTokensOptional, model.MetadataTokensRequired:
		options.HTTPTokens = requested.HTTPTokens
	default:
		return options, invalidParameter(fmt.Sprintf("http_tokens must be optional or required, not %q", requested.HTTPTokens))
	}
	if limit := requested.HTTPPutResponseHopLimit; limit != 0 {
		if limit < 1 || limit > model.MaxMetadataHopLimit {
			return options, invalidParameter(fmt.Sprintf("http_put_response_hop_limit must be 1 to %d", model.MaxMetadataHopLimit))
		}
		options.HTTPPutResponseHopLimit = limit
	}
	return options, nil
}
