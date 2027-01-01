//nolint:goconst // env var names are repeated across table-driven config test cases
package config_test

import (
	"pvmss/server/internal/config"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	envPort          = "PVMSS_PORT"
	envDBPath        = "PVMSS_DB_PATH"
	envLogLevel      = "LOG_LEVEL"
	envLogFormat     = "LOG_FORMAT"
	envLogOutput     = "LOG_OUTPUT"
	envClusterSource = "PVMSS_CLUSTER_SOURCE"
	testDBPath       = "./tmp/pvmss.db"
	testMemoryDB     = ":memory:"
	testHost         = "127.0.0.1"
	testLogLevel     = "info"
	testLogFormat    = "json"
	testLogOutput    = "stdout"
	testCluster      = "proxmox"
)

//nolint:funlen,paralleltest // comprehensive table-driven test; uses t.Setenv which is incompatible with t.Parallel
func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
		want    config.Configuration
	}{
		{
			name: "valid config",
			env: map[string]string{
				envPort:          "50001",
				envDBPath:        testDBPath,
				envLogLevel:      testLogLevel,
				envLogFormat:     testLogFormat,
				envLogOutput:     testLogOutput,
				envClusterSource: testCluster,
			},
			want: config.Configuration{
				Host:                              testHost,
				Port:                              50001,
				DBPath:                            testDBPath,
				LogLevel:                          testLogLevel,
				LogFormat:                         testLogFormat,
				LogOutput:                         testLogOutput,
				InventoryRefreshInterval:          30 * time.Second,
				InventoryManualRefreshMinInterval: 5 * time.Second,
				InventoryRefreshTimeout:           25 * time.Second,
				MaxListPageSize:                   100,
				MaxLocalAdmins:                    5,
				TrustedProxyHops:                  0,
			},
		},
		{
			name: "explicit host",
			env: map[string]string{
				"PVMSS_HOST":     "0.0.0.0",
				envPort:          "50001",
				envDBPath:        testDBPath,
				envLogLevel:      testLogLevel,
				envLogFormat:     testLogFormat,
				envLogOutput:     testLogOutput,
				envClusterSource: testCluster,
			},
			want: config.Configuration{
				Host:                              "0.0.0.0",
				Port:                              50001,
				DBPath:                            testDBPath,
				LogLevel:                          testLogLevel,
				LogFormat:                         testLogFormat,
				LogOutput:                         testLogOutput,
				InventoryRefreshInterval:          30 * time.Second,
				InventoryManualRefreshMinInterval: 5 * time.Second,
				InventoryRefreshTimeout:           25 * time.Second,
				MaxListPageSize:                   100,
				MaxLocalAdmins:                    5,
				TrustedProxyHops:                  0,
			},
		},
		{
			name: "missing db path",
			env: map[string]string{
				envPort:      "50001",
				envLogLevel:  testLogLevel,
				envLogFormat: testLogFormat,
				envLogOutput: testLogOutput,
			},
			wantErr: "PVMSS_DB_PATH is required",
		},
		{
			name: "port not a number",
			env: map[string]string{
				envPort:      "abc",
				envDBPath:    testDBPath,
				envLogLevel:  testLogLevel,
				envLogFormat: testLogFormat,
				envLogOutput: testLogOutput,
			},
			wantErr: "PVMSS_PORT must be an integer",
		},
		{
			name: "port too low",
			env: map[string]string{
				envPort:      "0",
				envDBPath:    testDBPath,
				envLogLevel:  testLogLevel,
				envLogFormat: testLogFormat,
				envLogOutput: testLogOutput,
			},
			wantErr: "PVMSS_PORT must be between 1 and 65535",
		},
		{
			name: "port too high",
			env: map[string]string{
				envPort:      "65536",
				envDBPath:    testDBPath,
				envLogLevel:  testLogLevel,
				envLogFormat: testLogFormat,
				envLogOutput: testLogOutput,
			},
			wantErr: "PVMSS_PORT must be between 1 and 65535",
		},
		{
			name: "invalid log level",
			env: map[string]string{
				envPort:      "50001",
				envDBPath:    testDBPath,
				envLogLevel:  "verbose",
				envLogFormat: testLogFormat,
				envLogOutput: testLogOutput,
			},
			wantErr: "LOG_LEVEL must be one of",
		},
		{
			name: "invalid log format",
			env: map[string]string{
				envPort:      "50001",
				envDBPath:    testDBPath,
				envLogLevel:  testLogLevel,
				envLogFormat: "xml",
				envLogOutput: testLogOutput,
			},
			wantErr: "LOG_FORMAT must be one of",
		},
		{
			name: "explicit cluster source proxmox",
			env: map[string]string{ //nolint:gosec // test-only fake Proxmox credentials
				envPort:                   "50001",
				envDBPath:                 testDBPath,
				envLogLevel:               testLogLevel,
				envLogFormat:              testLogFormat,
				envLogOutput:              testLogOutput,
				envClusterSource:          "proxmox",
				"PROXMOX_URL":             "https://proxmox.example.com",
				"PROXMOX_API_TOKEN_NAME":  "root@pam!pvmss",
				"PROXMOX_API_TOKEN_VALUE": "token-value",
			},
			want: config.Configuration{ //nolint:gosec // test-only fake Proxmox credentials
				Host:                              testHost,
				Port:                              50001,
				DBPath:                            testDBPath,
				LogLevel:                          testLogLevel,
				LogFormat:                         testLogFormat,
				LogOutput:                         testLogOutput,
				ProxmoxURL:                        "https://proxmox.example.com",
				ProxmoxAPITokenName:               "root@pam!pvmss",
				ProxmoxAPITokenValue:              "token-value",
				InventoryRefreshInterval:          30 * time.Second,
				InventoryManualRefreshMinInterval: 5 * time.Second,
				InventoryRefreshTimeout:           25 * time.Second,
				MaxListPageSize:                   100,
				MaxLocalAdmins:                    5,
				TrustedProxyHops:                  0,
			},
		},
		{
			name: "cluster source proxmox without credentials boots into setup mode",
			env: map[string]string{
				envPort:          "50001",
				envDBPath:        testDBPath,
				envLogLevel:      testLogLevel,
				envLogFormat:     testLogFormat,
				envLogOutput:     testLogOutput,
				envClusterSource: "proxmox",
			},
			want: config.Configuration{
				Host:                              testHost,
				Port:                              50001,
				DBPath:                            testDBPath,
				LogLevel:                          testLogLevel,
				LogFormat:                         testLogFormat,
				LogOutput:                         testLogOutput,
				InventoryRefreshInterval:          30 * time.Second,
				InventoryManualRefreshMinInterval: 5 * time.Second,
				InventoryRefreshTimeout:           25 * time.Second,
				MaxListPageSize:                   100,
				MaxLocalAdmins:                    5,
				TrustedProxyHops:                  0,
			},
		},
		{
			name: "cluster source proxmox with url but missing token",
			env: map[string]string{
				envPort:          "50001",
				envDBPath:        testDBPath,
				envLogLevel:      testLogLevel,
				envLogFormat:     testLogFormat,
				envLogOutput:     testLogOutput,
				envClusterSource: "proxmox",
				"PROXMOX_URL":    "https://proxmox.example.com",
			},
			wantErr: "PROXMOX_API_TOKEN_NAME and PROXMOX_API_TOKEN_VALUE are required",
		},
		{
			name: "cluster source proxmox with token but missing url",
			env: map[string]string{ //nolint:gosec // test-only fake Proxmox credentials
				envPort:                   "50001",
				envDBPath:                 testDBPath,
				envLogLevel:               testLogLevel,
				envLogFormat:              testLogFormat,
				envLogOutput:              testLogOutput,
				envClusterSource:          "proxmox",
				"PROXMOX_API_TOKEN_NAME":  "root@pam!pvmss",
				"PROXMOX_API_TOKEN_VALUE": "token-value",
			},
			wantErr: "PROXMOX_URL is required",
		},
		{
			name: "missing cluster source",
			env: map[string]string{
				envPort:      "50001",
				envDBPath:    testDBPath,
				envLogLevel:  testLogLevel,
				envLogFormat: testLogFormat,
				envLogOutput: testLogOutput,
			},
			want: config.Configuration{
				Host:                              testHost,
				Port:                              50001,
				DBPath:                            testDBPath,
				LogLevel:                          testLogLevel,
				LogFormat:                         testLogFormat,
				LogOutput:                         testLogOutput,
				InventoryRefreshInterval:          30 * time.Second,
				InventoryManualRefreshMinInterval: 5 * time.Second,
				InventoryRefreshTimeout:           25 * time.Second,
				MaxListPageSize:                   100,
				MaxLocalAdmins:                    5,
			},
		},
		{
			name: "removed built-in demo cluster",
			env: map[string]string{
				envPort:          "50001",
				envDBPath:        testDBPath,
				envLogLevel:      testLogLevel,
				envLogFormat:     testLogFormat,
				envLogOutput:     testLogOutput,
				envClusterSource: "fake",
			},
			wantErr: "make demo",
		},
		{
			name: "explicit cluster source vmware",
			env: map[string]string{
				envPort:          "50001",
				envDBPath:        testDBPath,
				envLogLevel:      testLogLevel,
				envLogFormat:     testLogFormat,
				envLogOutput:     testLogOutput,
				envClusterSource: "vmware",
			},
			wantErr: "is no longer supported",
		},
		{
			name: "explicit inventory intervals",
			env: map[string]string{
				envPort:                            "50001",
				envDBPath:                          testDBPath,
				envLogLevel:                        testLogLevel,
				envLogFormat:                       testLogFormat,
				envLogOutput:                       testLogOutput,
				envClusterSource:                   testCluster,
				"PVMSS_INVENTORY_REFRESH_INTERVAL": "10s",
				"PVMSS_INVENTORY_MANUAL_REFRESH_MIN_INTERVAL": "2s",
			},
			want: config.Configuration{
				Host:                              testHost,
				Port:                              50001,
				DBPath:                            testDBPath,
				LogLevel:                          testLogLevel,
				LogFormat:                         testLogFormat,
				LogOutput:                         testLogOutput,
				InventoryRefreshInterval:          10 * time.Second,
				InventoryManualRefreshMinInterval: 2 * time.Second,
				InventoryRefreshTimeout:           25 * time.Second,
				MaxListPageSize:                   100,
				MaxLocalAdmins:                    5,
				TrustedProxyHops:                  0,
			},
		},
		{
			name: "invalid inventory refresh interval",
			env: map[string]string{
				envPort:                            "50001",
				envDBPath:                          testDBPath,
				envLogLevel:                        testLogLevel,
				envLogFormat:                       testLogFormat,
				envLogOutput:                       testLogOutput,
				envClusterSource:                   testCluster,
				"PVMSS_INVENTORY_REFRESH_INTERVAL": "not-a-duration",
			},
			wantErr: "PVMSS_INVENTORY_REFRESH_INTERVAL must be a duration",
		},
		{
			name: "non-positive inventory refresh interval",
			env: map[string]string{
				envPort:                            "50001",
				envDBPath:                          testDBPath,
				envLogLevel:                        testLogLevel,
				envLogFormat:                       testLogFormat,
				envLogOutput:                       testLogOutput,
				envClusterSource:                   testCluster,
				"PVMSS_INVENTORY_REFRESH_INTERVAL": "0s",
			},
			wantErr: "PVMSS_INVENTORY_REFRESH_INTERVAL must be a positive duration",
		},
		{
			name: "non-positive manual refresh min interval",
			env: map[string]string{
				envPort:          "50001",
				envDBPath:        testDBPath,
				envLogLevel:      testLogLevel,
				envLogFormat:     testLogFormat,
				envLogOutput:     testLogOutput,
				envClusterSource: testCluster,
				"PVMSS_INVENTORY_MANUAL_REFRESH_MIN_INTERVAL": "-1s",
			},
			wantErr: "PVMSS_INVENTORY_MANUAL_REFRESH_MIN_INTERVAL must be a positive duration",
		},
		{
			name: "explicit inventory refresh timeout",
			env: map[string]string{
				envPort:                           "50001",
				envDBPath:                         testDBPath,
				envLogLevel:                       testLogLevel,
				envLogFormat:                      testLogFormat,
				envLogOutput:                      testLogOutput,
				envClusterSource:                  testCluster,
				"PVMSS_INVENTORY_REFRESH_TIMEOUT": "45s",
			},
			want: config.Configuration{
				Host:                              testHost,
				Port:                              50001,
				DBPath:                            testDBPath,
				LogLevel:                          testLogLevel,
				LogFormat:                         testLogFormat,
				LogOutput:                         testLogOutput,
				InventoryRefreshInterval:          30 * time.Second,
				InventoryManualRefreshMinInterval: 5 * time.Second,
				InventoryRefreshTimeout:           45 * time.Second,
				MaxListPageSize:                   100,
				MaxLocalAdmins:                    5,
				TrustedProxyHops:                  0,
			},
		},
		{
			name: "invalid inventory refresh timeout",
			env: map[string]string{
				envPort:                           "50001",
				envDBPath:                         testDBPath,
				envLogLevel:                       testLogLevel,
				envLogFormat:                      testLogFormat,
				envLogOutput:                      testLogOutput,
				envClusterSource:                  testCluster,
				"PVMSS_INVENTORY_REFRESH_TIMEOUT": "not-a-duration",
			},
			wantErr: "PVMSS_INVENTORY_REFRESH_TIMEOUT must be a duration",
		},
		{
			name: "non-positive inventory refresh timeout",
			env: map[string]string{
				envPort:                           "50001",
				envDBPath:                         testDBPath,
				envLogLevel:                       testLogLevel,
				envLogFormat:                      testLogFormat,
				envLogOutput:                      testLogOutput,
				envClusterSource:                  testCluster,
				"PVMSS_INVENTORY_REFRESH_TIMEOUT": "0s",
			},
			wantErr: "PVMSS_INVENTORY_REFRESH_TIMEOUT must be a positive duration",
		},
		{
			name: "explicit trusted proxy hops",
			env: map[string]string{
				envPort:                    "50001",
				envDBPath:                  testDBPath,
				envLogLevel:                testLogLevel,
				envLogFormat:               testLogFormat,
				envLogOutput:               testLogOutput,
				envClusterSource:           testCluster,
				"PVMSS_TRUSTED_PROXY_HOPS": "2",
			},
			want: config.Configuration{
				Host:                              testHost,
				Port:                              50001,
				DBPath:                            testDBPath,
				LogLevel:                          testLogLevel,
				LogFormat:                         testLogFormat,
				LogOutput:                         testLogOutput,
				InventoryRefreshInterval:          30 * time.Second,
				InventoryManualRefreshMinInterval: 5 * time.Second,
				InventoryRefreshTimeout:           25 * time.Second,
				MaxListPageSize:                   100,
				MaxLocalAdmins:                    5,
				TrustedProxyHops:                  2,
			},
		},
		{
			name: "explicit rate limit max",
			env: map[string]string{
				envPort:                      "50001",
				envDBPath:                    testDBPath,
				envLogLevel:                  testLogLevel,
				envLogFormat:                 testLogFormat,
				envLogOutput:                 testLogOutput,
				envClusterSource:             testCluster,
				"PVMSS_RATE_LIMIT_MAX":       "500",
				"PVMSS_MAINTENANCE_DISABLED": "true",
			},
			want: config.Configuration{
				Host:                              testHost,
				Port:                              50001,
				DBPath:                            testDBPath,
				LogLevel:                          testLogLevel,
				LogFormat:                         testLogFormat,
				LogOutput:                         testLogOutput,
				InventoryRefreshInterval:          30 * time.Second,
				InventoryManualRefreshMinInterval: 5 * time.Second,
				InventoryRefreshTimeout:           25 * time.Second,
				MaxListPageSize:                   100,
				MaxLocalAdmins:                    5,
				TrustedProxyHops:                  0,
				RateLimitMax:                      500,
				MaintenanceDisabled:               true,
			},
		},
		{
			name: "negative rate limit max rejected",
			env: map[string]string{
				envPort:                "50001",
				envDBPath:              testDBPath,
				envLogLevel:            testLogLevel,
				envLogFormat:           testLogFormat,
				envLogOutput:           testLogOutput,
				envClusterSource:       testCluster,
				"PVMSS_RATE_LIMIT_MAX": "-1",
			},
			wantErr: "PVMSS_RATE_LIMIT_MAX must be >= 0",
		},
		{
			name: "trusted proxy hops zero disables xff",
			env: map[string]string{
				envPort:                    "50001",
				envDBPath:                  testDBPath,
				envLogLevel:                testLogLevel,
				envLogFormat:               testLogFormat,
				envLogOutput:               testLogOutput,
				envClusterSource:           testCluster,
				"PVMSS_TRUSTED_PROXY_HOPS": "0",
			},
			want: config.Configuration{
				Host:                              testHost,
				Port:                              50001,
				DBPath:                            testDBPath,
				LogLevel:                          testLogLevel,
				LogFormat:                         testLogFormat,
				LogOutput:                         testLogOutput,
				InventoryRefreshInterval:          30 * time.Second,
				InventoryManualRefreshMinInterval: 5 * time.Second,
				InventoryRefreshTimeout:           25 * time.Second,
				MaxListPageSize:                   100,
				MaxLocalAdmins:                    5,
				TrustedProxyHops:                  0,
			},
		},
		{
			name: "negative trusted proxy hops rejected",
			env: map[string]string{
				envPort:                    "50001",
				envDBPath:                  testDBPath,
				envLogLevel:                testLogLevel,
				envLogFormat:               testLogFormat,
				envLogOutput:               testLogOutput,
				envClusterSource:           testCluster,
				"PVMSS_TRUSTED_PROXY_HOPS": "-1",
			},
			wantErr: "PVMSS_TRUSTED_PROXY_HOPS must be >= 0",
		},
		{
			name: "non-integer trusted proxy hops rejected",
			env: map[string]string{
				envPort:                    "50001",
				envDBPath:                  testDBPath,
				envLogLevel:                testLogLevel,
				envLogFormat:               testLogFormat,
				envLogOutput:               testLogOutput,
				envClusterSource:           testCluster,
				"PVMSS_TRUSTED_PROXY_HOPS": "abc",
			},
			wantErr: "PVMSS_TRUSTED_PROXY_HOPS must be an integer",
		},
	}

	//nolint:paralleltest // uses t.Setenv via runLoadCase, incompatible with t.Parallel
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runLoadCase(t, tt.env, tt.want, tt.wantErr)
		})
	}
}

// runLoadCase sets up the environment for a single TestLoad case, calls
// config.Load, and asserts the expected error or configuration. Extracted
// from TestLoad to keep its Cognitive Complexity under the SonarQube go:S3776
// threshold.
func runLoadCase(t *testing.T, env map[string]string, want config.Configuration, wantErr string) {
	t.Helper()

	t.Setenv(envPort, env[envPort])
	t.Setenv(envDBPath, env[envDBPath])
	t.Setenv(envLogLevel, env[envLogLevel])
	t.Setenv(envLogFormat, env[envLogFormat])
	t.Setenv(envLogOutput, env[envLogOutput])
	t.Setenv("PVMSS_HOST", env["PVMSS_HOST"])
	t.Setenv("PVMSS_WEB_DIR", env["PVMSS_WEB_DIR"])
	t.Setenv(envClusterSource, env[envClusterSource])
	t.Setenv("PVMSS_INVENTORY_REFRESH_INTERVAL", env["PVMSS_INVENTORY_REFRESH_INTERVAL"])
	t.Setenv("PVMSS_INVENTORY_MANUAL_REFRESH_MIN_INTERVAL", env["PVMSS_INVENTORY_MANUAL_REFRESH_MIN_INTERVAL"])
	t.Setenv("PVMSS_INVENTORY_REFRESH_TIMEOUT", env["PVMSS_INVENTORY_REFRESH_TIMEOUT"])
	t.Setenv("PVMSS_TRUSTED_PROXY_HOPS", env["PVMSS_TRUSTED_PROXY_HOPS"])
	t.Setenv("PVMSS_RATE_LIMIT_MAX", env["PVMSS_RATE_LIMIT_MAX"])
	t.Setenv("PVMSS_MAINTENANCE_DISABLED", env["PVMSS_MAINTENANCE_DISABLED"])
	t.Setenv("PROXMOX_URL", env["PROXMOX_URL"])
	t.Setenv("PROXMOX_API_TOKEN_NAME", env["PROXMOX_API_TOKEN_NAME"])
	t.Setenv("PROXMOX_API_TOKEN_VALUE", env["PROXMOX_API_TOKEN_VALUE"])
	t.Setenv("PVMSS_SSH_KEY_FILE", env["PVMSS_SSH_KEY_FILE"])
	t.Setenv("PVMSS_SSH_USER", env["PVMSS_SSH_USER"])
	t.Setenv("PVMSS_SSH_PORT", env["PVMSS_SSH_PORT"])
	t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))

	want.SessionSecret = strings.Repeat("s", 32)
	want.CookieSecure = true

	got, err := config.Load()
	if wantErr != "" {
		if err == nil {
			t.Fatalf("expected error containing %q, got nil", wantErr)
		}

		if !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("expected error containing %q, got %q", wantErr, err.Error())
		}

		return
	}

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("config mismatch: got %+v, want %+v", got, want)
	}
}

// TestLoad_DeprecatedSSHEnv checks that the retired PVMSS_SSH_KEY_FILE /
// PVMSS_SSH_USER / PVMSS_SSH_PORT variables are recorded (so startup can warn) without
// affecting the rest of the configuration.
func TestLoad_DeprecatedSSHEnv(t *testing.T) {
	tests := []struct {
		name string
		key  string
		user string
		port string
		want []string
	}{
		{name: "none set", want: nil},
		{name: "user only", user: "pvmss", want: []string{"PVMSS_SSH_USER"}},
		{name: "all set", key: "/k", user: "pvmss", port: "2222", want: []string{"PVMSS_SSH_KEY_FILE", "PVMSS_SSH_USER", "PVMSS_SSH_PORT"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(envPort, "50001")
			t.Setenv(envDBPath, testDBPath)
			t.Setenv(envLogLevel, testLogLevel)
			t.Setenv(envLogFormat, testLogFormat)
			t.Setenv(envLogOutput, testLogOutput)
			t.Setenv(envClusterSource, testCluster)
			t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))
			t.Setenv("PVMSS_SSH_KEY_FILE", tt.key)
			t.Setenv("PVMSS_SSH_USER", tt.user)
			t.Setenv("PVMSS_SSH_PORT", tt.port)

			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("config.Load: %v", err)
			}

			if !reflect.DeepEqual(cfg.DeprecatedSSHEnv, tt.want) {
				t.Fatalf("DeprecatedSSHEnv = %v, want %v", cfg.DeprecatedSSHEnv, tt.want)
			}
		})
	}
}

// The SESSION_SECRET shipped in the examples (README, compose, Helm values)
// is public: it keys session hashes and the cluster-token encryption, so
// startup must refuse it.
func TestLoad_RejectsExampleSessionSecret(t *testing.T) {
	t.Setenv(envPort, "50001")
	t.Setenv(envDBPath, testDBPath)
	t.Setenv(envLogLevel, testLogLevel)
	t.Setenv(envLogFormat, testLogFormat)
	t.Setenv(envLogOutput, testLogOutput)
	t.Setenv(envClusterSource, testCluster)
	t.Setenv("SESSION_SECRET", "changeMeWithSomethingElseUniqueMinimum32Chars")

	_, err := config.Load()
	if err == nil || !strings.Contains(err.Error(), "SESSION_SECRET is the example value") {
		t.Fatalf("err = %v, want the example-secret rejection", err)
	}
}

// SESSION_SECRET and the database path (preset in the image) are all a
// deployment has to provide.
func TestLoad_MinimalEnvironment(t *testing.T) {
	for _, key := range []string{envPort, envLogLevel, envLogFormat, envLogOutput, envClusterSource} {
		t.Setenv(key, "")
	}

	t.Setenv(envDBPath, testDBPath)
	t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	if cfg.Port != 50000 || cfg.LogLevel != testLogLevel || cfg.LogFormat != testLogFormat || cfg.LogOutput != testLogOutput {
		t.Fatalf("defaults = %d %q %q %q, want 50000 info json stdout", cfg.Port, cfg.LogLevel, cfg.LogFormat, cfg.LogOutput)
	}
}

// The examples ship an empty SESSION_SECRET: the error must say what to do.
func TestLoad_EmptySessionSecretExplainsHowToGenerateOne(t *testing.T) {
	t.Setenv(envDBPath, testDBPath)
	t.Setenv("SESSION_SECRET", "")

	_, err := config.Load()
	if err == nil || !strings.Contains(err.Error(), "openssl rand -hex 32") {
		t.Fatalf("err = %v, want a hint to generate the secret", err)
	}
}
