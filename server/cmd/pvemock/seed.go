package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"pvmss/server/internal/pvemock"
	"strings"
	"time"
)

const (
	seedTimeout  = 2 * time.Minute
	seedPoll     = 300 * time.Millisecond
	csrfCookie   = "pvmss_csrf"
	mainCluster  = "default"
	otherCluster = "secondary"
	// Nothing listens on the discard port, so this cluster stays unreachable.
	deadURL = "http://127.0.0.1:9"
)

type object = map[string]any

// seeder prepares a PVMSS instance through its admin API, as an administrator would.
type seeder struct {
	base   *url.URL
	client *http.Client
	// demo approves enough to create a VM at once and leaves out the dead cluster.
	demo bool
}

func newSeeder(target, certFile, keyFile string) (*seeder, error) {
	base, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("parse PVMSS address: %w", err)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("create cookie jar: %w", err)
	}

	transport := &http.Transport{}

	if certFile != "" {
		pair, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, fmt.Errorf("load client certificate: %w", err)
		}

		transport.TLSClientConfig = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	}

	return &seeder{base: base, client: &http.Client{Jar: jar, Timeout: 30 * time.Second, Transport: transport}}, nil
}

// run registers the clusters, approves a small catalog and gives alice and bob
// their pools. Without demo, no bridge or ISO is approved, so the rejection
// paths stay visible. An instance that already has the main cluster is left alone.
func (s *seeder) run(ctx context.Context, password, mainURL, secondaryURL string) error {
	ctx, cancel := context.WithTimeout(ctx, seedTimeout)
	defer cancel()

	if err := s.waitHealthy(ctx); err != nil {
		return err
	}

	if err := s.call(ctx, http.MethodPost, "/api/v1/auth/admin-login", object{"password": password}, nil); err != nil {
		return err
	}

	var existing []struct {
		Name string `json:"name"`
	}
	if err := s.call(ctx, http.MethodGet, "/api/v1/admin/clusters", nil, &existing); err != nil {
		return err
	}

	for _, row := range existing {
		if row.Name == mainCluster {
			return nil
		}
	}

	if err := s.addClusters(ctx, mainURL, secondaryURL); err != nil {
		return err
	}

	if err := s.approveCatalog(ctx); err != nil {
		return err
	}

	if !s.demo {
		return nil
	}

	return s.approveDemoCatalog(ctx)
}

// approveDemoCatalog adds what a visitor needs to create a VM from an ISO or a
// template.
func (s *seeder) approveDemoCatalog(ctx context.Context) error {
	bridge := func(node string) object {
		return object{"cluster": mainCluster, "node": node, "name": "vmbr0", "enabled": true}
	}
	iso := func(node, file string) object {
		return object{"cluster": mainCluster, "node": node, "storage": pvemock.StorageLocal, "file": file, "enabled": true}
	}
	template := func(vmid int) object {
		return object{"cluster": mainCluster, "vmid": vmid, "enabled": true}
	}

	steps := []struct {
		path string
		body object
	}{
		{"/api/v1/admin/storages/toggle", object{"cluster": mainCluster, "name": pvemock.StorageLocalLVM, "node": pvemock.Node02, "enabled": true}},
		{"/api/v1/admin/bridges/toggle", bridge(pvemock.Node01)},
		{"/api/v1/admin/bridges/toggle", bridge(pvemock.Node02)},
		{"/api/v1/admin/isos/toggle", iso(pvemock.Node01, "debian-12-generic-amd64.iso")},
		{"/api/v1/admin/isos/toggle", iso(pvemock.Node01, "ubuntu-24.04-server-amd64.iso")},
		{"/api/v1/admin/isos/toggle", iso(pvemock.Node02, "rocky-9-generic-x86_64.iso")},
		{"/api/v1/admin/templates/toggle", template(9000)},
		{"/api/v1/admin/templates/toggle", template(9001)},
	}
	for _, step := range steps {
		if err := s.call(ctx, http.MethodPost, step.path, step.body, nil); err != nil {
			return err
		}
	}

	return nil
}

func (s *seeder) addClusters(ctx context.Context, mainURL, secondaryURL string) error {
	clusters := []struct{ name, label, url string }{
		{mainCluster, "Demo Cluster Alpha", mainURL},
		{otherCluster, "Demo Cluster Beta", secondaryURL},
		{"offline-demo", "Offline Demo", deadURL},
	}
	for _, row := range clusters {
		if row.url == "" || (s.demo && row.url == deadURL) {
			continue
		}

		if err := s.call(ctx, http.MethodPost, "/api/v1/admin/clusters", object{
			"name": row.name, "displayName": row.label, "url": row.url,
			"tokenId": pvemock.TokenID, "tokenSecret": pvemock.TokenSecret,
		}, nil); err != nil {
			return err
		}

		if row.url == deadURL {
			continue
		}

		if err := s.call(ctx, http.MethodPost, "/api/v1/admin/recovery", object{
			"cluster": row.name, "pools": []string{pvemock.PoolAlice, pvemock.PoolBob},
		}, nil); err != nil {
			return err
		}
	}

	return nil
}

func (s *seeder) approveCatalog(ctx context.Context) error {
	const post = http.MethodPost

	profile := func(id, label string, cores, memoryMB, diskGB int) object {
		return object{"id": id, "label": label, "sockets": 1, "cpuCores": cores, "memoryMB": memoryMB, "diskGB": diskGB, "bus": "scsi"}
	}
	storage := func(name, node string) object {
		return object{"cluster": mainCluster, "name": name, "node": node, "enabled": true}
	}

	steps := []struct {
		method, path string
		body         object
	}{
		{post, "/api/v1/admin/nodes/toggle", object{"cluster": mainCluster, "name": pvemock.Node01, "enabled": true}},
		{post, "/api/v1/admin/nodes/toggle", object{"cluster": mainCluster, "name": pvemock.Node02, "enabled": true}},
		{post, "/api/v1/admin/storages/toggle", storage(pvemock.StorageLocalLVM, pvemock.Node01)},
		{post, "/api/v1/admin/storages/toggle", storage(pvemock.StorageLocal, pvemock.Node02)},
		{post, "/api/v1/admin/storages/toggle", storage(pvemock.StorageCeph, pvemock.Node02)},
		{post, "/api/v1/admin/profiles/import", object{"clusters": []string{mainCluster}, "profiles": []object{
			profile("small", "Small (1 vCPU, 2 GB, 20 GB)", 1, 2048, 20),
			profile("medium", "Medium (2 vCPU, 4 GB, 40 GB)", 2, 4096, 40),
			profile("large", "Large (4 vCPU, 8 GB, 80 GB)", 4, 8192, 80),
		}}},
		{post, "/api/v1/admin/tags", object{"cluster": mainCluster, "name": "pvmss", "color": "#4f46e5"}},
		{http.MethodPut, "/api/v1/admin/policy", object{"cluster": mainCluster, "gabarit": object{
			"maxSockets": 4, "maxCores": 8, "maxMemoryMB": 16384, "maxDiskPerVmGb": 500, "maxNetworkCards": 4, "maxSnapshots": 5,
		}, "quota": object{"maxVmPerUser": -1}}},
	}
	for _, step := range steps {
		if err := s.call(ctx, step.method, step.path, step.body, nil); err != nil {
			return err
		}
	}

	return nil
}

func (s *seeder) waitHealthy(ctx context.Context) error {
	for {
		err := s.call(ctx, http.MethodGet, "/health", nil, nil)
		if err == nil {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("PVMSS did not answer: %w", err)
		case <-time.After(seedPoll):
		}
	}
}

// call sends one JSON request and decodes the answer into out when it is not nil.
func (s *seeder) call(ctx context.Context, method, path string, body, out any) error {
	var payload io.Reader = http.NoBody

	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s: %w", path, err)
		}

		payload = bytes.NewReader(encoded)
	}

	request, err := http.NewRequestWithContext(ctx, method, s.base.JoinPath(path).String(), payload)
	if err != nil {
		return fmt.Errorf("build %s: %w", path, err)
	}

	request.Header.Set("Content-Type", "application/json")

	for _, cookie := range s.client.Jar.Cookies(s.base) {
		if cookie.Name == csrfCookie {
			request.Header.Set("X-Csrf-Token", cookie.Value)
		}
	}

	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}

	defer func() { _ = response.Body.Close() }()

	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}

	if response.StatusCode >= http.StatusMultipleChoices {
		return errors.New(method + " " + path + ": " + response.Status + " " + strings.TrimSpace(string(answer)))
	}

	if out == nil {
		return nil
	}

	if err := json.Unmarshal(answer, out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}

	return nil
}
