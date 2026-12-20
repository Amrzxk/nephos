package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/Amrzxk/nephos/pkg/client"
)

// runAMI serves `nephos ami list|describe`. AMIs are read-only: the appliance
// registers the ones it ships.
func runAMI(ctx context.Context, args []string, stdout, stderr *os.File, cfg resourceConfig) int {
	if len(args) == 0 || (args[0] != "list" && args[0] != "describe") {
		fmt.Fprintln(stderr, "nephos ami: command required: list or describe")
		return exitUsage
	}
	verb := args[0]
	fs := flag.NewFlagSet("ami "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	output := fs.String("output", "human", "output format: human or json")
	fs.StringVar(output, "o", "human", "output format: human or json")
	limit := fs.Int("limit", 0, "page size, 1-100 (list)")
	pageToken := fs.String("page-token", "", "next page token (list)")
	rest := args[1:]
	reference := ""
	if verb == "describe" {
		if len(rest) == 0 || rest[0] == "" || rest[0][0] == '-' {
			fmt.Fprintln(stderr, "nephos ami describe: requires an AMI name or ID")
			return exitUsage
		}
		reference, rest = rest[0], rest[1:]
	}
	if err := fs.Parse(rest); err != nil || fs.NArg() != 0 || (*output != "human" && *output != "json") || *limit < 0 || *limit > 100 {
		fmt.Fprintf(stderr, "nephos ami %s: invalid arguments\n", verb)
		return exitUsage
	}
	api, _, err := newResourceClient(cfg)
	if err == nil {
		if verb == "list" {
			err = listAMIs(ctx, api, *limit, *pageToken, *output, stdout)
		} else {
			err = describeAMI(ctx, api, reference, *output, stdout)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "nephos ami %s: %v\n", verb, err)
		return 1
	}
	return exitOK
}

func listAMIs(ctx context.Context, api *client.ClientWithResponses, limit int, token, output string, stdout *os.File) error {
	params := &client.ListAmisParams{}
	if limit > 0 {
		params.Limit = &limit
	}
	if token != "" {
		params.PageToken = &token
	}
	response, err := api.ListAmisWithResponse(ctx, "default", params)
	if err != nil {
		return fmt.Errorf("list AMIs: %w", err)
	}
	if response.JSON200 == nil {
		return responseError("list AMIs", response)
	}
	return writeResource(stdout, *response.JSON200, output)
}

// describeAMI accepts an ami- ID, or a name, which selects the newest build
// as `instance run --ami` does.
func describeAMI(ctx context.Context, api *client.ClientWithResponses, reference, output string, stdout *os.File) error {
	if looksLikeID(reference, "ami-") {
		response, err := api.GetAmiWithResponse(ctx, "default", reference)
		if err != nil {
			return fmt.Errorf("describe AMI: %w", err)
		}
		if response.JSON200 != nil {
			return writeResource(stdout, *response.JSON200, output)
		}
		if response.StatusCode() != http.StatusNotFound {
			return responseError("describe AMI", response)
		}
	}
	var newest *client.Ami
	var token *string
	for pages := 0; ; pages++ {
		if pages > 1000 {
			return fmt.Errorf("AMI list did not end")
		}
		limit := 100
		response, err := api.ListAmisWithResponse(ctx, "default", &client.ListAmisParams{Limit: &limit, PageToken: token})
		if err != nil {
			return fmt.Errorf("resolve AMI name: %w", err)
		}
		if response.JSON200 == nil {
			return responseError("resolve AMI name", response)
		}
		for i := range response.JSON200.Items {
			item := response.JSON200.Items[i]
			if item.Name == reference && (newest == nil || item.CreatedAt.After(newest.CreatedAt) ||
				item.CreatedAt.Equal(newest.CreatedAt) && item.Id > newest.Id) {
				newest = &item
			}
		}
		token = response.JSON200.NextPageToken
		if token == nil || *token == "" {
			break
		}
	}
	if newest == nil {
		return fmt.Errorf("AMI %q not found; nephos ami list shows the available AMIs", reference)
	}
	return writeResource(stdout, *newest, output)
}
