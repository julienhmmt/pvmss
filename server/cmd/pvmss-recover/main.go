// Command pvmss-recover migrates v0.3 admin settings to a v0.4 SQLite database.
// Without Proxmox credentials it reports and skips storage mappings.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"pvmss/server/internal/recovery"

	_ "modernc.org/sqlite" // pure-Go SQLite driver
)

func main() {
	os.Exit(run())
}

func run() int {
	var (
		legacyPath    = flag.String("legacy-db", "", "path to the legacy v0.3 SQLite file (read-only)")
		v04Path       = flag.String("v0.4-db", "", "path to the v0.4 SQLite file (must be already migrated)")
		clusterName   = flag.String("cluster-name", "", "name for the clusters row and every migrated row [a-z0-9-]+")
		proxmoxURL    = flag.String("proxmox-url", "", "override PROXMOX_URL")
		proxmoxToken  = flag.String("proxmox-token-id", "", "override PROXMOX_API_TOKEN_NAME")
		proxmoxSecret = flag.String("proxmox-token-secret", "", "override PROXMOX_API_TOKEN_VALUE")
		sessionSecret = flag.String("session-secret", "", "override SESSION_SECRET (used for token encryption)")
		dryRun        = flag.Bool("dry-run", false, "perform every read and mapping, print the summary, write nothing")
	)

	flag.Parse()

	if *legacyPath == "" || *v04Path == "" || *clusterName == "" {
		fmt.Fprintln(os.Stderr, "pvmss-recover: --legacy-db, --v0.4-db, and --cluster-name are required")
		flag.Usage()

		return 1
	}

	if err := recovery.ValidateClusterName(*clusterName); err != nil {
		fmt.Fprintf(os.Stderr, "pvmss-recover: %v\n", err)
		return 2
	}

	legacyDB, err := openSQLite(*legacyPath, true)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pvmss-recover: cannot open legacy db: %v\n", err)
		return 1
	}
	defer func() { _ = legacyDB.Close() }()

	v04DB, err := openSQLite(*v04Path, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pvmss-recover: cannot open v0.4 db: %v\n", err)
		return 1
	}
	defer func() { _ = v04DB.Close() }()

	creds := recovery.ProxmoxCreds{
		URL:         *proxmoxURL,
		TokenID:     *proxmoxToken,
		TokenSecret: *proxmoxSecret,
	}

	secret := *sessionSecret
	if secret == "" {
		secret = os.Getenv("SESSION_SECRET")
	}

	opts := recovery.RunOptions{
		ClusterName:   *clusterName,
		ProxmoxCreds:  creds,
		SessionSecret: secret,
		DryRun:        *dryRun,
	}

	sum, err := recovery.Run(context.Background(), legacyDB, v04DB, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pvmss-recover: %v\n", err)
		return 1
	}

	fmt.Print(recovery.RenderSummary(sum, *legacyPath, *v04Path, *clusterName))

	return 0
}

// openSQLite opens a SQLite database file. When readOnly is true, the
// connection is opened in read-only mode - the recovery tool never writes
// to the legacy database.
func openSQLite(path string, readOnly bool) (*sql.DB, error) {
	if path == "" {
		return nil, errors.New("empty database path")
	}

	dsn := "file:" + path
	if readOnly {
		dsn += "?mode=ro"
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}

	if err := db.PingContext(context.Background()); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping %q: %w", path, err)
	}

	return db, nil
}
