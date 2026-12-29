package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// CheckPrivateNetworkFirewall reads live settings each time. Private VNets
// expose the host's IPv6 link-local address even without a gateway.
func (p Proxmox) CheckPrivateNetworkFirewall(ctx context.Context, node string) error {
	rest := p.rest()

	raw, err := rest.do(ctx, http.MethodGet, "/cluster/firewall/options", nil)
	if err != nil {
		return fmt.Errorf("read datacenter firewall options: %w", err)
	}

	var dc struct {
		Enable   int    `json:"enable"`
		PolicyIn string `json:"policy_in"`
	}
	if err := decodeData(raw, &dc); err != nil {
		return fmt.Errorf("decode datacenter firewall options: %w", err)
	}

	if dc.Enable != 1 || (dc.PolicyIn != "DROP" && dc.PolicyIn != "REJECT") {
		return errors.New("private networks require an enabled datacenter firewall with DROP or REJECT input policy")
	}

	raw, err = rest.do(ctx, http.MethodGet, "/nodes/"+url.PathEscape(node)+"/firewall/options", nil)
	if err != nil {
		return fmt.Errorf("read node firewall options: %w", err)
	}

	// Proxmox enables the host firewall unless explicitly disabled.
	var host *struct {
		Enable *int `json:"enable"`
	}
	if err := decodeData(raw, &host); err != nil {
		return fmt.Errorf("decode node firewall options: %w", err)
	}

	if host == nil || (host.Enable != nil && *host.Enable != 1) {
		return errors.New("private networks require an enabled node firewall")
	}

	return nil
}
