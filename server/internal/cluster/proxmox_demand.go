package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"pvmss/server/internal/store"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	sdnPath            = "/cluster/sdn"
	lockPath           = sdnPath + "/lock"
	vnetPath           = sdnPath + "/vnets"
	lockKey            = "lock-token"
	checkpointLocked   = "locked"
	checkpointApplying = "applying"
	checkpointVerify   = "verify"
)

type demandChange struct {
	client Proxmox
	rest   proxmoxRESTClient
	*store.SDNOperation
	save func(context.Context, store.SDNOperation) error
}

// OnDemandZone allows an empty dedicated zone. The host diff is a sibling of data.
func (p Proxmox) OnDemandZone(ctx context.Context, zone string) (PreparedZone, error) {
	live, err := p.privateZone(ctx, zone)
	if err != nil {
		return live, err
	}

	return live, p.rest().checkHostNetwork(ctx, live.Node)
}

func (c proxmoxRESTClient) checkHostNetwork(ctx context.Context, node string) error {
	req, err := c.buildRequest(ctx, http.MethodGet, "/nodes/"+url.PathEscape(node)+"/network", nil)
	if err != nil {
		return ErrUnsafeZone
	}

	res, err := c.http.Do(req)
	if err != nil {
		return ErrUnsafeZone
	}

	defer func() { _ = res.Body.Close() }()

	var reply struct {
		Data    []json.RawMessage
		Changes json.RawMessage
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&reply) != nil || len(reply.Data) == 0 || len(reply.Changes) != 0 {
		return ErrUnsafeZone
	}

	return nil
}

// ChangeSDN never retries a write. An interrupted operation is reconciled by
// the administrator, not replayed by a subsequent tenant request.
func (p Proxmox) ChangeSDN(ctx context.Context, op *store.SDNOperation, save func(context.Context, store.SDNOperation) error) error {
	c := demandChange{p, p.rest(), op, save}
	if !sdnID.MatchString(op.VNet) || op.Marker == "" {
		return ErrUnsafeZone
	}

	if op.Phase != "" {
		return c.recover(ctx)
	}

	if err := c.rest.checkHostNetwork(ctx, c.Node); err != nil {
		return err
	}

	if err := c.acquire(ctx); err != nil {
		return err
	}

	if err := c.validate(ctx, c.Removing); err != nil {
		return c.abort(ctx, false)
	}

	if err := c.stage(ctx); err != nil {
		return c.abort(ctx, true)
	}

	if err := c.rest.checkHostNetwork(ctx, c.Node); err != nil {
		return c.abort(ctx, true)
	}

	return c.apply(ctx)
}

func (c demandChange) acquire(ctx context.Context) error {
	if err := c.rest.read(ctx, http.MethodPost, lockPath, url.Values{"allow-pending": {"0"}}, "SDN lock", &c.Lock); err != nil || c.Lock == "" {
		return ErrUnsafeZone
	}

	c.Phase = checkpointLocked
	if err := c.save(ctx, *c.SDNOperation); err != nil {
		return c.abort(ctx, false)
	}

	return nil
}

func (c demandChange) unlock(ctx context.Context) error {
	if c.Lock == "" {
		return nil
	}
	_, err := c.rest.do(ctx, http.MethodDelete, lockPath, url.Values{lockKey: {c.Lock}})
	if err != nil {
		return ErrUnsafeZone
	}

	c.Lock = ""

	return nil
}

func (c demandChange) abort(parent context.Context, rollback bool) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 30*time.Second)
	defer cancel()

	if rollback {
		if _, err := c.rest.do(ctx, http.MethodPost, sdnPath+"/rollback", url.Values{lockKey: {c.Lock}, "release-lock": {"0"}}); err != nil {
			return ErrUnsafeZone
		}
	}

	if c.unlock(ctx) == nil {
		c.Phase = ""
	}

	return ErrUnsafeZone
}

func (c demandChange) stage(ctx context.Context) error {
	form := url.Values{lockKey: {c.Lock}}
	if c.Removing {
		_, err := c.rest.do(ctx, http.MethodDelete, vnetPath+"/"+c.VNet, form)
		return err
	}

	form.Set("zone", c.Zone)
	form.Set("vnet", c.VNet)
	form.Set("alias", c.Marker)
	_, err := c.rest.do(ctx, http.MethodPost, vnetPath, form)

	return err
}

func (c demandChange) apply(ctx context.Context) error {
	c.Phase = checkpointApplying
	if err := c.save(ctx, *c.SDNOperation); err != nil {
		return c.abort(ctx, true)
	}

	form := url.Values{lockKey: {c.Lock}, "release-lock": {"0"}}

	err := c.rest.read(ctx, http.MethodPut, sdnPath, form, "SDN apply", &c.Task)
	if err != nil || c.Task == "" {
		var rejection *RejectionError
		if errors.As(err, &rejection) && rejection.Status < 500 {
			return c.abort(ctx, true)
		}
		// Transport failure may mean commit succeeded. Keep the reservation.
		return ErrUnsafeZone
	}

	c.Phase = checkpointVerify
	if err = c.save(ctx, *c.SDNOperation); err != nil {
		return ErrUnsafeZone
	}

	return c.verify(ctx)
}

func (c demandChange) verify(ctx context.Context) error {
	err := c.wait(ctx)
	if err == nil {
		err = c.validate(ctx, !c.Removing)
	}

	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	if unlockErr := c.unlock(cleanup); unlockErr != nil {
		return unlockErr
	}

	if saveErr := c.save(cleanup, *c.SDNOperation); saveErr != nil {
		return ErrUnsafeZone
	}

	if err != nil {
		return ErrUnsafeZone
	}

	return nil
}

// Recover never invokes global rollback with a stale lock. A new clean lock
// proves that no staged changes remain. Inspect live state before publishing.
func (c demandChange) recover(ctx context.Context) error {
	if c.Lock != "" {
		if err := c.unlock(ctx); err != nil {
			return err
		}

		if err := c.save(ctx, *c.SDNOperation); err != nil {
			return ErrUnsafeZone
		}
	}

	if err := c.rest.checkHostNetwork(ctx, c.Node); err != nil {
		return err
	}

	var token string
	if err := c.rest.read(ctx, http.MethodPost, lockPath, url.Values{"allow-pending": {"0"}}, "SDN lock", &token); err != nil || token == "" {
		return ErrUnsafeZone
	}

	c.Lock = token
	if err := c.save(ctx, *c.SDNOperation); err != nil {
		_ = c.unlock(ctx)
		return ErrUnsafeZone
	}

	if err := c.validate(ctx, c.Removing); err == nil {
		return c.abort(ctx, false)
	}

	if c.Task == "" {
		err := c.validate(ctx, !c.Removing)
		if c.unlock(ctx) != nil || err != nil {
			return ErrUnsafeZone
		}

		return nil
	}

	return c.verify(ctx)
}

func (c demandChange) validate(ctx context.Context, present bool) error {
	zone, err := c.client.privateZone(ctx, c.Zone)
	if err != nil || zone.Node != c.Node || zone.Used[c.VNet] || slices.Contains(zone.VNets, c.VNet) != present {
		return ErrUnsafeZone
	}

	if present {
		if zone.Markers[c.VNet] != c.Marker {
			return ErrUnsafeZone
		}

		return nil
	}

	var rows []struct{ Iface string }

	err = c.rest.read(ctx, http.MethodGet, "/nodes/"+url.PathEscape(c.Node)+"/network", url.Values{proxmoxResourceTypeParam: {"any_bridge"}}, "bridge state", &rows)
	if err != nil || len(rows) == 0 {
		return ErrUnsafeZone
	}

	for _, row := range rows {
		if row.Iface == c.VNet {
			return ErrUnsafeZone
		}
	}

	return nil
}

func (c demandChange) wait(ctx context.Context) error {
	fields := strings.Split(c.Task, ":")
	if len(fields) < 7 || fields[0] != "UPID" || fields[1] != c.Node || fields[5] != "reloadnetworkall" {
		return ErrUnsafeZone
	}

	start, err := strconv.ParseInt(fields[4], 16, 64)
	if err != nil {
		return ErrUnsafeZone
	}

	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()

	for {
		var task struct{ Status, ExitStatus string }

		err = c.rest.read(ctx, http.MethodGet, "/nodes/"+url.PathEscape(c.Node)+"/tasks/"+url.PathEscape(c.Task)+"/status", nil, "SDN task", &task)
		if err != nil {
			return ErrUnsafeZone
		}

		if task.Status == "stopped" && task.ExitStatus == "OK" {
			return c.nodeReload(ctx, start)
		}

		if task.Status != "running" {
			return ErrUnsafeZone
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// PVE can report global success after a failed node reload.
func (c demandChange) nodeReload(ctx context.Context, start int64) error {
	var tasks []struct {
		ID, Type, Status string
		StartTime        int64
	}

	form := url.Values{"typefilter": {"srvreload"}, "source": {"all"}, "since": {strconv.FormatInt(start, 10)}}

	err := c.rest.read(ctx, http.MethodGet, "/nodes/"+url.PathEscape(c.Node)+"/tasks", form, "node reload", &tasks)
	if err != nil {
		return ErrUnsafeZone
	}

	var (
		latest  int64
		success bool
	)

	for _, t := range tasks {
		if t.Type != "srvreload" || t.ID != "networking" || t.StartTime < start || t.StartTime < latest {
			continue
		}

		success = t.StartTime > latest && t.Status == "OK"
		latest = t.StartTime
	}

	if !success {
		return ErrUnsafeZone
	}

	return nil
}
