package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/Amrzxk/nephos/pkg/client"
)

// maxUserDataBytes is EC2's limit, before base64 encoding.
const maxUserDataBytes = 16 * 1024

// metadataFlags are the instance run flags for user data and the metadata
// service, one per API field.
type metadataFlags struct {
	userData, httpEndpoint, httpTokens string
	hopLimit                           int
	hopLimitSet                        bool
}

func (m *metadataFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&m.userData, "user-data", "", "script or cloud-config that runs on first boot: text, or file://path (at most 16 KiB)")
	fs.StringVar(&m.httpEndpoint, "http-endpoint", "", "instance metadata service: enabled (default) or disabled")
	fs.StringVar(&m.httpTokens, "http-tokens", "", "optional (default) or required, which refuses IMDSv1 requests")
	fs.IntVar(&m.hopLimit, "http-put-response-hop-limit", 0, "network hops an IMDSv2 token may travel, 1-64 (default 1)")
}

func (m *metadataFlags) validate(fs *flag.FlagSet) error {
	fs.Visit(func(f *flag.Flag) { m.hopLimitSet = m.hopLimitSet || f.Name == "http-put-response-hop-limit" })
	switch {
	case m.httpEndpoint != "" && m.httpEndpoint != "enabled" && m.httpEndpoint != "disabled":
		return errors.New("--http-endpoint must be enabled or disabled")
	case m.httpTokens != "" && m.httpTokens != "optional" && m.httpTokens != "required":
		return errors.New("--http-tokens must be optional or required")
	case m.hopLimitSet && (m.hopLimit < 1 || m.hopLimit > 64):
		return errors.New("--http-put-response-hop-limit must be 1-64")
	}
	return nil
}

// apply fills the run request. User data always travels as base64, so its
// bytes arrive unchanged whatever they are.
func (m *metadataFlags) apply(request *client.RunInstanceRequest, stderr *os.File) error {
	if m.userData != "" {
		data, err := textArgument(m.userData, maxUserDataBytes)
		if err != nil {
			return fmt.Errorf("--user-data: %w", err)
		}
		if len(data) > maxUserDataBytes {
			return fmt.Errorf("--user-data is larger than %d bytes", maxUserDataBytes)
		}
		if hasWindowsShebang([]byte(data)) {
			fmt.Fprintln(stderr, "nephos instance run: warning: the user data script has Windows line endings (CRLF), so Linux will not find its interpreter; save it with LF line endings")
		}
		encoded := base64.StdEncoding.EncodeToString([]byte(data))
		request.UserDataBase64 = &encoded
	}
	if m.httpEndpoint == "" && m.httpTokens == "" && !m.hopLimitSet {
		return nil
	}
	options := &client.MetadataOptionsRequest{}
	if m.httpEndpoint != "" {
		endpoint := client.MetadataOptionsRequestHttpEndpoint(m.httpEndpoint)
		options.HttpEndpoint = &endpoint
	}
	if m.httpTokens != "" {
		tokens := client.MetadataOptionsRequestHttpTokens(m.httpTokens)
		options.HttpTokens = &tokens
	}
	if m.hopLimitSet {
		options.HttpPutResponseHopLimit = &m.hopLimit
	}
	request.MetadataOptions = options
	return nil
}

// hasWindowsShebang reports a script whose interpreter line ends in CRLF.
func hasWindowsShebang(data []byte) bool {
	line, _, found := bytes.Cut(data, []byte("\n"))
	return found && strings.HasPrefix(string(line), "#!") && bytes.HasSuffix(line, []byte("\r"))
}
