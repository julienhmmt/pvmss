//nolint:wsl_v5 // cluster persistence keeps transaction steps adjacent
package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var (
	// ErrDuplicateCluster indicates that an active cluster already uses a name.
	ErrDuplicateCluster = errors.New("duplicate cluster")
	// ErrLastActiveCluster prevents an instance from losing its final addressable cluster.
	ErrLastActiveCluster = errors.New("last active cluster")
	// ErrInvalidClusterName indicates a name outside the cluster-name grammar.
	ErrInvalidClusterName = errors.New("invalid cluster name")
	// ErrInvalidClusterURL indicates a cluster URL that is not https, or plain http on loopback.
	ErrInvalidClusterURL = errors.New("invalid cluster url")
)

var clusterNamePattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// clusterScopedTables lists every live table that keys rows by cluster id.
// RenameCluster rewrites them all in one transaction: sessions move so
// logged-in users keep working, audit_log moves so history follows the new
// id. Add new cluster-keyed tables here. The store test checks this list
// against SQLite.
var clusterScopedTables = []string{
	"sessions",
	"disabled_users",
	"recovery_dismissals",
	"audit_log",
	"catalog_nodes",
	"catalog_storages",
	"catalog_bridges",
	"catalog_isos",
	"catalog_templates",
	"catalog_profiles",
	"catalog_tags",
	"managed_pools",
	"vm_limits",
	"node_limits",
	"quota_requests",
	"vm_leases",
	"vm_snapshot_schedules",
	"pool_quota_overrides",
	"ip_ranges",
	"ip_allocations",
	"cluster_test_results",
}

// ClusterRow is the in-memory representation of one managed cluster. TokenSecret
// is decrypted only inside the server process and is never an API response field.
type ClusterRow struct {
	Name                  string
	DisplayName           string
	URL                   string
	TLSInsecureSkipVerify bool
	TokenID               string
	TokenSecret           string
	CreatedAt             time.Time
	RemovedAt             *time.Time
	LastTestStatus        *string
	LastTestAt            *time.Time
	LastTestMessage       *string
	ProxmoxVersion        string
	// OIDCRealm is the Proxmox OpenID realm used for SSO sign-in; empty = off.
	OIDCRealm string
	// VMCreationEnabled reports whether users may create or clone VMs here.
	VMCreationEnabled bool
	RequireTOTP       bool
	// TLS is the optional per-cluster certificate material. ClientKeyPEM is
	// decrypted only in memory and is never an API response field.
	TLS ClusterTLS
}

// ClusterTLS holds PEM material used to validate the Proxmox API certificate
// (CAPEM, or pinned NodeFingerprints) and optionally to present a client
// certificate (ClientCertPEM + ClientKeyPEM, for mTLS).
type ClusterTLS struct {
	CAPEM            string
	NodeFingerprints string // SHA-256 hex, one per line
	ClientCertPEM    string
	ClientKeyPEM     string
}

// serviceTokenID is the deterministic Proxmox service token used to seed the demo clusters.
const serviceTokenID = "pvmss@pve!service" //nolint:gosec // false positive: deterministic demo token ID format, not a real secret

// CreateCluster inserts a new cluster or reactivates a row that was soft-deleted.
// The name is immutable: reactivation and updates write every mutable column except name.
func (s *Store) CreateCluster(ctx context.Context, row ClusterRow) error {
	if err := validateClusterRow(row); err != nil {
		return err
	}
	ciphertext, err := s.encryptToken(row.TokenSecret)
	if err != nil {
		return err
	}
	createdAt := row.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin cluster transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var removedAt sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT removed_at FROM clusters WHERE name = ?`, row.Name).Scan(&removedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = tx.ExecContext(ctx, `INSERT INTO clusters (name, url, tls_insecure_skip_verify, token_id, token_secret_ciphertext, created_at, display_name, require_totp) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, row.Name, row.URL, row.TLSInsecureSkipVerify, row.TokenID, ciphertext, createdAt.UTC().Format(time.RFC3339Nano), nullableString(row.DisplayName), row.RequireTOTP)
	case removedAt.Valid:
		_, err = tx.ExecContext(ctx, `UPDATE clusters SET
			url = ?, tls_insecure_skip_verify = ?, token_id = ?, token_secret_ciphertext = ?,
			display_name = ?, require_totp = ?, vm_creation_enabled = 1, oidc_realm = '',
			tls_ca_pem = '', tls_node_fingerprints = '', tls_client_cert_pem = '', tls_client_key_ciphertext = NULL,
			removed_at = NULL, last_test_status = NULL, last_test_at = NULL, last_test_message = NULL, proxmox_version = NULL
			WHERE name = ?`, row.URL, row.TLSInsecureSkipVerify, row.TokenID, ciphertext, nullableString(row.DisplayName), row.RequireTOTP, row.Name)
	default:
		return fmt.Errorf("%w: cluster %q already exists", ErrDuplicateCluster, row.Name)
	}
	if err != nil {
		return fmt.Errorf("write cluster: %w", err)
	}
	// Every cluster needs a policy row: without one the policy admin page and
	// the VM-creation gabarit check fail with a 500 for the whole cluster.
	if _, err := tx.ExecContext(ctx, defaultPolicySeed, row.Name); err != nil {
		return fmt.Errorf("seed policy row: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit cluster: %w", err)
	}
	return nil
}

// ClusterSummary contains the public settings needed to display an active cluster.
type ClusterSummary struct {
	Name              string
	DisplayName       string
	OIDCRealm         string
	VMCreationEnabled bool
	RequireTOTP       bool
	// TLSInsecureSkipVerify blocks TOTP setup: the peer is not authenticated.
	TLSInsecureSkipVerify bool
}

const clusterSummaryQuery = `SELECT name, COALESCE(display_name, ''), oidc_realm, vm_creation_enabled, require_totp, tls_insecure_skip_verify
	FROM clusters WHERE removed_at IS NULL`

func scanClusterSummary(scanner clusterScanner) (ClusterSummary, error) {
	var row ClusterSummary
	err := scanner.Scan(&row.Name, &row.DisplayName, &row.OIDCRealm, &row.VMCreationEnabled, &row.RequireTOTP, &row.TLSInsecureSkipVerify)
	return row, err
}

// GetClusterSummary reads one active cluster without loading connection credentials.
func (s *Store) GetClusterSummary(ctx context.Context, name string) (ClusterSummary, error) {
	return scanClusterSummary(s.db.QueryRowContext(ctx, clusterSummaryQuery+" AND name = ?", name))
}

// ListClusterSummaries returns active clusters ordered by name without loading connection credentials.
func (s *Store) ListClusterSummaries(ctx context.Context) ([]ClusterSummary, error) {
	rows, err := s.db.QueryContext(ctx, clusterSummaryQuery+" ORDER BY name")
	if err != nil {
		return nil, fmt.Errorf("list cluster summaries: %w", err)
	}
	defer func() { _ = rows.Close() }()

	result := make([]ClusterSummary, 0)
	for rows.Next() {
		row, err := scanClusterSummary(rows)
		if err != nil {
			return nil, fmt.Errorf("scan cluster summary: %w", err)
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate cluster summaries: %w", err)
	}
	return result, nil
}

// GetCluster returns an active cluster and decrypts its service-account secret.
func (s *Store) GetCluster(ctx context.Context, name string) (ClusterRow, error) {
	row := s.db.QueryRowContext(ctx, `SELECT name, display_name, url, tls_insecure_skip_verify, token_id, token_secret_ciphertext, created_at, removed_at, last_test_status, last_test_at, last_test_message, proxmox_version, tls_ca_pem, tls_node_fingerprints, tls_client_cert_pem, tls_client_key_ciphertext, oidc_realm, vm_creation_enabled, require_totp FROM clusters WHERE name = ? AND removed_at IS NULL`, name)
	return s.scanCluster(row)
}

// ListClusters returns every active cluster ordered by immutable logical name.
func (s *Store) ListClusters(ctx context.Context) ([]ClusterRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, display_name, url, tls_insecure_skip_verify, token_id, token_secret_ciphertext, created_at, removed_at, last_test_status, last_test_at, last_test_message, proxmox_version, tls_ca_pem, tls_node_fingerprints, tls_client_cert_pem, tls_client_key_ciphertext, oidc_realm, vm_creation_enabled, require_totp FROM clusters WHERE removed_at IS NULL ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list clusters: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result := make([]ClusterRow, 0)
	for rows.Next() {
		row, err := s.scanCluster(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate clusters: %w", err)
	}
	return result, nil
}

// UpdateCluster updates mutable connection settings without accepting a name change.
// When TokenSecret is empty the existing ciphertext is preserved untouched - no
// re-encryption churn on every call that leaves the secret unchanged.
func (s *Store) UpdateCluster(ctx context.Context, row ClusterRow) error {
	if err := validateClusterSettings(row, false); err != nil {
		return err
	}
	if _, err := s.GetCluster(ctx, row.Name); err != nil {
		return err
	}
	if row.TokenSecret != "" {
		ciphertext, err := s.encryptToken(row.TokenSecret)
		if err != nil {
			return err
		}
		_, err = s.db.ExecContext(ctx, `UPDATE clusters SET url = ?, tls_insecure_skip_verify = ?, token_id = ?, token_secret_ciphertext = ? WHERE name = ? AND removed_at IS NULL`, row.URL, row.TLSInsecureSkipVerify, row.TokenID, ciphertext, row.Name)
		if err != nil {
			return fmt.Errorf("update cluster: %w", err)
		}
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE clusters SET url = ?, tls_insecure_skip_verify = ?, token_id = ? WHERE name = ? AND removed_at IS NULL`, row.URL, row.TLSInsecureSkipVerify, row.TokenID, row.Name)
	if err != nil {
		return fmt.Errorf("update cluster: %w", err)
	}
	return nil
}

// RenameCluster renames an active cluster in one transaction: the clusters
// row itself plus every table that keys rows by cluster id
// (clusterScopedTables), including audit_log so history follows the new id.
//
// Errors: ErrInvalidClusterName for a malformed newName or newName == oldName,
// sql.ErrNoRows when oldName is unknown or soft-deleted, ErrDuplicateCluster
// when a clusters row already uses newName (active or soft-deleted) or orphan
// rows under newName trip a uniqueness constraint.
func (s *Store) RenameCluster(ctx context.Context, oldName, newName string) error {
	if !clusterNamePattern.MatchString(newName) || newName == oldName {
		return ErrInvalidClusterName
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin cluster rename: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var removedAt sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT removed_at FROM clusters WHERE name = ?`, oldName).Scan(&removedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows), removedAt.Valid:
		return sql.ErrNoRows
	case err != nil:
		return fmt.Errorf("find cluster: %w", err)
	}
	var collision int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM clusters WHERE name = ?`, newName).Scan(&collision); err != nil {
		return fmt.Errorf("check rename target: %w", err)
	}
	if collision > 0 {
		return fmt.Errorf("%w: cluster %q already exists", ErrDuplicateCluster, newName)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE clusters SET name = ? WHERE name = ?`, newName, oldName); err != nil {
		return fmt.Errorf("rename cluster row: %w", err)
	}
	for _, table := range clusterScopedTables {
		//nolint:gosec // table names come from the fixed clusterScopedTables list, never from input
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET cluster = ? WHERE cluster = ?`, newName, oldName); err != nil {
			if isSQLiteConstraint(err) {
				return fmt.Errorf("%w: rows already exist under cluster %q", ErrDuplicateCluster, newName)
			}
			return fmt.Errorf("rename cluster in %s: %w", table, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit cluster rename: %w", err)
	}
	return nil
}

// isSQLiteConstraint reports whether err is a SQLite constraint violation
// (extended codes included): orphan rows under the rename target trip
// uniqueness on the (cluster, ...) keys.
func isSQLiteConstraint(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_CONSTRAINT
}

// SoftDeleteCluster removes a cluster from active registries and clears its token and client key.
func (s *Store) SoftDeleteCluster(ctx context.Context, name string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin cluster removal: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Check existence before the active-count guard so deleting a non-existent
	// cluster always surfaces as "not found" rather than a misleading
	// last-active error when zero clusters remain.
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM clusters WHERE name = ? AND removed_at IS NULL`, name).Scan(&exists); err != nil {
		return fmt.Errorf("find active cluster: %w", err)
	}
	if exists == 0 {
		return sql.ErrNoRows
	}
	var active int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM clusters WHERE removed_at IS NULL`).Scan(&active); err != nil {
		return fmt.Errorf("count active clusters: %w", err)
	}
	if active == 1 {
		return ErrLastActiveCluster
	}
	result, err := tx.ExecContext(ctx, `UPDATE clusters SET removed_at = ?, realm_policy = '{}', token_secret_ciphertext = NULL, tls_client_key_ciphertext = NULL WHERE name = ? AND removed_at IS NULL`, time.Now().UTC().Format(time.RFC3339Nano), name)
	if err != nil {
		return fmt.Errorf("soft-delete cluster: %w", err)
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		if err != nil {
			return fmt.Errorf("count removed cluster: %w", err)
		}
		return sql.ErrNoRows
	}
	// The reset policy restarts review generations at zero.
	if _, err := tx.ExecContext(ctx, `UPDATE managed_pools SET approved_generation = 0 WHERE cluster = ?`, name); err != nil {
		return fmt.Errorf("reset grant reviews: %w", err)
	}
	// Sessions bound to the removed cluster can only fail: every request
	// resolves the client through a registry that no longer has it. Revoke
	// them in the same transaction so the removal is atomic. Local and
	// bootstrap sessions carry an empty cluster and are unaffected.
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE cluster = ?`, name); err != nil {
		return fmt.Errorf("revoke cluster sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit cluster removal: %w", err)
	}
	return nil
}

// SetClusterTestResult records an explicit connection test without actor or duration.
func (s *Store) SetClusterTestResult(ctx context.Context, name, status, version, message string, testedAt time.Time) error {
	return s.RecordClusterTest(ctx, ClusterTest{Cluster: name, Status: status, Version: version, Message: message, TestedAt: testedAt})
}

// SetDiscoveredClusterDisplayName fills an empty display name without overwriting an admin-chosen label.
func (s *Store) SetDiscoveredClusterDisplayName(ctx context.Context, name, displayName string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE clusters SET display_name = ? WHERE name = ? AND removed_at IS NULL AND (display_name IS NULL OR display_name = '')`, nullableString(displayName), name); err != nil {
		return fmt.Errorf("set discovered cluster display name: %w", err)
	}
	return nil
}

// SetClusterDisplayName records the discovered Proxmox cluster name, or clears it when empty.
func (s *Store) SetClusterDisplayName(ctx context.Context, name, displayName string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE clusters SET display_name = ? WHERE name = ? AND removed_at IS NULL`, nullableString(displayName), name)
	if err != nil {
		return fmt.Errorf("update cluster display name: %w", err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("count cluster display name update: %w", err)
	} else if affected != 1 {
		return sql.ErrNoRows
	}
	return nil
}

// SetClusterTLS replaces TLS material, storing the client key encrypted or clearing it when empty.
func (s *Store) SetClusterTLS(ctx context.Context, name string, t ClusterTLS) error {
	var keyCipher []byte
	if t.ClientKeyPEM != "" {
		var err error
		if keyCipher, err = s.encryptToken(t.ClientKeyPEM); err != nil {
			return err
		}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE clusters SET tls_ca_pem = ?, tls_node_fingerprints = ?, tls_client_cert_pem = ?, tls_client_key_ciphertext = ? WHERE name = ? AND removed_at IS NULL`, t.CAPEM, t.NodeFingerprints, t.ClientCertPEM, keyCipher, name)
	if err != nil {
		return fmt.Errorf("set cluster tls: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrInvalidClusterName
	}
	return nil
}

// SetClusterOIDCRealm records the SSO realm, or disables SSO when empty.
func (s *Store) SetClusterOIDCRealm(ctx context.Context, name, realm string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE clusters SET oidc_realm = ? WHERE name = ? AND removed_at IS NULL`, realm, name)
	if err != nil {
		return fmt.Errorf("set cluster oidc realm: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrInvalidClusterName
	}
	return nil
}

// SetClusterTOTP sets the password login policy for an active cluster.
func (s *Store) SetClusterTOTP(ctx context.Context, name string, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE clusters SET require_totp = ? WHERE name = ? AND removed_at IS NULL`, enabled, name)
	if err != nil {
		return fmt.Errorf("set cluster totp: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// SetClusterVMCreation turns VM creation (and clone) on or off for a cluster.
func (s *Store) SetClusterVMCreation(ctx context.Context, name string, enabled bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE clusters SET vm_creation_enabled = ? WHERE name = ? AND removed_at IS NULL`, enabled, name)
	if err != nil {
		return fmt.Errorf("set cluster vm creation: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

type clusterScanner interface {
	Scan(dest ...any) error
}

func (s *Store) scanCluster(scanner clusterScanner) (ClusterRow, error) {
	var (
		row                             ClusterRow
		ciphertext                      []byte
		tlsInsecure                     bool
		displayName                     sql.NullString
		createdAt, removedAt            sql.NullString
		lastStatus, lastAt, lastMessage sql.NullString
		proxmoxVersion                  sql.NullString
		keyCiphertext                   []byte
	)
	if err := scanner.Scan(&row.Name, &displayName, &row.URL, &tlsInsecure, &row.TokenID, &ciphertext, &createdAt, &removedAt, &lastStatus, &lastAt, &lastMessage, &proxmoxVersion, &row.TLS.CAPEM, &row.TLS.NodeFingerprints, &row.TLS.ClientCertPEM, &keyCiphertext, &row.OIDCRealm, &row.VMCreationEnabled, &row.RequireTOTP); err != nil {
		return ClusterRow{}, err
	}
	row.DisplayName = displayName.String
	row.TLSInsecureSkipVerify = tlsInsecure
	var err error
	if len(keyCiphertext) > 0 {
		row.TLS.ClientKeyPEM, err = s.decryptToken(keyCiphertext)
		if err != nil {
			return ClusterRow{}, fmt.Errorf("decrypt cluster client key: %w", err)
		}
	}
	row.TokenSecret, err = s.decryptToken(ciphertext)
	if err != nil {
		return ClusterRow{}, fmt.Errorf("decrypt cluster token: %w", err)
	}
	row.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt.String)
	if err != nil {
		return ClusterRow{}, fmt.Errorf("parse cluster creation: %w", err)
	}
	row.RemovedAt, err = parseOptionalTime(removedAt)
	if err != nil {
		return ClusterRow{}, fmt.Errorf("parse cluster removal: %w", err)
	}
	row.LastTestStatus = optionalString(lastStatus)
	row.LastTestMessage = optionalString(lastMessage)
	row.ProxmoxVersion = proxmoxVersion.String
	row.LastTestAt, err = parseOptionalTime(lastAt)
	if err != nil {
		return ClusterRow{}, fmt.Errorf("parse cluster test time: %w", err)
	}
	return row, nil
}

func validateClusterRow(row ClusterRow) error {
	return validateClusterSettings(row, true)
}

// ValidateClusterURL accepts HTTPS or loopback HTTP and rejects userinfo or query strings without echoing the raw URL.
func ValidateClusterURL(raw string) error {
	parsed, err := url.ParseRequestURI(raw)
	if err != nil {
		return fmt.Errorf("%w: must be an absolute URL", ErrInvalidClusterURL)
	}
	if parsed.Host == "" {
		return fmt.Errorf("%w: host is required", ErrInvalidClusterURL)
	}
	if parsed.User != nil {
		return fmt.Errorf("%w: credentials must not be embedded in the URL", ErrInvalidClusterURL)
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return fmt.Errorf("%w: query string is not allowed", ErrInvalidClusterURL)
	}
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(parsed.Hostname()) {
			return nil
		}
		return fmt.Errorf("%w: plain http is only allowed for localhost or loopback addresses, use https", ErrInvalidClusterURL)
	default:
		return fmt.Errorf("%w: scheme must be https", ErrInvalidClusterURL)
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func validateClusterSettings(row ClusterRow, requireSecret bool) error {
	if !clusterNamePattern.MatchString(row.Name) {
		return ErrInvalidClusterName
	}
	if row.TokenID == "" {
		return errors.New("cluster token id is required")
	}
	if err := ValidateClusterURL(row.URL); err != nil {
		return err
	}
	if requireSecret && row.TokenSecret == "" {
		return errors.New("cluster token secret is required")
	}
	return nil
}

func (s *Store) encryptToken(secret string) ([]byte, error) {
	if len(s.encryptionKey) == 0 {
		return nil, errors.New("cluster token encryption key is not configured")
	}
	return sealToken(s.encryptionKey, secret)
}

// EncryptClusterToken encrypts a cluster token with the store-compatible key derived from sessionSecret.
func EncryptClusterToken(secret, sessionSecret string) ([]byte, error) {
	key, err := deriveEncryptionKey(sessionSecret)
	if err != nil {
		return nil, err
	}
	return sealToken(key, secret)
}

// sealToken is AES-256-GCM with a random nonce prepended to the ciphertext.
func sealToken(key []byte, secret string) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create token cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create token gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate token nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, []byte(secret), nil), nil
}

func (s *Store) decryptToken(ciphertext []byte) (string, error) {
	if len(ciphertext) == 0 {
		return "", nil
	}
	if len(s.encryptionKey) == 0 {
		return "", errors.New("cluster token encryption key is not configured")
	}
	block, err := aes.NewCipher(s.encryptionKey)
	if err != nil {
		return "", fmt.Errorf("create token cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create token gcm: %w", err)
	}
	if len(ciphertext) < gcm.NonceSize() {
		return "", errors.New("cluster token ciphertext is truncated")
	}
	nonce, payload := ciphertext[:gcm.NonceSize()], ciphertext[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, payload, nil)
	if err != nil {
		return "", fmt.Errorf("open token ciphertext: %w", err)
	}
	return string(plaintext), nil
}

func deriveEncryptionKey(secret string) ([]byte, error) {
	if len(secret) < 32 {
		return nil, errors.New("session secret must be at least 32 bytes")
	}
	digest := sha256.Sum256([]byte(secret))
	return digest[:], nil
}

func parseOptionalTime(value sql.NullString) (*time.Time, error) {
	if !value.Valid || value.String == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value.String)
	return &parsed, err
}

func optionalString(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	result := value.String
	return &result
}

// ensureEnvCluster seeds the "default" cluster row from the PROXMOX_URL /
// PROXMOX_API_TOKEN_NAME / PROXMOX_API_TOKEN_VALUE environment variables when
// the operator selected the proxmox source and no active cluster exists yet.
// Once any row is present the env values are ignored - the admin UI owns
// cluster management from then on. Empty credentials seed nothing (config.Load
// already rejects that combination for the proxmox source).
func (s *Store) ensureEnvCluster(ctx context.Context, url, tokenID, tokenSecret string) error {
	rows, err := s.ListClusters(ctx)
	if err != nil {
		return err
	}
	if len(rows) > 0 || url == "" || tokenID == "" || tokenSecret == "" {
		return nil
	}
	return s.CreateCluster(ctx, ClusterRow{
		Name:        defaultClusterName,
		URL:         url,
		TokenID:     tokenID,
		TokenSecret: tokenSecret,
	})
}

func (s *Store) ensureSeedClusters(ctx context.Context) error {
	seeds := []ClusterRow{
		{Name: "default", DisplayName: "Demo Cluster Alpha", URL: "https://pve-a.example.com:8006/api2/json", TokenID: serviceTokenID, TokenSecret: "demo-default-service-secret"},
		{Name: "secondary", DisplayName: "Demo Cluster Beta", URL: "https://pve-b.example.com:8006/api2/json", TokenID: serviceTokenID, TokenSecret: "demo-secondary-service-secret"},
		{Name: "offline-demo", DisplayName: "Offline Demo", URL: "https://pve-c.invalid:8006/api2/json", TokenID: serviceTokenID, TokenSecret: "demo-offline-service-secret"}, //nolint:gosec // deterministic fake credential is encrypted before persistence
	}
	for _, row := range seeds {
		if err := s.CreateCluster(ctx, row); err != nil {
			if !errors.Is(err, ErrDuplicateCluster) {
				return err
			}
		}
		// Fake-only seed rows may overwrite display names; real cluster names come from /cluster/status.
		if err := s.SetClusterDisplayName(ctx, row.Name, row.DisplayName); err != nil {
			return err
		}
	}
	return s.seedDemoClusterTests(ctx)
}
