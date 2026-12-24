package apiserver

import (
	"encoding/base64"
	"net/http"

	"github.com/Amrzxk/nephos/internal/apiserver/generated"
	"github.com/Amrzxk/nephos/internal/model"
)

// decodeUserData returns the raw user data of a run request.
func decodeUserData(w http.ResponseWriter, body *generated.RunInstanceRequest) ([]byte, bool) {
	switch {
	case body.UserData != nil && body.UserDataBase64 != nil:
		writeAPIError(w, http.StatusBadRequest, "InvalidParameterCombination", "user_data and user_data_base64 are mutually exclusive", "")
		return nil, false
	case body.UserData != nil:
		return []byte(*body.UserData), true
	case body.UserDataBase64 != nil:
		data, err := base64.StdEncoding.DecodeString(*body.UserDataBase64)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "InvalidUserData.Malformed", "user_data_base64 is not valid base64", "")
			return nil, false
		}
		return data, true
	}
	return nil, true
}

// requestedMetadataOptions refuses an explicit hop limit of 0, which the
// service layer would read as "use the default".
func requestedMetadataOptions(w http.ResponseWriter, requested *generated.MetadataOptionsRequest) (model.MetadataOptions, bool) {
	var options model.MetadataOptions
	if requested == nil {
		return options, true
	}
	if requested.HttpEndpoint != nil {
		options.HTTPEndpoint = string(*requested.HttpEndpoint)
	}
	if requested.HttpTokens != nil {
		options.HTTPTokens = string(*requested.HttpTokens)
	}
	if requested.HttpPutResponseHopLimit != nil {
		if options.HTTPPutResponseHopLimit = *requested.HttpPutResponseHopLimit; options.HTTPPutResponseHopLimit == 0 {
			writeAPIError(w, http.StatusBadRequest, "InvalidParameterValue", "http_put_response_hop_limit must be 1 to 64", "")
			return options, false
		}
	}
	return options, true
}

// metadataOptionsResponse is nil for a terminated instance, and for a replay
// recorded before metadata options existed.
func metadataOptionsResponse(options model.MetadataOptions) *generated.MetadataOptions {
	if options.HTTPEndpoint == "" {
		return nil
	}
	return &generated.MetadataOptions{HttpEndpoint: generated.MetadataOptionsHttpEndpoint(options.HTTPEndpoint),
		HttpTokens: generated.MetadataOptionsHttpTokens(options.HTTPTokens), HttpPutResponseHopLimit: options.HTTPPutResponseHopLimit}
}
