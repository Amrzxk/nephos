package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/Amrzxk/nephos/internal/appliance"
	"github.com/Amrzxk/nephos/pkg/client"
)

// maxPublicKeyBytes is far above the largest accepted key, RSA 4096.
const maxPublicKeyBytes = 16 << 10

type keyPairOptions struct {
	reference, outputFile, publicKey, output, pageToken string
	limit                                               int
}

func parseKeyPairOptions(verb string, args []string, stderr *os.File) (keyPairOptions, error) {
	var options keyPairOptions
	fs := flag.NewFlagSet("key-pair "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	if verb != "list" {
		allowDash := len(args) > 0 && args[0] == "--"
		if allowDash {
			args = args[1:]
		}
		if len(args) == 0 || args[0] == "" || (!allowDash && args[0][0] == '-') {
			return options, fmt.Errorf("requires a key pair name or ID")
		}
		options.reference, args = args[0], args[1:]
	}
	fs.StringVar(&options.output, "o", "human", "output format: human or json")
	fs.StringVar(&options.output, "output", "human", "output format: human or json")
	switch verb {
	case "create":
		fs.StringVar(&options.outputFile, "output-file", "", "new file that receives the private key, readable only by you")
	case "import":
		fs.StringVar(&options.publicKey, "public-key", "", "OpenSSH public key, or file://path to a .pub file")
	case "list":
		fs.IntVar(&options.limit, "limit", 0, "page size, 1-100")
		fs.StringVar(&options.pageToken, "page-token", "", "next page token")
	}
	if err := fs.Parse(args); err != nil {
		return options, err
	}
	if fs.NArg() != 0 {
		return options, fmt.Errorf("unexpected positional arguments")
	}
	if options.output != "human" && options.output != "json" {
		return options, fmt.Errorf("output format must be human or json")
	}
	if options.limit < 0 || options.limit > 100 {
		return options, fmt.Errorf("--limit must be 1-100")
	}
	if verb == "create" && options.outputFile == "" && options.output != "json" {
		return options, fmt.Errorf("--output-file is required, because the private key can be saved only now (or use -o json to print it)")
	}
	if verb == "import" && options.publicKey == "" {
		return options, fmt.Errorf("--public-key is required")
	}
	return options, nil
}

// runKeyPair serves `nephos key-pair create|import|list|describe|delete`.
func runKeyPair(ctx context.Context, args []string, stdout, stderr *os.File, cfg resourceConfig) int {
	verb := ""
	if len(args) != 0 {
		verb = args[0]
	}
	switch verb {
	case "create", "import", "list", "describe", "delete":
	default:
		fmt.Fprintln(stderr, "nephos key-pair: command required: create, import, list, describe or delete")
		return exitUsage
	}
	options, err := parseKeyPairOptions(verb, args[1:], stderr)
	if err != nil {
		fmt.Fprintf(stderr, "nephos key-pair %s: %v\n", verb, err)
		return exitUsage
	}
	api, _, err := newResourceClient(cfg)
	if err == nil {
		switch verb {
		case "create":
			err = createKeyPair(ctx, api, options, stdout, stderr)
		case "import":
			err = importKeyPair(ctx, api, options, stdout)
		case "list":
			err = listKeyPairs(ctx, api, options, stdout)
		case "describe":
			var pair client.KeyPair
			if pair, err = findKeyPair(ctx, api, options.reference); err == nil {
				err = writeResource(stdout, pair, options.output)
			}
		case "delete":
			err = deleteKeyPair(ctx, api, options, stdout)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "nephos key-pair %s: %v\n", verb, err)
		return 1
	}
	return exitOK
}

// createKeyPair prepares the private file before it asks for the key, so an
// existing or unsuitable path never costs a key pair whose private key is
// lost. The request is sent once: it cannot be replayed (ADR-0012).
func createKeyPair(ctx context.Context, api *client.ClientWithResponses, options keyPairOptions, stdout, stderr *os.File) error {
	if options.outputFile == "" {
		created, err := requestKeyPair(ctx, api, options.reference)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(created)
	}
	path, err := expandHome(options.outputFile)
	if err != nil {
		return err
	}
	file, err := appliance.CreatePrivateFile(path)
	if err != nil {
		return err
	}
	created, err := requestKeyPair(ctx, api, options.reference)
	if err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return err
	}
	if err := savePrivateKey(file, created.PrivateKey); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("key pair %s exists but its private key could not be saved: %w; delete it with nephos key-pair delete %s and create it again",
			created.KeyPair.Id, err, created.KeyPair.Id)
	}
	if err := writeResource(stdout, created.KeyPair, options.output); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "Private key saved to %s. Nephos keeps no copy of it.\n", path)
	return nil
}

func requestKeyPair(ctx context.Context, api *client.ClientWithResponses, name string) (client.CreatedKeyPair, error) {
	response, err := api.CreateKeyPairWithResponse(ctx, "default", client.CreateKeyPairRequest{Name: name})
	var network *net.OpError
	if errors.As(err, &network) && network.Op == "dial" {
		return client.CreatedKeyPair{}, fmt.Errorf("create key pair: %w", err) // never sent
	}
	if err != nil {
		return client.CreatedKeyPair{}, fmt.Errorf("create key pair: %w; if nephos key-pair list shows %q, its private key is lost: delete it and create it again", err, name)
	}
	if response.JSON201 == nil {
		return client.CreatedKeyPair{}, responseError("create key pair", response)
	}
	return *response.JSON201, nil
}

func savePrivateKey(file *os.File, privateKey string) error {
	if _, err := file.WriteString(privateKey); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func importKeyPair(ctx context.Context, api *client.ClientWithResponses, options keyPairOptions, stdout *os.File) error {
	publicKey, err := textArgument(options.publicKey, maxPublicKeyBytes)
	if err != nil {
		return err
	}
	// Checked here as well as by the API, so a private key passed by mistake
	// never leaves this process.
	if strings.Contains(publicKey, "PRIVATE KEY") {
		return fmt.Errorf("--public-key holds a private key, which was not sent; use the public key, usually the .pub file next to it")
	}
	key, err := newIdempotencyKey()
	if err != nil {
		return err
	}
	var response *client.ImportKeyPairResponse
	for attempt := 0; attempt < 3; attempt++ {
		response, err = api.ImportKeyPairWithResponse(ctx, "default", &client.ImportKeyPairParams{IdempotencyKey: &key},
			client.ImportKeyPairRequest{Name: options.reference, PublicKey: publicKey})
		if err == nil && response.StatusCode() != 502 && response.StatusCode() != 503 && response.StatusCode() != 504 {
			break
		}
		if attempt < 2 {
			if err := retryDelay(ctx, attempt); err != nil {
				return err
			}
		}
	}
	if err != nil {
		return fmt.Errorf("import key pair: %w", err)
	}
	if response.JSON201 == nil {
		return responseError("import key pair", response)
	}
	return writeResource(stdout, *response.JSON201, options.output)
}

func listKeyPairs(ctx context.Context, api *client.ClientWithResponses, options keyPairOptions, stdout *os.File) error {
	params := &client.ListKeyPairsParams{}
	if options.limit > 0 {
		params.Limit = &options.limit
	}
	if options.pageToken != "" {
		params.PageToken = &options.pageToken
	}
	response, err := api.ListKeyPairsWithResponse(ctx, "default", params)
	if err != nil {
		return fmt.Errorf("list key pairs: %w", err)
	}
	if response.JSON200 == nil {
		return responseError("list key pairs", response)
	}
	return writeResource(stdout, *response.JSON200, options.output)
}

func deleteKeyPair(ctx context.Context, api *client.ClientWithResponses, options keyPairOptions, stdout *os.File) error {
	pair, err := findKeyPair(ctx, api, options.reference)
	if err != nil {
		return err
	}
	response, err := api.DeleteKeyPairWithResponse(ctx, "default", pair.Id)
	if err != nil {
		return fmt.Errorf("delete key pair: %w", err)
	}
	if response.JSON200 == nil {
		return responseError("delete key pair", response)
	}
	if options.output == "human" {
		_, err := fmt.Fprintf(stdout, "%s deleted\n", pair.Id)
		return err
	}
	return writeResource(stdout, *response.JSON200, options.output)
}

// findKeyPair resolves a key- ID or a case-sensitive name.
func findKeyPair(ctx context.Context, api *client.ClientWithResponses, reference string) (client.KeyPair, error) {
	if looksLikeID(reference, "key-") {
		response, err := api.GetKeyPairWithResponse(ctx, "default", reference)
		if err != nil {
			return client.KeyPair{}, fmt.Errorf("resolve key pair ID: %w", err)
		}
		if response.JSON200 != nil {
			return *response.JSON200, nil
		}
		if response.StatusCode() != http.StatusNotFound {
			return client.KeyPair{}, responseError("resolve key pair ID", response)
		}
		// A name may itself look like an ID.
	}
	var token *string
	seen := make(map[string]struct{})
	for {
		limit := 100
		response, err := api.ListKeyPairsWithResponse(ctx, "default", &client.ListKeyPairsParams{Limit: &limit, PageToken: token})
		if err != nil {
			return client.KeyPair{}, fmt.Errorf("resolve key pair name: %w", err)
		}
		if response.JSON200 == nil {
			return client.KeyPair{}, responseError("resolve key pair name", response)
		}
		for i := range response.JSON200.Items {
			if response.JSON200.Items[i].Name == reference {
				return response.JSON200.Items[i], nil
			}
		}
		token = response.JSON200.NextPageToken
		if token == nil || *token == "" {
			return client.KeyPair{}, fmt.Errorf("key pair %q not found; nephos key-pair list shows the key pairs", reference)
		}
		if _, repeated := seen[*token]; repeated {
			return client.KeyPair{}, fmt.Errorf("key pair list repeated a page token")
		}
		seen[*token] = struct{}{}
	}
}
