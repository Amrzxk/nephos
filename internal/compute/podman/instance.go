package podman

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Amrzxk/nephos/internal/compute"
	"github.com/Amrzxk/nephos/internal/lifecycle"
	"github.com/Amrzxk/nephos/internal/model"
)

const instanceLabel = "io.nephos.instance-id"

// consoleLogBytes caps each instance's console log.
const consoleLogBytes = 1 << 20

var instanceIDPattern = regexp.MustCompile("^i-[0-9a-f]{17}$")
var runtimeIDPattern = regexp.MustCompile("^[0-9a-f]{64}$")

type containerInspect struct {
	ID     string `json:"Id"`
	Name   string
	Config struct {
		Labels, Annotations map[string]string
		Tty                 bool
	}
	State struct {
		Running bool
		PID     int `json:"Pid"`
	}
}

func owned(doc containerInspect) error {
	if !instanceIDPattern.MatchString(doc.Name) || !runtimeIDPattern.MatchString(doc.ID) ||
		doc.Config.Labels["io.nephos.managed"] != "true" || doc.Config.Labels["io.nephos.workspace-id"] != "default" ||
		doc.Config.Labels[instanceLabel] != doc.Name || doc.Config.Annotations[instanceLabel] != doc.Name {
		return fmt.Errorf("refusing foreign Podman container %q", doc.Name)
	}
	return nil
}
func validIdentity(identity compute.Identity) error {
	if !instanceIDPattern.MatchString(identity.InstanceID) || identity.WorkspaceID != "default" {
		return fmt.Errorf("invalid expected M1 instance identity")
	}
	return nil
}

func expected(doc containerInspect, identity compute.Identity) error {
	if err := validIdentity(identity); err != nil {
		return err
	}
	if err := owned(doc); err != nil {
		return err
	}
	if doc.Name != identity.InstanceID || doc.Config.Labels["io.nephos.workspace-id"] != identity.WorkspaceID {
		return fmt.Errorf("refusing foreign runtime identity: expected %s/%s, observed %q", identity.WorkspaceID, identity.InstanceID, doc.Name)
	}
	return nil
}

func (c *Client) inspectOwned(ctx context.Context, ref compute.Reference) (containerInspect, error) {
	var doc containerInspect
	if err := validIdentity(ref.Identity); err != nil {
		return doc, err
	}
	if !runtimeIDPattern.MatchString(string(ref.ID)) {
		return doc, fmt.Errorf("invalid runtime ID")
	}
	if err := c.request(ctx, http.MethodGet, "/containers/"+string(ref.ID)+"/json", nil, &doc); err != nil {
		return doc, err
	}
	if err := expected(doc, ref.Identity); err != nil {
		return doc, err
	}
	if doc.ID != string(ref.ID) {
		return doc, fmt.Errorf("runtime identity changed")
	}
	rememberRuntime(ctx, doc.ID)
	return doc, nil
}

func rememberRuntime(ctx context.Context, id string) {
	if r := lifecycle.ContextRegistry(ctx); r != nil {
		r.Remember("default", "runtime", id)
	}
}

// EnsureImage requires an AMI image, named only by its full image ID, to be
// present in local storage. The appliance imports the built-in AMI at start.
func (c *Client) EnsureImage(ctx context.Context, imageID string) error {
	if !model.ValidImageID(imageID) {
		return fmt.Errorf("an AMI image must be named by its 64-hex image ID, not %q", imageID)
	}
	if err := c.request(ctx, http.MethodGet, "/images/"+url.PathEscape(imageID)+"/exists", nil, nil); err != nil {
		return fmt.Errorf("AMI image %s is not in local storage: %w", imageID, err)
	}
	return nil
}

// Create creates or rediscovers one Nephos-owned instance container.
func (c *Client) Create(ctx context.Context, instance model.Instance) (compute.CreateResult, error) {
	identity := compute.Identity{WorkspaceID: instance.WorkspaceID, InstanceID: instance.ID}
	instanceType, known := model.LookupInstanceType(instance.InstanceType)
	if !instanceIDPattern.MatchString(instance.ID) || instance.WorkspaceID != "default" || !known || !instance.ENI.PrivateIP.Is4() {
		return compute.CreateResult{}, fmt.Errorf("invalid instance runtime request")
	}
	if !model.ValidImageID(instance.ImageID) {
		return compute.CreateResult{}, fmt.Errorf("instance %s has no AMI image to launch", instance.ID)
	}
	if ref, err := c.Lookup(ctx, identity); err == nil {
		return compute.CreateResult{Reference: ref}, nil
	} else if !errors.Is(err, compute.ErrNotFound) {
		return compute.CreateResult{}, err
	}
	spec := map[string]any{
		// By image ID, never by tag: the AMI the instance records is exactly
		// what runs. The EC2-style hostname is set here because the instance
		// cannot change it from inside its UTS namespace (SP4).
		"name": instance.ID, "image": instance.ImageID, "hostname": model.Hostname(instance.ENI.PrivateIP.String()), "systemd": "always",
		"userns": map[string]string{"nsmode": "auto", "value": "size=65536"},
		// The REST spec does not parse ID mappings from an explicitly supplied
		// UserNS. Match the CLI's ParseIDMapping(auto:size=65536) result too.
		"idmappings": map[string]any{"HostUIDMapping": false, "HostGIDMapping": false, "AutoUserNs": true, "AutoUserNsOpts": map[string]uint32{"Size": 65536}},
		"netns":      map[string]string{"nsmode": "none"},
		// A console TTY gives systemd a /dev/console, like EC2's serial port.
		// Podman logs it, which is what console-output reads; nothing attaches.
		"terminal": true,
		// Bound the console log so a chatty console cannot fill the volume;
		// console-output reads only its last 64 KiB. containers.conf's
		// log_size_max does not apply to API-created containers.
		"log_configuration": map[string]any{"driver": "k8s-file", "size": consoleLogBytes},
		"cap_add":           []string{"NET_ADMIN"}, "privileged": false, "seccomp_policy": "default",
		"sysctl":          map[string]string{"net.ipv4.ping_group_range": "0 65535"},
		"labels":          map[string]string{"io.nephos.managed": "true", instanceLabel: instance.ID, "io.nephos.workspace-id": "default"},
		"annotations":     map[string]string{instanceLabel: instance.ID},
		"resource_limits": resourceLimits(instanceType),
	}
	var response struct {
		ID string `json:"Id"`
	}
	if err := c.request(ctx, http.MethodPost, "/containers/create", spec, &response); err != nil {
		if isStatus(err, http.StatusConflict) {
			ref, lookupErr := c.Lookup(ctx, identity)
			return compute.CreateResult{Reference: ref}, lookupErr
		}
		return compute.CreateResult{}, err
	}
	if !runtimeIDPattern.MatchString(response.ID) {
		return compute.CreateResult{}, fmt.Errorf("podman returned an invalid container ID: %w", compute.ErrUncertainEffect)
	}
	ref := compute.Reference{Identity: identity, ID: compute.RuntimeID(response.ID)}
	if _, err := c.inspectOwned(ctx, ref); err != nil {
		return compute.CreateResult{}, fmt.Errorf("verify created container: %w", errors.Join(err, compute.ErrUncertainEffect))
	}
	return compute.CreateResult{Reference: ref, Created: true}, nil
}

// Lookup discovers the retained container by its exact desired name and ownership.
func (c *Client) Lookup(ctx context.Context, identity compute.Identity) (compute.Reference, error) {
	if err := validIdentity(identity); err != nil {
		return compute.Reference{}, err
	}
	var doc containerInspect
	if err := c.request(ctx, http.MethodGet, "/containers/"+identity.InstanceID+"/json", nil, &doc); err != nil {
		if isStatus(err, http.StatusNotFound) {
			return compute.Reference{}, fmt.Errorf("lookup %s: %w", identity.InstanceID, compute.ErrNotFound)
		}
		return compute.Reference{}, err
	}
	if err := expected(doc, identity); err != nil {
		return compute.Reference{}, err
	}
	rememberRuntime(ctx, doc.ID)
	return compute.Reference{Identity: identity, ID: compute.RuntimeID(doc.ID)}, nil
}

// Start starts a verified Nephos-owned instance container.
func (c *Client) Start(ctx context.Context, ref compute.Reference) error {
	if _, err := c.inspectOwned(ctx, ref); err != nil {
		return err
	}
	err := c.request(ctx, http.MethodPost, "/containers/"+string(ref.ID)+"/start", nil, nil)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusInternalServerError && strings.Contains(apiErr.Detail, "no logs from conmon") {
		return errors.Join(err, compute.ErrStartUndiagnosed)
	}
	return err
}

// Stop gracefully stops one verified instance without deleting its root.
// The caller's shared shutdown deadline bounds this operation across instances.
func (c *Client) Stop(ctx context.Context, ref compute.Reference, timeout time.Duration) error {
	if timeout <= 0 {
		return fmt.Errorf("instance stop requires a positive timeout")
	}
	doc, err := c.inspectOwned(ctx, ref)
	if err != nil {
		return err
	}
	if !doc.State.Running {
		return nil
	}
	seconds := int64(timeout / time.Second)
	if timeout%time.Second != 0 {
		seconds++
	}
	return c.request(ctx, http.MethodPost, "/containers/"+string(ref.ID)+"/stop?t="+strconv.FormatInt(seconds, 10), nil, nil)
}

// Delete removes only a verified Nephos-owned instance container.
func (c *Client) Delete(ctx context.Context, ref compute.Reference) error {
	if _, err := c.inspectOwned(ctx, ref); err != nil {
		if isStatus(err, 404) {
			return nil
		}
		return err
	}
	err := c.request(ctx, http.MethodDelete, "/containers/"+string(ref.ID)+"?force=true&v=true&timeout=0", nil, nil)
	if isStatus(err, 404) {
		return nil
	}
	return err
}

// Inspect returns the observed state of a verified instance container.
func (c *Client) Inspect(ctx context.Context, ref compute.Reference) (compute.Status, error) {
	doc, err := c.inspectOwned(ctx, ref)
	if err != nil {
		return compute.Status{}, err
	}
	return compute.Status{Running: doc.State.Running, PID: doc.State.PID}, nil
}

// resourceLimits maps an instance type onto cgroup v2 limits. Swap equals
// the memory limit (no swap), so exceeding the type's memory OOM-kills a
// process inside the instance instead of paging, and the appliance is
// unaffected. The vCPU count is a hard CFS quota; burst credits are not
// simulated.
func resourceLimits(spec model.InstanceTypeSpec) map[string]any {
	const period = 100000
	return map[string]any{
		"memory": map[string]int64{"limit": spec.MemoryBytes, "swap": spec.MemoryBytes},
		"cpu":    map[string]int64{"quota": spec.VCPUs * period, "period": period},
		"pids":   map[string]int64{"limit": spec.Tasks},
	}
}
