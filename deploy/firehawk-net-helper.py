#!/usr/bin/env python3
"""Scoped privileged SSL helper for Firehawk VPN Next.

Listens on /run/firehawk-vpn/net-helper.sock (mode 0660 root:firehawk).
Accepts ONLY fixed JSON verbs ("issue" with role in {panel,sub,reseller} and a
strictly validated domain or IP address). Never executes arbitrary commands.
"""

import ipaddress
import json
import os
import re
import socket
import subprocess
import sys

SOCK_PATH = "/run/firehawk-vpn/net-helper.sock"
CERT_DIR = "/etc/firehawk-vpn/certs"
ACME_BIN = "/root/.acme.sh/acme.sh"
ENV_FILE = "/etc/firehawk-vpn/firehawk-vpn.env"
PANEL_BIN = "/opt/firehawk-vpn/firehawk-vpn"
SERVICE_NAME = "firehawk-vpn.service"
SERVICE_USER = "firehawk"

DOMAIN_RE = re.compile(r"^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$")


def validate_host(raw: str):
    host = (raw or "").strip().lower().rstrip(".")
    if not host or len(host) > 253:
        return None, False
    try:
        ipaddress.ip_address(host)
        return host, True
    except ValueError:
        pass
    if DOMAIN_RE.match(host):
        return host, False
    return None, False


def issue_cert(role: str, raw_domain: str):
    if role not in ("panel", "sub", "reseller"):
        return {"ok": False, "error": "invalid role"}
    host, is_ip = validate_host(raw_domain)
    if not host:
        return {"ok": False, "error": "invalid domain or IP address"}
    if not os.path.isfile(ACME_BIN):
        return {"ok": False, "error": f"acme.sh not found at {ACME_BIN}"}

    os.makedirs(CERT_DIR, mode=0o750, exist_ok=True)
    cert_file = os.path.join(CERT_DIR, "fullchain.pem")
    key_file = os.path.join(CERT_DIR, "privkey.pem")
    reload_cmd = (
        f"chown root:{SERVICE_USER} {cert_file} {key_file} && "
        f"chmod 0644 {cert_file} && chmod 0640 {key_file} && "
        f"systemctl restart {SERVICE_NAME} || true"
    )

    subprocess.run([ACME_BIN, "--set-default-ca", "--server", "letsencrypt"], check=False, capture_output=True)
    issue_cmd = [ACME_BIN, "--issue", "-d", host, "--standalone", "--keylength", "ec-384"]
    if is_ip:
        issue_cmd.extend(["--certificate-profile", "shortlived", "--days", "6"])

    out_parts = []
    proc = subprocess.run(issue_cmd, capture_output=True, text=True, timeout=60)
    out_parts.append((proc.stdout or "") + (proc.stderr or ""))
    if proc.returncode not in (0, 2):
        return {"ok": False, "error": f"acme.sh issue failed (exit {proc.returncode})", "output": "\n".join(out_parts)}

    inst = subprocess.run(
        [
            ACME_BIN,
            "--install-cert",
            "-d", host,
            "--ecc",
            "--key-file", key_file,
            "--fullchain-file", cert_file,
            "--reloadcmd", reload_cmd,
        ],
        capture_output=True,
        text=True,
        timeout=30,
    )
    out_parts.append((inst.stdout or "") + (inst.stderr or ""))
    if inst.returncode != 0:
        return {"ok": False, "error": f"acme.sh install-cert failed (exit {inst.returncode})", "output": "\n".join(out_parts)}

    subprocess.run(["chown", f"root:{SERVICE_USER}", cert_file, key_file], check=False)
    os.chmod(cert_file, 0o644)
    os.chmod(key_file, 0o640)

    # Apply cert paths to the panel database as the non-root service user.
    subprocess.run(["systemctl", "stop", SERVICE_NAME], check=False)
    try:
        subprocess.run(
            ["sudo", "-u", SERVICE_USER, "bash", "-c",
             f"set -a; [ -f '{ENV_FILE}' ] && source '{ENV_FILE}'; set +a; '{PANEL_BIN}' setting -webCert '{cert_file}' -webCertKey '{key_file}'"],
            capture_output=True,
            text=True,
            timeout=20,
        )
    finally:
        subprocess.run(["systemctl", "start", SERVICE_NAME], check=False)

    return {"ok": True, "output": "\n".join(out_parts)}


def main():
    if os.geteuid() != 0:
        print("firehawk-net-helper must run as root", file=sys.stderr)
        sys.exit(1)
    os.makedirs(os.path.dirname(SOCK_PATH), mode=0o750, exist_ok=True)
    if os.path.exists(SOCK_PATH):
        os.unlink(SOCK_PATH)

    srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    srv.bind(SOCK_PATH)
    # Allow only root and the firehawk service group to connect.
    import grp
    gid = grp.getgrnam(SERVICE_USER).gr_gid
    os.chown(SOCK_PATH, 0, gid)
    os.chmod(SOCK_PATH, 0o660)
    srv.listen(4)

    while True:
        conn, _ = srv.accept()
        with conn:
            conn.settimeout(5)
            try:
                raw = conn.recv(4096).decode("utf-8", errors="replace").strip()
                req = json.loads(raw)
                if req.get("action") == "issue":
                    resp = issue_cert(str(req.get("role", "")), str(req.get("domain", "")))
                else:
                    resp = {"ok": False, "error": "unsupported action"}
            except Exception as exc:
                resp = {"ok": False, "error": str(exc)}
            conn.sendall((json.dumps(resp) + "\n").encode("utf-8"))


if __name__ == "__main__":
    main()
