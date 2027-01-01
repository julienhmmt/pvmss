package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	actionStart    = "start"
	actionStop     = "stop"
	actionShutdown = "shutdown"
	actionReboot   = "reboot"
	actionReset    = "reset"
	actionPause    = "pause"
	actionResume   = "resume"
	actionDelete   = "delete"
)

// shutdownTimeout bounds ACPI shutdown so the task cannot wait on the guest forever.
// It is a var only so tests can shorten it.
var shutdownTimeout = 60 * time.Second

// proxmoxValidActions defensively gates actions before any HTTP call.
var proxmoxValidActions = map[string]bool{
	actionStart: true, actionStop: true, actionShutdown: true,
	actionReboot: true, actionReset: true,
	actionPause: true, actionResume: true,
}

func vmConfigPath(node string, vmid int) string {
	return fmt.Sprintf("/nodes/%s/qemu/%d/config", url.PathEscape(node), vmid)
}

// actionForm bounds shutdown, and stop uses overrule-shutdown=1 so a pending shutdown cannot make stop a no-op.
// skiplock is never sent because Proxmox rejects it under API-token authentication.
func actionForm(action string) url.Values {
	switch action {
	case actionShutdown:
		return url.Values{"timeout": {strconv.Itoa(int(shutdownTimeout.Seconds()))}, "forceStop": {"0"}}
	case actionStop:
		return url.Values{"overrule-shutdown": {"1"}}
	}

	return nil
}

// Action discards the task UPID; callers needing the outcome use ActionTask.
func (p Proxmox) Action(ctx context.Context, node string, vmid int, action string) error {
	_, err := p.ActionTask(ctx, node, vmid, action)

	return err
}

// ActionTask returns the started task UPID; task failure is visible only through TaskStatus.
func (p Proxmox) ActionTask(ctx context.Context, node string, vmid int, action string) (string, error) {
	if !proxmoxValidActions[action] {
		return "", ErrInvalidAction
	}

	verb := action
	if action == actionPause {
		verb = "suspend" // Proxmox has no status/pause
	}

	var upid string
	if err := p.rest().read(ctx, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu/%d/status/%s", url.PathEscape(node), vmid, verb), actionForm(action), "action upid", &upid); err != nil {
		return "", err
	}

	return upid, nil
}

// deleteTaskTimeout bounds the wait for a VM destroy task.
const deleteTaskTimeout = 30 * time.Second

// Delete purges backup and pool references with the VM and waits for the destroy
// task, so that the VM is gone when it returns and a failed destroy is an error.
// A task still running at deleteTaskTimeout counts as accepted.
// Proxmox's running-VM refusal is mapped to ErrVMRunning so callers can choose force-stop first.
func (p Proxmox) Delete(ctx context.Context, node string, vmid int) error {
	var upid string

	err := p.rest().read(ctx, http.MethodDelete,
		fmt.Sprintf("/nodes/%s/qemu/%d", url.PathEscape(node), vmid), url.Values{"purge": {"1"}}, "destroy task", &upid)
	if err == nil {
		err = p.waitTask(ctx, upid, deleteTaskTimeout)
		if err != nil && !errors.Is(err, ErrTaskFailed) {
			return nil // Proxmox accepted the destroy; only its outcome is unknown.
		}
	}

	switch {
	case err != nil && strings.Contains(err.Error(), "is running"):
		return fmt.Errorf("%w: %w", ErrVMRunning, err)
	case err != nil && strings.Contains(err.Error(), "still in use by linked"):
		return fmt.Errorf("%w: %w", ErrTemplateInUse, err)
	}

	return err
}

// UpdateTemplate implements TemplateWriter in one request, so a refused value changes nothing.
func (p Proxmox) UpdateTemplate(ctx context.Context, node string, vmid int, settings TemplateSettings) error {
	form := hardwareForm(settings.Sockets, settings.Cores, settings.MemoryMB)
	form.Set("name", settings.Name)

	if settings.Description == "" {
		form.Set(actionDelete, "description")
	} else {
		form.Set("description", settings.Description)
	}

	_, err := p.rest().do(ctx, http.MethodPut, vmConfigPath(node, vmid), form)

	return err
}

// Patch writes only non-empty name and description values.
func (p Proxmox) Patch(ctx context.Context, node string, vmid int, name, description string) error {
	form := url.Values{}
	if name != "" {
		form.Set("name", name)
	}

	if description != "" {
		form.Set("description", description)
	}

	if len(form) == 0 {
		return nil
	}

	_, err := p.rest().do(ctx, http.MethodPut, vmConfigPath(node, vmid), form)

	return err
}

// ClearDescription implements Writer via PUT config delete=description.
func (p Proxmox) ClearDescription(ctx context.Context, node string, vmid int) error {
	_, err := p.rest().do(ctx, http.MethodPut, vmConfigPath(node, vmid), url.Values{"delete": {"description"}})

	return err
}

// AddDisk allocates the next free bus slot from the live config, not the caller's cached view.
func (p Proxmox) AddDisk(ctx context.Context, node string, vmid int, bus, storage string, sizeGB int) (string, error) {
	rest := p.rest()

	cfg, err := fetchVMConfig(ctx, rest, node, vmid)
	if err != nil {
		return "", err
	}

	key, err := nextProxmoxDiskKey(cfg, DiskBus(bus))
	if err != nil {
		return "", err
	}

	form := url.Values{key: {fmt.Sprintf("%s:%d", storage, sizeGB) + formatOption(p.diskFormat(ctx, node, storage, diskNew))}}
	// Proxmox refuses the write if the config changed since it was read, instead
	// of replacing a disk that another request put in the same slot.
	if digest := cfg.str("digest"); digest != "" {
		form.Set("digest", digest)
	}

	_, err = rest.do(ctx, http.MethodPut, vmConfigPath(node, vmid), form)
	if err != nil {
		return "", err
	}

	return key, nil
}

func nextProxmoxDiskKey(cfg proxmoxVMConfig, bus DiskBus) (string, error) {
	maxIndex, ok := proxmoxBusRange[bus]
	if !ok {
		return "", fmt.Errorf("%w: unknown disk bus %q", ErrInvalidAction, bus)
	}

	for index := 0; index <= maxIndex; index++ {
		key := fmt.Sprintf("%s%d", bus, index)
		if key == cdromDiskKey || key == cloudInitDiskKey {
			continue
		}

		if _, exists := cfg[key]; !exists {
			return key, nil
		}
	}

	return "", fmt.Errorf("no free %s disk slot", bus)
}

// ResizeDisk sets an absolute new size; Proxmox rejects shrinking.
func (p Proxmox) ResizeDisk(ctx context.Context, node string, vmid int, diskKey string, sizeGB int) error {
	raw, err := p.rest().do(ctx, http.MethodPut, fmt.Sprintf("/nodes/%s/qemu/%d/resize", url.PathEscape(node), vmid), url.Values{
		"disk": {diskKey},
		"size": {fmt.Sprintf("%dG", sizeGB)},
	})
	if err != nil {
		return err
	}

	// PVE 8+ resizes in a task and returns its UPID; older versions return
	// null after resizing synchronously.
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}

	var upid string
	if err := decodeData(raw, &upid); err != nil {
		return fmt.Errorf("decode resize task: %w", err)
	}

	return p.waitTask(ctx, upid, resizeTaskTimeout)
}

// resizeTaskTimeout bounds the wait for a disk resize task.
const resizeTaskTimeout = 60 * time.Second

// taskPollInterval is how often waitTask re-reads a task; a var for tests.
var taskPollInterval = 500 * time.Millisecond

// ErrTaskFailed tells a task that ended in error from one whose outcome is unknown.
var ErrTaskFailed = errors.New("failed")

// waitTask polls a Proxmox task until it ends; a failed task is an error.
func (p Proxmox) waitTask(ctx context.Context, upid string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		status, err := p.TaskStatus(ctx, upid)
		if err != nil {
			return fmt.Errorf("read task %s: %w", upid, err)
		}

		switch status.State {
		case TaskOK:
			return nil
		case TaskError:
			return fmt.Errorf("task %s %w: %s", upid, ErrTaskFailed, status.ExitMessage)
		case TaskRunning:
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("task %s did not finish: %w", upid, ctx.Err())
		case <-time.After(taskPollInterval):
		}
	}
}

// DeleteDisk uses force=1 so the backing volume is purged instead of left unused.
func (p Proxmox) DeleteDisk(ctx context.Context, node string, vmid int, diskKey string) error {
	_, err := p.rest().do(ctx, http.MethodPut, fmt.Sprintf("/nodes/%s/qemu/%d/unlink", url.PathEscape(node), vmid), url.Values{
		"idlist": {diskKey},
		"force":  {"1"},
	})

	return err
}

// SetCDROM implements Writer against the fixed ide2 slot (client.go).
func (p Proxmox) SetCDROM(ctx context.Context, node string, vmid int, cdrom CDROMState) error {
	path := vmConfigPath(node, vmid)
	rest := p.rest()

	// A template clone keeps Proxmox's cloud-init drive on ide2. That slot is
	// not ours to mount over, empty or delete.
	cfg, err := fetchVMConfig(ctx, rest, node, vmid)
	if err != nil {
		return err
	}

	if occupiedByNonISO(cfg) {
		return fmt.Errorf("%w: %s holds a non-ISO drive (cloud-init)", ErrInvalidAction, cdromDiskKey)
	}

	switch cdrom.State {
	case CDROMAbsent:
		_, err = rest.do(ctx, http.MethodPut, path, url.Values{actionDelete: {cdromDiskKey}})
	case CDROMEmpty:
		_, err = rest.do(ctx, http.MethodPut, path, url.Values{cdromDiskKey: {"none,media=cdrom"}})
	case CDROMMounted:
		_, err = rest.do(ctx, http.MethodPut, path, url.Values{cdromDiskKey: {cdrom.ISOVolID + ",media=cdrom"}})
	default:
		return fmt.Errorf("%w: unknown cdrom state %q", ErrInvalidAction, cdrom.State)
	}

	return err
}

// SetBootOrder writes boot=order; empty deletes the key and restores Proxmox defaults.
func (p Proxmox) SetBootOrder(ctx context.Context, node string, vmid int, order []string) error {
	form := url.Values{}
	if len(order) == 0 {
		form.Set(actionDelete, "boot")
	} else {
		form.Set("boot", "order="+strings.Join(order, ";"))
	}

	_, err := p.rest().do(ctx, http.MethodPut, vmConfigPath(node, vmid), form)

	return err
}

// UpdateNetwork replaces the NIC set and deletes live netN entries absent from the desired set.
func (p Proxmox) UpdateNetwork(ctx context.Context, node string, vmid int, interfaces []NetworkInterface) error {
	return p.UpdateSharedNetwork(ctx, node, vmid, interfaces, nil)
}

// UpdateSharedNetwork preserves private slots even when the caller's inventory is stale.
func (p Proxmox) UpdateSharedNetwork(ctx context.Context, node string, vmid int, interfaces []NetworkInterface, reserved []string) error {
	rest := p.rest()

	cfg, err := fetchVMConfig(ctx, rest, node, vmid)
	if err != nil {
		return err
	}

	keep := make(map[int]bool, len(interfaces))
	form := url.Values{}

	if err := preservePrivate(cfg, reserved, form, keep); err != nil {
		return err
	}

	for _, iface := range interfaces {
		if keep[iface.Index] || slices.Contains(reserved, iface.Bridge) {
			return ErrUnsafeZone
		}

		keep[iface.Index] = true

		key := fmt.Sprintf("net%d", iface.Index)
		value := encodeNetValue(iface)

		// Keep options PVMSS does not model (queues, link_down, ...) from the live NIC.
		if existing, ok := cfg[key].(string); ok && existing != "" {
			value = mergeNetValue(existing, value)
		}

		form.Set(key, value)
	}

	var toDelete []string

	for index := range NetworkSlots {
		if keep[index] {
			continue
		}

		key := fmt.Sprintf("net%d", index)
		if _, exists := cfg[key]; exists {
			toDelete = append(toDelete, key)
		}
	}

	if len(toDelete) > 0 {
		form.Set(actionDelete, strings.Join(toDelete, ","))
	}

	_, err = rest.do(ctx, http.MethodPut, vmConfigPath(node, vmid), form)

	return err
}

func hardwareForm(sockets, cores, memoryMB int) url.Values {
	return url.Values{
		"sockets": {strconv.Itoa(sockets)},
		"cores":   {strconv.Itoa(cores)},
		"memory":  {strconv.Itoa(memoryMB)},
	}
}

// UpdateHardware always writes tags, even empty, rather than treating empty as unchanged.
func (p Proxmox) UpdateHardware(ctx context.Context, node string, vmid, sockets, cores, memoryMB int, tags []string) error {
	form := hardwareForm(sockets, cores, memoryMB)
	form.Set("tags", strings.Join(tags, ";"))

	_, err := p.rest().do(ctx, http.MethodPut, vmConfigPath(node, vmid), form)

	return err
}

// SetTags writes only the tags key, leaving hardware untouched.
func (p Proxmox) SetTags(ctx context.Context, node string, vmid int, tags []string) error {
	form := url.Values{
		"tags": {strings.Join(tags, ";")},
	}

	_, err := p.rest().do(ctx, http.MethodPut, vmConfigPath(node, vmid), form)

	return err
}

// EnableSerial provisions socket-backed serial0, which needs no host device and is safe to add.
func (p Proxmox) EnableSerial(ctx context.Context, node string, vmid int) error {
	_, err := p.rest().do(ctx, http.MethodPut, vmConfigPath(node, vmid), url.Values{
		"serial0": {"socket"},
	})

	return err
}

// ReadFirmwareConfig reads live firmware state because the projection does not hydrate it.
func (p Proxmox) ReadFirmwareConfig(ctx context.Context, node string, vmid int) (FirmwareConfig, error) {
	cfg, err := fetchVMConfig(ctx, p.rest(), node, vmid)
	if err != nil {
		return FirmwareConfig{}, err
	}

	fw := FirmwareConfig{
		BIOS:       cfg.str("bios"),
		Machine:    cfg.str("machine"),
		HasEFIDisk: cfg.str("efidisk0") != "",
		HasTPM:     cfg.str("tpmstate0") != "",
	}

	// Secure Boot is encoded as pre-enrolled-keys=1 on efidisk0.
	if fw.HasEFIDisk {
		fw.SecureBoot = strings.Contains(cfg.str("efidisk0"), "pre-enrolled-keys=1")
	}

	return fw, nil
}

// RetrofitToSeaBIOS deletes UEFI keys in one PUT after the caller validates and stops the VM.
func (p Proxmox) RetrofitToSeaBIOS(ctx context.Context, node string, vmid int) error {
	_, err := p.rest().do(ctx, http.MethodPut, vmConfigPath(node, vmid), url.Values{
		actionDelete: {"bios,machine,efidisk0,tpmstate0"},
	})

	return err
}

func preservePrivate(cfg proxmoxVMConfig, reserved []string, form url.Values, keep map[int]bool) error {
	if len(reserved) > 0 {
		if cfg.str("digest") == "" {
			return ErrUnsafeZone
		}

		form.Set("digest", cfg.str("digest"))

		for _, nic := range parseNetworkInterfaces(cfg) {
			if slices.Contains(reserved, nic.Bridge) {
				keep[nic.Index] = true
			}
		}
	}

	return nil
}
