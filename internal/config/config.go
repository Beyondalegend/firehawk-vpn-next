// Package config provides configuration management utilities for the Firehawk VPN panel,
// including version information, logging levels, database paths, and environment variable handling.
package config

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

//go:embed version
var version string

//go:embed product_version
var productVersion string

//go:embed foundation_commit
var foundationCommit string

//go:embed name
var name string

// buildCommit and buildDate are injected at build time via `-ldflags -X` for
// CI per-commit (dev channel) builds; see .github/workflows/release.yml. They
// stay empty for a plain `go build` and for stable tagged releases, which is how
// IsDevBuild tells a rolling dev build apart from a stable/local one.
var (
	buildCommit string
	buildDate   string
)

// LogLevel represents the logging level for the application.
type LogLevel string

// Logging level constants
const (
	Debug   LogLevel = "debug"
	Info    LogLevel = "info"
	Notice  LogLevel = "notice"
	Warning LogLevel = "warning"
	Error   LogLevel = "error"
)

// GetBaseVersion returns the raw embedded release version of the Firehawk VPN panel
// (e.g. "3.12.0"). This is the panel's own version, not the Xray version. For the
// version a panel advertises/displays (which adds a "dev+<sha>" label on dev
// builds), use GetPanelVersion.
func GetBaseVersion() string {
	return strings.TrimSpace(version)
}

// GetName returns the name of the Firehawk VPN application.
func GetName() string {
	return strings.TrimSpace(name)
}

// GetProductName returns the customer-facing product brand name.
func GetProductName() string {
	return "Firehawk VPN"
}

// GetProductVersion returns the Firehawk VPN product release version (e.g. "2.0.0-dev").
func GetProductVersion() string {
	return strings.TrimSpace(productVersion)
}

// GetFoundationVersion returns the upstream 3x-ui core foundation version (e.g. "3.12.0").
func GetFoundationVersion() string {
	return GetBaseVersion()
}

// GetFoundationCommit returns the upstream 3x-ui core commit hash prefix (e.g. "3aea3db9").
func GetFoundationCommit() string {
	return strings.TrimSpace(foundationCommit)
}

// GetBuildCommit returns the short git commit this binary was built from, or an
// empty string for a plain/local build or a stable tagged release.
func GetBuildCommit() string {
	return strings.TrimSpace(buildCommit)
}

// GetBuildDate returns the UTC build timestamp injected at build time, or empty.
func GetBuildDate() string {
	return strings.TrimSpace(buildDate)
}

// IsDevBuild reports whether this binary is a CI per-commit (dev channel) build,
// detected by the injected commit. Stable releases and local builds return false.
func IsDevBuild() bool {
	return GetBuildCommit() != ""
}

// GetPanelVersion returns the version a panel advertises to a managing master
// node and displays in the UI: the plain version for stable builds, or
// "dev+<short commit>" for dev builds. The dev form mirrors the master's
// getPanelUpdateInfo latestVersion so a node on the current dev commit compares
// as up to date instead of always showing "update available".
func GetPanelVersion() string {
	if !IsDevBuild() {
		return GetBaseVersion()
	}
	commit := GetBuildCommit()
	if len(commit) > 8 {
		commit = commit[:8]
	}
	return "dev+" + commit
}

// GetLogLevel returns the current logging level based on environment variables or defaults to Info.
func GetLogLevel() LogLevel {
	if IsDebug() {
		return Debug
	}
	logLevel := os.Getenv("FIREHAWK_LOG_LEVEL")
	if logLevel == "" {
		return Info
	}
	return LogLevel(logLevel)
}

// IsDebug returns true if debug mode is enabled via the FIREHAWK_DEBUG environment variable.
func IsDebug() bool {
	return os.Getenv("FIREHAWK_DEBUG") == "true"
}

// IsSkipHSTS returns true if skipping HSTS mode is enabled via the FIREHAWK_SKIP_HSTS environment variable.
func IsSkipHSTS() bool {
	return os.Getenv("FIREHAWK_SKIP_HSTS") == "true"
}

func GetPortOverride() (port int, configured bool, err error) {
	value, ok := os.LookupEnv("FIREHAWK_PORT")
	if !ok || strings.TrimSpace(value) == "" {
		return 0, false, nil
	}

	port, err = strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, true, fmt.Errorf("parse FIREHAWK_PORT: %w", err)
	}
	if port < 1 || port > 65535 {
		return 0, true, fmt.Errorf("FIREHAWK_PORT must be between 1 and 65535")
	}

	return port, true, nil
}

// GetAppFolder returns the application installation directory, defaulting to /opt/firehawk-vpn on Linux.
func GetAppFolder() string {
	if p := strings.TrimSpace(os.Getenv("FIREHAWK_APP_FOLDER")); p != "" {
		return p
	}
	if runtime.GOOS == "windows" {
		return getBaseDir()
	}
	return "/opt/firehawk-vpn"
}

// GetConfigFolder returns the configuration directory, defaulting to /etc/firehawk-vpn on Linux.
func GetConfigFolder() string {
	if p := strings.TrimSpace(os.Getenv("FIREHAWK_CONFIG_FOLDER")); p != "" {
		return p
	}
	if runtime.GOOS == "windows" {
		return getBaseDir()
	}
	return "/etc/firehawk-vpn"
}

// GetRuntimeFolder returns the runtime state directory, defaulting to /run/firehawk-vpn on Linux.
func GetRuntimeFolder() string {
	if p := strings.TrimSpace(os.Getenv("FIREHAWK_RUNTIME_FOLDER")); p != "" {
		return p
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(os.TempDir(), "firehawk-vpn-run")
	}
	return "/run/firehawk-vpn"
}

// GetIdentityFilePath returns the product identity marker file path.
func GetIdentityFilePath() string {
	if p := strings.TrimSpace(os.Getenv("FIREHAWK_IDENTITY_FILE")); p != "" {
		return p
	}
	return filepath.Join(GetConfigFolder(), "identity.json")
}

// GetBinFolderPath returns the path to the binary folder, defaulting to "bin" if not set via FIREHAWK_BIN_FOLDER.
func GetBinFolderPath() string {
	binFolderPath := os.Getenv("FIREHAWK_BIN_FOLDER")
	if binFolderPath == "" {
		binFolderPath = "bin"
	}
	return binFolderPath
}

func getBaseDir() string {
	exePath, err := os.Executable()
	if err != nil {
		return "."
	}
	exeDir := filepath.Dir(exePath)
	exeDirLower := strings.ToLower(filepath.ToSlash(exeDir))
	if strings.Contains(exeDirLower, "/appdata/local/temp/") || strings.Contains(exeDirLower, "/go-build") {
		wd, err := os.Getwd()
		if err != nil {
			return "."
		}
		return wd
	}
	return exeDir
}

// GetDBFolderPath returns the path to the database folder based on environment variables or platform defaults.
func GetDBFolderPath() string {
	dbFolderPath := os.Getenv("FIREHAWK_DB_FOLDER")
	if dbFolderPath != "" {
		return dbFolderPath
	}
	if runtime.GOOS == "windows" {
		return getBaseDir()
	}
	return "/var/lib/firehawk-vpn"
}

// GetDBPath returns the full path to the database file.
func GetDBPath() string {
	return filepath.Join(GetDBFolderPath(), "firehawk.db")
}

// GetUpdateStatusFilePath returns the path to the panel self-update status
// file update.sh writes on completion. It lives beside the database, outside
// FIREHAWK_MAIN_FOLDER, so it survives an update regardless of what happens to
// that folder.
func GetUpdateStatusFilePath() string {
	return filepath.Join(GetDBFolderPath(), "update-status.json")
}

// GetDBKind returns the configured database backend: "sqlite" (default) or "postgres".
func GetDBKind() string {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("FIREHAWK_DB_TYPE")))
	switch v {
	case "postgres", "postgresql", "pg":
		return "postgres"
	default:
		return "sqlite"
	}
}

// GetDBDSN returns the PostgreSQL DSN from FIREHAWK_DB_DSN. Empty for sqlite.
func GetDBDSN() string {
	return strings.TrimSpace(os.Getenv("FIREHAWK_DB_DSN"))
}

// GetNodeTokenEncryptionMode returns off, migration, or required. Explicit
// policy prevents a missing key from silently downgrading encrypted storage.
func GetNodeTokenEncryptionMode() string {
	return strings.TrimSpace(os.Getenv("NODE_TOKEN_ENCRYPTION"))
}

// GetNodeTokenKeyFile returns the mode-0600 keyring path, configurable through
// FIREHAWK_NODE_TOKEN_KEY_FILE.
func GetNodeTokenKeyFile() string {
	if p := strings.TrimSpace(os.Getenv("FIREHAWK_NODE_TOKEN_KEY_FILE")); p != "" {
		return p
	}
	return filepath.Join(GetConfigFolder(), "node_token_key.json")
}

// GetNodeTokenKeyEnv returns the name of the env var holding a single base64
// 32-byte node-token key (secondary to the key file). Empty value => unused.
func GetNodeTokenKeyEnv() string {
	return "FIREHAWK_NODE_TOKEN_KEY"
}

// GetEnvFilePaths returns the candidate service environment file paths (the file
// systemd loads via EnvironmentFile) across the supported distro families.
func GetEnvFilePaths() []string {
	if runtime.GOOS == "windows" {
		return nil
	}
	return []string{
		"/etc/firehawk-vpn/firehawk-vpn.env",
		"/etc/default/firehawk-vpn",
	}
}

// GetLogFolder returns the path to the log folder based on environment variables or platform defaults.
func GetLogFolder() string {
	logFolderPath := os.Getenv("FIREHAWK_LOG_FOLDER")
	if logFolderPath != "" {
		return logFolderPath
	}
	// Under `go test` the Windows default below is CWD-relative ("./log"), which
	// scatters a log/ directory through the source tree (one per tested package).
	// Redirect test runs to a shared temp folder so the source tree stays clean.
	if testing.Testing() {
		return filepath.Join(os.TempDir(), "firehawk-vpn-test-log")
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(".", "log")
	}
	return "/var/log/firehawk-vpn"
}

func init() {
	// Firehawk VPN Next intentionally does not auto-copy legacy /etc/x-ui databases.
	// Use an explicit, backed-up migration command when moving from a prior installation.
}
