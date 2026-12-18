package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestGetPanelVersion(t *testing.T) {
	orig := buildCommit
	t.Cleanup(func() { buildCommit = orig })

	buildCommit = ""
	if got := GetPanelVersion(); got != GetBaseVersion() {
		t.Fatalf("stable build: GetPanelVersion = %q, want %q", got, GetBaseVersion())
	}

	buildCommit = "1d1128cf"
	if got := GetPanelVersion(); got != "dev+1d1128cf" {
		t.Fatalf("dev build: GetPanelVersion = %q, want %q", got, "dev+1d1128cf")
	}

	buildCommit = "1d1128cf945c4615efa05cf41ba7fa766e2ee428"
	if got := GetPanelVersion(); got != "dev+1d1128cf" {
		t.Fatalf("dev build (full sha): GetPanelVersion = %q, want %q", got, "dev+1d1128cf")
	}
}

func TestFirehawkDefaults(t *testing.T) {
	for _, key := range []string{
		"FIREHAWK_APP_FOLDER",
		"FIREHAWK_CONFIG_FOLDER",
		"FIREHAWK_RUNTIME_FOLDER",
		"FIREHAWK_DB_FOLDER",
		"FIREHAWK_NODE_TOKEN_KEY_FILE",
		"FIREHAWK_IDENTITY_FILE",
		"FIREHAWK_LOG_FOLDER",
	} {
		original, existed := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(key, original)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}

	if got := GetName(); got != "firehawk-vpn" {
		t.Errorf("GetName() = %q, want firehawk-vpn", got)
	}
	if got := GetProductName(); got != "Firehawk VPN" {
		t.Errorf("GetProductName() = %q, want Firehawk VPN", got)
	}
	if got := GetProductVersion(); got != "2.0.0-dev" {
		t.Errorf("GetProductVersion() = %q, want 2.0.0-dev", got)
	}
	if got := GetFoundationVersion(); got != "3.12.0" {
		t.Errorf("GetFoundationVersion() = %q, want 3.12.0", got)
	}
	if got := GetFoundationCommit(); got != "3aea3db9" {
		t.Errorf("GetFoundationCommit() = %q, want 3aea3db9", got)
	}
	if got := GetNodeTokenKeyEnv(); got != "FIREHAWK_NODE_TOKEN_KEY" {
		t.Errorf("GetNodeTokenKeyEnv() = %q, want FIREHAWK_NODE_TOKEN_KEY", got)
	}
	if got := GetLogFolder(); got != filepath.Join(os.TempDir(), "firehawk-vpn-test-log") {
		t.Errorf("GetLogFolder() under test = %q, want %q", got, filepath.Join(os.TempDir(), "firehawk-vpn-test-log"))
	}
	t.Setenv("FIREHAWK_LOG_FOLDER", "/tmp/fh-custom-log")
	if got := GetLogFolder(); got != "/tmp/fh-custom-log" {
		t.Errorf("GetLogFolder() override = %q, want /tmp/fh-custom-log", got)
	}

	if runtime.GOOS != "linux" {
		return
	}
	if got := GetAppFolder(); got != "/opt/firehawk-vpn" {
		t.Errorf("GetAppFolder() = %q, want /opt/firehawk-vpn", got)
	}
	if got := GetConfigFolder(); got != "/etc/firehawk-vpn" {
		t.Errorf("GetConfigFolder() = %q, want /etc/firehawk-vpn", got)
	}
	if got := GetRuntimeFolder(); got != "/run/firehawk-vpn" {
		t.Errorf("GetRuntimeFolder() = %q, want /run/firehawk-vpn", got)
	}
	if got := GetDBFolderPath(); got != "/var/lib/firehawk-vpn" {
		t.Errorf("GetDBFolderPath() = %q, want /var/lib/firehawk-vpn", got)
	}
	if got := GetDBPath(); got != "/var/lib/firehawk-vpn/firehawk.db" {
		t.Errorf("GetDBPath() = %q, want /var/lib/firehawk-vpn/firehawk.db", got)
	}
	if got := GetNodeTokenKeyFile(); got != "/etc/firehawk-vpn/node_token_key.json" {
		t.Errorf("GetNodeTokenKeyFile() = %q, want /etc/firehawk-vpn/node_token_key.json", got)
	}
	if got := GetIdentityFilePath(); got != "/etc/firehawk-vpn/identity.json" {
		t.Errorf("GetIdentityFilePath() = %q, want /etc/firehawk-vpn/identity.json", got)
	}
	wantEnvFiles := []string{"/etc/firehawk-vpn/firehawk-vpn.env", "/etc/default/firehawk-vpn"}
	if got := GetEnvFilePaths(); !slices.Equal(got, wantEnvFiles) {
		t.Errorf("GetEnvFilePaths() = %v, want %v", got, wantEnvFiles)
	}
}

func TestGetPortOverride(t *testing.T) {
	tests := []struct {
		name       string
		value      string
		set        bool
		wantPort   int
		configured bool
		wantErr    bool
	}{
		{name: "unset"},
		{name: "empty", value: "", set: true},
		{name: "whitespace", value: "   ", set: true},
		{name: "minimum", value: "1", set: true, wantPort: 1, configured: true},
		{name: "default panel port", value: "2053", set: true, wantPort: 2053, configured: true},
		{name: "surrounding whitespace", value: " 8080 ", set: true, wantPort: 8080, configured: true},
		{name: "maximum", value: "65535", set: true, wantPort: 65535, configured: true},
		{name: "zero", value: "0", set: true, configured: true, wantErr: true},
		{name: "above maximum", value: "65536", set: true, configured: true, wantErr: true},
		{name: "negative", value: "-1", set: true, configured: true, wantErr: true},
		{name: "non-numeric", value: "abc", set: true, configured: true, wantErr: true},
		{name: "decimal", value: "8080.0", set: true, configured: true, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.set {
				t.Setenv("FIREHAWK_PORT", tt.value)
			} else {
				original, existed := os.LookupEnv("FIREHAWK_PORT")
				if err := os.Unsetenv("FIREHAWK_PORT"); err != nil {
					t.Fatalf("unset FIREHAWK_PORT: %v", err)
				}
				t.Cleanup(func() {
					if existed {
						_ = os.Setenv("FIREHAWK_PORT", original)
					} else {
						_ = os.Unsetenv("FIREHAWK_PORT")
					}
				})
			}

			port, configured, err := GetPortOverride()
			if port != tt.wantPort {
				t.Errorf("port = %d, want %d", port, tt.wantPort)
			}
			if configured != tt.configured {
				t.Errorf("configured = %t, want %t", configured, tt.configured)
			}
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, wantErr %t", err, tt.wantErr)
			}
		})
	}
}
