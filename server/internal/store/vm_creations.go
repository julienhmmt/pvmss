package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Statuses of a VM creation. A creation leaves "running" exactly once.
const (
	CreationRunning = "running"
	// CreationDone means the VM exists; its warnings name the failed steps.
	CreationDone = "done"
	// CreationFailed means the clone failed and the VM was removed.
	CreationFailed = "failed"
	// CreationInterrupted means PVMSS gave up on the clone: the VM is kept but
	// its settings may be missing.
	CreationInterrupted = "interrupted"
)

// creationRetention is how long a finished creation is remembered.
const creationRetention = 7 * 24 * time.Hour

// maxListedCreations bounds what one user reads back.
const maxListedCreations = 50

// creationsTable follows the VMs made from a template or duplicated, from the
// moment Proxmox accepts the clone.
const creationsTable = `
CREATE TABLE vm_creations (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	actor       TEXT NOT NULL,
	cluster     TEXT NOT NULL,
	vmid        INTEGER NOT NULL,
	name        TEXT NOT NULL,
	upid        TEXT NOT NULL,
	kind        TEXT NOT NULL,
	status      TEXT NOT NULL,
	-- JSON array of the texts in server/internal/vm/create_dispatch.go.
	warnings    TEXT NOT NULL DEFAULT '[]',
	error       TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX vm_creations_actor ON vm_creations (actor, cluster, id);
`

// creationResumeColumns hold what a restart needs to finish a running creation,
// as JSON (vm.ClonePlan and vm.CloneProgress). They never hold a password, and
// are emptied when the creation ends.
const creationResumeColumns = `
ALTER TABLE vm_creations ADD COLUMN plan TEXT NOT NULL DEFAULT '';
ALTER TABLE vm_creations ADD COLUMN progress TEXT NOT NULL DEFAULT '';
`

const creationColumns = `id, actor, cluster, vmid, name, upid, kind, status, warnings, error, created_at, finished_at, plan, progress`

// VMCreation is one vm_creations row.
type VMCreation struct {
	ID      int64
	Actor   string
	Cluster string
	VMID    int
	Name    string
	UPID    string
	// Kind is the audit action of the creation: vm_create or vm_clone.
	Kind       string
	Status     string
	Warnings   []string
	Error      string
	CreatedAt  string
	FinishedAt string
	// Plan and Progress are only set while the creation runs.
	Plan     string
	Progress string
}

// StartVMCreation records a clone Proxmox just accepted and returns its id. It
// also forgets the creations finished long ago.
func (s *Store) StartVMCreation(ctx context.Context, row VMCreation) (int64, error) {
	limit := time.Now().UTC().Add(-creationRetention).Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM vm_creations WHERE status <> ? AND finished_at < ?`, CreationRunning, limit); err != nil {
		return 0, fmt.Errorf("prune vm creations: %w", err)
	}

	result, err := s.db.ExecContext(ctx,
		`INSERT INTO vm_creations (actor, cluster, vmid, name, upid, kind, status, created_at, plan) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		row.Actor, row.Cluster, row.VMID, row.Name, row.UPID, row.Kind, CreationRunning, nowRFC3339(), row.Plan)
	if err != nil {
		return 0, fmt.Errorf("insert vm creation: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read vm creation id: %w", err)
	}

	return id, nil
}

// SaveVMCreationProgress records how far a running creation went.
func (s *Store) SaveVMCreationProgress(ctx context.Context, id int64, progress string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE vm_creations SET progress = ? WHERE id = ? AND status = ?`, progress, id, CreationRunning); err != nil {
		return fmt.Errorf("save vm creation progress: %w", err)
	}

	return nil
}

// FinishVMCreation records the outcome of a running creation.
func (s *Store) FinishVMCreation(ctx context.Context, id int64, status string, warnings []string, message string) error {
	encoded, err := json.Marshal(append([]string{}, warnings...))
	if err != nil {
		return fmt.Errorf("encode vm creation warnings: %w", err)
	}

	_, err = s.db.ExecContext(ctx,
		`UPDATE vm_creations SET status = ?, warnings = ?, error = ?, finished_at = ?, plan = '', progress = '' WHERE id = ? AND status = ?`,
		status, string(encoded), message, nowRFC3339(), id, CreationRunning)
	if err != nil {
		return fmt.Errorf("finish vm creation: %w", err)
	}

	return nil
}

// ListVMCreations returns a user's creations on a cluster: the running ones
// first, then the finished ones, newest first.
func (s *Store) ListVMCreations(ctx context.Context, actor, cluster string) ([]VMCreation, error) {
	return s.queryVMCreations(ctx, `SELECT `+creationColumns+` FROM vm_creations WHERE actor = ? AND cluster = ? ORDER BY status = ? DESC, id DESC LIMIT ?`,
		actor, cluster, CreationRunning, maxListedCreations)
}

// RunningVMCreations returns every creation that has not ended, oldest first. At
// startup, those are the ones the last stop cut short.
func (s *Store) RunningVMCreations(ctx context.Context) ([]VMCreation, error) {
	return s.queryVMCreations(ctx, `SELECT `+creationColumns+` FROM vm_creations WHERE status = ? ORDER BY id`, CreationRunning)
}

func (s *Store) queryVMCreations(ctx context.Context, query string, args ...any) ([]VMCreation, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query vm creations: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []VMCreation

	for rows.Next() {
		var (
			row      VMCreation
			warnings string
		)

		if err := rows.Scan(&row.ID, &row.Actor, &row.Cluster, &row.VMID, &row.Name, &row.UPID, &row.Kind,
			&row.Status, &warnings, &row.Error, &row.CreatedAt, &row.FinishedAt, &row.Plan, &row.Progress); err != nil {
			return nil, fmt.Errorf("scan vm creation: %w", err)
		}

		if err := json.Unmarshal([]byte(warnings), &row.Warnings); err != nil {
			return nil, fmt.Errorf("decode vm creation warnings: %w", err)
		}

		out = append(out, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate vm creations: %w", err)
	}

	return out, nil
}
