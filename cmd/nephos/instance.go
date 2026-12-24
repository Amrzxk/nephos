package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Amrzxk/nephos/pkg/client"
)

type instanceOptions struct {
	reference, subnet, instanceType, ami, keyName, output, pageToken string
	wait                                                             bool
	timeout                                                          time.Duration
	limit                                                            int
	metadata                                                         metadataFlags
}

func parseInstanceOptions(verb string, args []string, stderr *os.File) (instanceOptions, error) {
	options := instanceOptions{output: "human", timeout: 2 * time.Minute}
	fs := flag.NewFlagSet("instance "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	if verb != "list" {
		allowDash := len(args) > 0 && args[0] == "--"
		if allowDash {
			args = args[1:]
		}
		if len(args) == 0 || args[0] == "" || (!allowDash && args[0][0] == '-') {
			return options, fmt.Errorf("instance %s requires a name or ID", verb)
		}
		options.reference, args = args[0], args[1:]
	}
	fs.StringVar(&options.output, "o", "human", "output format: human or json")
	fs.StringVar(&options.output, "output", "human", "output format: human or json")
	switch verb {
	case "run", "terminate", "stop", "start", "reboot":
		if verb == "run" {
			fs.StringVar(&options.subnet, "subnet", "", "subnet name or ID")
			fs.StringVar(&options.instanceType, "instance-type", "", "t3.nano, t3.micro (default), t3.small or t3.medium")
			fs.StringVar(&options.ami, "ami", "", "AMI name or ami- ID (default ubuntu-24.04)")
			fs.StringVar(&options.keyName, "key-name", "", "key pair name or ID whose public key the instance authorizes")
			options.metadata.register(fs)
		}
		fs.BoolVar(&options.wait, "wait", false, "wait until the instance is running, stopped or removed")
		fs.DurationVar(&options.timeout, "timeout", 2*time.Minute, "wait timeout")
	case "list":
		fs.IntVar(&options.limit, "limit", 0, "page size, 1-100")
		fs.StringVar(&options.pageToken, "page-token", "", "next page token")
	case "describe", "console-output":
	default:
		return options, fmt.Errorf("unknown instance command %q", verb)
	}
	if err := fs.Parse(args); err != nil {
		return options, err
	}
	if fs.NArg() != 0 {
		return options, fmt.Errorf("unexpected positional arguments")
	}
	if options.output != "json" && options.output != "human" {
		return options, fmt.Errorf("output format must be human or json")
	}
	if options.timeout <= 0 {
		return options, fmt.Errorf("timeout must be positive")
	}
	if verb == "run" && options.subnet == "" {
		return options, fmt.Errorf("--subnet is required")
	}
	if err := options.metadata.validate(fs); err != nil {
		return options, err
	}
	explicitLimit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "limit" {
			explicitLimit = true
		}
	})
	if verb == "list" && ((explicitLimit && options.limit < 1) || options.limit > 100) {
		return options, fmt.Errorf("--limit must be 1-100")
	}
	return options, nil
}

func runInstance(ctx context.Context, args []string, stdout, stderr *os.File, cfg resourceConfig) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "nephos instance: command required")
		return exitUsage
	}
	options, err := parseInstanceOptions(args[0], args[1:], stderr)
	if err != nil {
		fmt.Fprintf(stderr, "nephos instance: %v\n", err)
		return exitUsage
	}
	api, cfg, err := newResourceClient(cfg)
	if err == nil {
		err = instanceCommand(ctx, api, cfg, args[0], options, stdout, stderr)
	}
	if err != nil {
		fmt.Fprintf(stderr, "nephos instance %s: %v\n", args[0], err)
		return 1
	}
	return exitOK
}

func instanceCommand(ctx context.Context, api *client.ClientWithResponses, cfg resourceConfig, verb string, options instanceOptions, stdout, stderr *os.File) error {
	switch verb {
	case "run":
		subnetID, err := resolveSubnet(ctx, api, options.subnet)
		if err != nil {
			return err
		}
		key, err := newIdempotencyKey()
		if err != nil {
			return err
		}
		request := client.RunInstanceRequest{Name: options.reference, SubnetId: subnetID}
		if err := options.metadata.apply(&request, stderr); err != nil {
			return err
		}
		if options.instanceType != "" {
			instanceType := client.InstanceType(options.instanceType)
			request.InstanceType = &instanceType
		}
		if options.ami != "" {
			request.Ami = &options.ami
		}
		if options.keyName != "" {
			keyName := options.keyName
			if looksLikeID(keyName, "key-") {
				pair, err := findKeyPair(ctx, api, keyName)
				if err != nil {
					return err
				}
				keyName = pair.Name
			}
			request.KeyName = &keyName
		}
		var response *client.RunInstanceResponse
		for attempt := 0; attempt < 3; attempt++ {
			response, err = api.RunInstanceWithResponse(ctx, "default", &client.RunInstanceParams{IdempotencyKey: &key}, request)
			if err == nil && !retryableRunStatus(response) {
				break
			}
			if attempt < 2 {
				if err := retryDelay(ctx, attempt); err != nil {
					return err
				}
			}
		}
		if err != nil {
			return fmt.Errorf("run instance request: %w", err)
		}
		if response.JSON201 == nil {
			return responseError("run instance", response)
		}
		instance := *response.JSON201
		if options.wait {
			instance, err = waitInstance(ctx, api, instance.Id, false, options.timeout, cfg.pollInterval)
			if err != nil {
				return err
			}
		}
		return writeResource(stdout, instance, options.output)
	case "list":
		params := &client.ListInstancesParams{}
		if options.limit > 0 {
			params.Limit = &options.limit
		}
		if options.pageToken != "" {
			params.PageToken = &options.pageToken
		}
		response, err := api.ListInstancesWithResponse(ctx, "default", params)
		if err != nil {
			return fmt.Errorf("list instances: %w", err)
		}
		if response.JSON200 == nil {
			return responseError("list instances", response)
		}
		return writeResource(stdout, *response.JSON200, options.output)
	case "describe", "terminate":
		id, err := resolveInstance(ctx, api, options.reference)
		if err != nil {
			return err
		}
		if verb == "describe" {
			response, err := api.GetInstanceWithResponse(ctx, "default", id)
			if err != nil {
				return fmt.Errorf("describe instance: %w", err)
			}
			if response.JSON200 == nil {
				return responseError("describe instance", response)
			}
			return writeResource(stdout, *response.JSON200, options.output)
		}
		response, err := api.TerminateInstanceWithResponse(ctx, "default", id)
		if err != nil {
			return fmt.Errorf("terminate instance: %w", err)
		}
		if response.JSON202 == nil {
			return responseError("terminate instance", response)
		}
		if options.wait {
			if _, err := waitInstance(ctx, api, id, true, options.timeout, cfg.pollInterval); err != nil {
				return err
			}
			if options.output == "human" {
				_, err := fmt.Fprintf(stdout, "%s terminated\n", id)
				return err
			}
		}
		return writeResource(stdout, *response.JSON202, options.output)
	case "stop", "start", "reboot":
		return instancePower(ctx, api, cfg, verb, options, stdout)
	case "console-output":
		return instanceConsoleOutput(ctx, api, options, stdout)
	}
	return fmt.Errorf("unknown instance command %q", verb)
}

// instancePower sends one stop, start or reboot request. With --wait, stop
// waits for stopped, and start and reboot wait until the instance is running
// at the generation the request created.
func instancePower(ctx context.Context, api *client.ClientWithResponses, cfg resourceConfig, verb string, options instanceOptions, stdout *os.File) error {
	id, err := resolveInstance(ctx, api, options.reference)
	if err != nil {
		return err
	}
	var instance *client.Instance
	var response apiResponse
	switch verb {
	case "stop":
		r, err := api.StopInstanceWithResponse(ctx, "default", id)
		if err != nil {
			return fmt.Errorf("stop instance: %w", err)
		}
		instance, response = r.JSON202, r
	case "start":
		r, err := api.StartInstanceWithResponse(ctx, "default", id)
		if err != nil {
			return fmt.Errorf("start instance: %w", err)
		}
		instance, response = r.JSON202, r
	default:
		r, err := api.RebootInstanceWithResponse(ctx, "default", id)
		if err != nil {
			return fmt.Errorf("reboot instance: %w", err)
		}
		instance, response = r.JSON202, r
	}
	if instance == nil {
		return responseError(verb+" instance", response)
	}
	result := *instance
	if options.wait {
		target := client.InstanceStateRunning
		if verb == "stop" {
			target = client.InstanceStateStopped
		}
		generation := result.Generation
		result, err = waitInstanceUntil(ctx, api, id, func(current client.Instance) bool {
			return inState(target)(current) && current.Generation >= generation
		}, options.timeout, cfg.pollInterval)
		if err != nil {
			return err
		}
	}
	return writeResource(stdout, result, options.output)
}

// retryableRunStatus reports a gateway or readiness failure worth retrying.
// InsufficientInstanceCapacity is also a 503, but retrying it within seconds
// cannot help, so it is reported at once.
func retryableRunStatus(response *client.RunInstanceResponse) bool {
	switch response.StatusCode() {
	case 502, 504:
		return true
	case 503:
		return response.JSON503 == nil || response.JSON503.Code != "InsufficientInstanceCapacity"
	}
	return false
}

// instanceConsoleOutput prints the instance's recent console text as is, like
// aws ec2 get-console-output --output text; -o json keeps the envelope.
func instanceConsoleOutput(ctx context.Context, api *client.ClientWithResponses, options instanceOptions, stdout *os.File) error {
	id, err := resolveInstance(ctx, api, options.reference)
	if err != nil {
		return err
	}
	response, err := api.GetInstanceConsoleOutputWithResponse(ctx, "default", id)
	if err != nil {
		return fmt.Errorf("console output: %w", err)
	}
	if response.JSON200 == nil {
		return responseError("console output", response)
	}
	if options.output == "json" {
		return json.NewEncoder(stdout).Encode(*response.JSON200)
	}
	_, err = stdout.WriteString(response.JSON200.Output)
	return err
}
