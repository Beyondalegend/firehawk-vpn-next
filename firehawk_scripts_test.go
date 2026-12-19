package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func readFirehawkFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

// TestFirehawkScriptsSyntaxAndContracts replaces the retired upstream x-ui.sh
// script tests with checks against Firehawk's native install, update, CLI,
// systemd, nginx, and VPS acceptance artifacts.
//
// Note on Fail2ban: upstream x-ui.sh managed /etc/fail2ban/jail.d/3x-ipl.conf as
// root. Firehawk runs non-root (firehawk:firehawk, no CAP_DAC_OVERRIDE), so root
// Fail2ban orchestration is intentionally excluded from the unprivileged panel
// lifecycle pending a dedicated scoped root helper (see PRIVILEGE_MATRIX.md).
func TestFirehawkScriptsSyntaxAndContracts(t *testing.T) {
	scripts := []string{
		"install.sh",
		"update.sh",
		"deploy/firehawk-vpn-cli.sh",
		"deploy/vps-acceptance.sh",
		"DockerEntrypoint.sh",
	}

	if runtime.GOOS != "windows" {
		if bash, err := exec.LookPath("bash"); err == nil {
			for _, sc := range scripts {
				cmd := exec.Command(bash, "-n", sc)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("bash -n %s failed: %v\n%s", sc, err, string(out))
				}
			}
		}
	}

	// Ensure no active legacy x-ui / XUI_* runtime directives remain in Firehawk scripts.
	forbidden := []string{
		"MHSanaei/3x-ui",
		"XUI_MAIN_FOLDER",
		"XUI_DB_TYPE",
		"XUI_DB_DSN",
		"XUI_PANEL_PORT",
		"XUI_NONINTERACTIVE",
		"XUI_ENABLE_FAIL2BAN",
		"/usr/local/x-ui",
		"/etc/x-ui",
		"x-ui.service",
	}
	for _, sc := range scripts {
		content := readFirehawkFile(t, sc)
		for i, line := range strings.Split(content, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "#") {
				continue
			}
			for _, tok := range forbidden {
				if strings.Contains(line, tok) {
					t.Errorf("%s:%d contains forbidden legacy directive %q: %s", sc, i+1, tok, trimmed)
				}
			}
		}
	}

	// Installer contracts: non-root user, Firehawk paths, fail-closed signing, traversal & Xray checks.
	installSh := readFirehawkFile(t, "install.sh")
	for _, req := range []string{
		`APP_DIR="/opt/firehawk-vpn"`,
		`CONFIG_DIR="/etc/firehawk-vpn"`,
		`DATA_DIR="/var/lib/firehawk-vpn"`,
		`LOG_DIR="/var/log/firehawk-vpn"`,
		`RUN_DIR="/run/firehawk-vpn"`,
		`SERVICE_USER="firehawk"`,
		`NODE_TOKEN_ENCRYPTION=required`,
		`verify_tar_safe`,
		`--minisign-pubkey`,
		`Refusing remote install without cryptographic signature verification`,
		`SHA2-256=`,
		`Existing database detected`,
		`20-syscall-filter.conf`,
		`renewal-hooks/deploy/firehawk-vpn.sh`,
		`chmod 0640`,
	} {
		if !strings.Contains(installSh, req) {
			t.Errorf("install.sh missing required contract %q", req)
		}
	}

	// Updater contracts: flock, fail-closed signing, traversal check, post-stop backup, rollback, atomic status.
	updateSh := readFirehawkFile(t, "update.sh")
	for _, req := range []string{
		`flock -n 9`,
		`verify_tar_safe`,
		`Refusing remote update without cryptographic signature verification`,
		`PREV_BIN="${APP_DIR}/firehawk-vpn.prev"`,
		`rollback_if_needed`,
		`VERSION.json`,
		`firehawk-vpn-cli`,
		`Schema was NOT automatically downgraded`,
	} {
		if !strings.Contains(updateSh, req) {
			t.Errorf("update.sh missing required contract %q", req)
		}
	}

	// CLI contracts: AEAD .fhaead backup, legacy .enc rejection, integrity_check, data-preserving uninstall.
	cliSh := readFirehawkFile(t, "deploy/firehawk-vpn-cli.sh")
	for _, req := range []string{
		`backup-seal`,
		`backup-open`,
		`.fhaead`,
		`Legacy unauthenticated .enc CBC backups are deprecated`,
		`PRAGMA integrity_check;`,
		`verify_tar_safe`,
		`--purge-data`,
		`Data preserved in`,
		`cmd_repair()`,
		`cmd_rollback()`,
	} {
		if !strings.Contains(cliSh, req) {
			t.Errorf("deploy/firehawk-vpn-cli.sh missing required contract %q", req)
		}
	}

	// Systemd unit contracts: least privilege, no CAP_DAC_OVERRIDE, version-gated syscall filter.
	unit := readFirehawkFile(t, "deploy/systemd/firehawk-vpn.service")
	if strings.Contains(unit, "CAP_DAC_OVERRIDE") {
		for _, line := range strings.Split(unit, "\n") {
			if strings.Contains(line, "CAP_DAC_OVERRIDE") && !strings.HasPrefix(strings.TrimSpace(line), "#") {
				t.Errorf("firehawk-vpn.service must not grant CAP_DAC_OVERRIDE: %s", line)
			}
		}
	}
	for _, req := range []string{
		"User=firehawk",
		"Group=firehawk",
		"NoNewPrivileges=yes",
		"ProtectSystem=strict",
		"UMask=0077",
		"ExecStart=/opt/firehawk-vpn/firehawk-vpn run",
	} {
		if !strings.Contains(unit, req) {
			t.Errorf("firehawk-vpn.service missing required directive %q", req)
		}
	}
	if strings.Contains(unit, "SystemCallFilter=") {
		for _, line := range strings.Split(unit, "\n") {
			if strings.Contains(line, "SystemCallFilter=") && !strings.HasPrefix(strings.TrimSpace(line), "#") {
				t.Errorf("SystemCallFilter must live in version-gated drop-in 20-syscall-filter.conf.example, not base unit")
			}
		}
	}
	syscallDropIn := readFirehawkFile(t, "deploy/systemd/20-syscall-filter.conf.example")
	if !strings.Contains(syscallDropIn, "SystemCallFilter=@system-service") {
		t.Errorf("20-syscall-filter.conf.example missing SystemCallFilter=@system-service")
	}

	// Nginx template contracts: TLS 1.2+, WebSocket headers, security headers.
	nginx := readFirehawkFile(t, "deploy/nginx/firehawk-vpn.conf.template")
	for _, req := range []string{
		"ssl_protocols       TLSv1.2 TLSv1.3;",
		"proxy_set_header Upgrade $http_upgrade;",
		"Strict-Transport-Security",
		"X-Frame-Options",
		"X-Content-Type-Options",
	} {
		if !strings.Contains(nginx, req) {
			t.Errorf("firehawk-vpn.conf.template missing required directive %q", req)
		}
	}
}
