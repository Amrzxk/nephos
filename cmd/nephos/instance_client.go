package main

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Amrzxk/nephos/pkg/client"
)

func resolveInstance(ctx context.Context, api *client.ClientWithResponses, reference string) (string, error) {
	if looksLikeID(reference, "i-") {
		response, err := api.GetInstanceWithResponse(ctx, "default", reference)
		if err != nil {
			return "", fmt.Errorf("resolve instance ID: %w", err)
		}
		if response.JSON200 != nil {
			return reference, nil
		}
		if response.StatusCode() != http.StatusNotFound {
			return "", responseError("resolve instance ID", response)
		}
	}
	var token *string
	seen := make(map[string]struct{})
	// A terminated instance stays listed for an hour and its name may already
	// belong to a new instance; a live match wins over terminated ones.
	match, terminated, terminatedMatches := "", "", 0
	for {
		limit := 100
		response, err := api.ListInstancesWithResponse(ctx, "default", &client.ListInstancesParams{Limit: &limit, PageToken: token})
		if err != nil {
			return "", fmt.Errorf("resolve instance name: %w", err)
		}
		if response.JSON200 == nil {
			return "", responseError("resolve instance name", response)
		}
		for i := range response.JSON200.Items {
			item := &response.JSON200.Items[i]
			if item.Name != reference {
				continue
			}
			if item.State == client.InstanceStateTerminated {
				terminated = item.Id
				terminatedMatches++
				continue
			}
			if match != "" {
				return "", fmt.Errorf("instance name %q is ambiguous", reference)
			}
			match = item.Id
		}
		token = response.JSON200.NextPageToken
		if token == nil || *token == "" {
			break
		}
		if _, repeated := seen[*token]; repeated {
			return "", fmt.Errorf("instance list repeated a page token")
		}
		seen[*token] = struct{}{}
	}
	switch {
	case match != "":
		return match, nil
	case terminatedMatches == 1:
		return terminated, nil
	case terminatedMatches > 1:
		return "", fmt.Errorf("instance name %q matches %d terminated instances; use an ID", reference, terminatedMatches)
	}
	return "", fmt.Errorf("instance name %q not found", reference)
}

func waitInstance(ctx context.Context, api *client.ClientWithResponses, id string, deleting bool, timeout, interval time.Duration) (client.Instance, error) {
	if deleting {
		return waitInstanceUntil(ctx, api, id, nil, timeout, interval)
	}
	return waitInstanceUntil(ctx, api, id, inState(client.InstanceStateRunning), timeout, interval)
}

// inState waits for the instance to converge to state at its current generation.
func inState(state client.InstanceState) func(client.Instance) bool {
	return func(instance client.Instance) bool {
		return instance.State == state && instance.ObservedGeneration == instance.Generation
	}
}

// waitInstanceUntil polls until done reports true, or, with a nil done,
// until the instance is gone. A failed instance ends the wait with its reason.
func waitInstanceUntil(ctx context.Context, api *client.ClientWithResponses, id string, done func(client.Instance) bool, timeout, interval time.Duration) (client.Instance, error) {
	deleting := done == nil
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		if waitCtx.Err() != nil {
			return client.Instance{}, waitError(ctx, waitCtx, id, timeout)
		}
		response, err := api.GetInstanceWithResponse(waitCtx, "default", id)
		if err == nil {
			// A terminated instance stays visible for an hour; an expired
			// one is gone. Either way termination finished.
			if deleting && response.StatusCode() == http.StatusNotFound {
				return client.Instance{}, nil
			}
			if deleting && response.JSON200 != nil && response.JSON200.State == client.InstanceStateTerminated {
				return *response.JSON200, nil
			}
			if response.JSON200 == nil {
				return client.Instance{}, responseError("wait for instance", response)
			}
			instance := *response.JSON200
			if instance.State == client.InstanceStateFailed {
				return client.Instance{}, fmt.Errorf("instance %s failed: %s", id, instance.StateReason)
			}
			if !deleting && done(instance) {
				return instance, nil
			}
		}
		if err := pollPause(waitCtx, interval); err != nil {
			return client.Instance{}, waitError(ctx, waitCtx, id, timeout)
		}
	}
}
