#!/usr/bin/env python3
"""Scoped privileged Over-Tun helper for Firehawk VPN Next.

Listens on /run/firehawk-vpn/tun-helper.sock (mode 0660 root:firehawk).
Accepts ONLY fixed JSON verbs (probe, status, stop, rollback, deploy-frp).
All inputs are strictly validated. SSH passwords are passed via SSHPASS env
and NEVER logged or persisted to disk.
"""

import grp
import ipaddress
import json
import os
import re
import secrets
import shutil
import socket
import subprocess
import sys

SOCK_PATH = "/run/firehawk-vpn/tun-helper.sock"
SERVICE_USER = "firehawk"
FRP_VER = "0.63.0"
FRP_DIR = "/opt/firehawk-frp"

ID_RE = re.compile(r"^tun-[a-f0-9]{12}$")
DOMAIN_RE = re.compile(r"^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$")
USER_RE = re.compile(r"^[a-zA-Z0-9._-]{1,32}$")
TOKEN_RE = re.compile(r"^[a-fA-F0-9]{16,128}$")


def valid_host(raw: str) -> bool:
    h = (raw or "").strip().lower().rstrip(".")
    if not h or len(h) > 253:
        return False
    try:
        ipaddress.ip_address(h)
        return True
    except ValueError:
        return bool(DOMAIN_RE.match(h))


def parse_ports(raw: str):
    ports = []
    for part in re.split(r"[\s,;]+", (raw or "").strip()):
        if not part:
            continue
        if not part.isdigit():
            return None
        p = int(part)
        if p < 1 or p > 65535:
            return None
        if p not in ports:
            ports.append(p)
    return ports[:32] if ports else None


def ensure_frp_binary(arch: str) -> str:
    frps = os.path.join(FRP_DIR, "frps")
    if os.path.isfile(frps) and os.access(frps, os.X_OK):
        return ""
    os.makedirs(FRP_DIR, mode=0o750, exist_ok=True)
    go_arch = "arm64" if arch in ("aarch64", "arm64") else "amd64"
    url = f"https://github.com/fatedier/frp/releases/download/v{FRP_VER}/frp_{FRP_VER}_linux_{go_arch}.tar.gz"
    res = subprocess.run(
        ["bash", "-c", f"curl -fsSL '{url}' | tar -xz -C '{FRP_DIR}' --strip-components=1"],
        capture_output=True, text=True, timeout=90,
    )
    if res.returncode != 0:
        return (res.stdout or "") + (res.stderr or "") or "failed to download frp"
    return ""


def deploy_frp(req: dict):
    bridge_host = str(req.get("bridgeHost", "")).strip()
    foreign_host = str(req.get("foreignHost", "")).strip()
    ssh_user = str(req.get("sshUser", "root")).strip() or "root"
    ssh_pass = str(req.get("sshPassword", ""))
    token = str(req.get("token", "")).strip() or secrets.token_hex(16)
    try:
        ssh_port = int(req.get("sshPort", 22))
        tunnel_port = int(req.get("tunnelPort", 7000))
    except (TypeError, ValueError):
        return {"ok": False, "error": "invalid port number"}
    ports = parse_ports(str(req.get("forwardPorts", "")))

    if not valid_host(bridge_host) or not valid_host(foreign_host):
        return {"ok": False, "error": "invalid bridgeHost or foreignHost"}
    if not USER_RE.match(ssh_user):
        return {"ok": False, "error": "invalid sshUser"}
    if not TOKEN_RE.match(token):
        return {"ok": False, "error": "invalid tunnel token (must be hex)"}
    if not (1 <= ssh_port <= 65535 and 1 <= tunnel_port <= 65535):
        return {"ok": False, "error": "ports must be between 1 and 65535"}
    if not ports:
        return {"ok": False, "error": "forwardPorts must contain 1..32 valid ports"}
    if not ssh_pass:
        return {"ok": False, "error": "sshPassword is required for automatic remote deployment"}
    if not shutil.which("sshpass") or not shutil.which("ssh"):
        return {"ok": False, "error": "sshpass is not installed on this server. Run `sudo apt-get install -y sshpass` (or `sudo firehawk-vpn-cli enable-helpers`)."}

    logs = []
    # 1. Install and start FRPS on this (Foreign) server.
    arch = subprocess.check_output(["uname", "-m"], text=True).strip()
    dl_err = ensure_frp_binary(arch)
    if dl_err:
        return {"ok": False, "error": "failed to install frp on foreign server", "output": dl_err}

    frps_cfg = f'bindPort = {tunnel_port}\nauth.method = "token"\nauth.token = "{token}"\ntransport.tcpMux = true\n'
    with open(os.path.join(FRP_DIR, "frps.toml"), "w", encoding="utf-8") as fh:
        fh.write(frps_cfg)
    os.chmod(os.path.join(FRP_DIR, "frps.toml"), 0o600)

    unit = (
        "[Unit]\n"
        "Description=Firehawk Over-Tun FRPS (Foreign)\n"
        "After=network-online.target\n"
        "[Service]\n"
        f"ExecStart={FRP_DIR}/frps -c {FRP_DIR}/frps.toml\n"
        "Restart=always\nRestartSec=3\n"
        "[Install]\nWantedBy=multi-user.target\n"
    )
    with open("/etc/systemd/system/firehawk-tun-frps.service", "w", encoding="utf-8") as fh:
        fh.write(unit)
    subprocess.run(["systemctl", "daemon-reload"], check=False, capture_output=True)
    r_local = subprocess.run(["systemctl", "enable", "--now", "firehawk-tun-frps.service"], capture_output=True, text=True)
    if r_local.returncode != 0:
        return {"ok": False, "error": "failed to start local FRPS service", "output": (r_local.stdout or "") + (r_local.stderr or "")}
    subprocess.run(["systemctl", "restart", "firehawk-tun-frps.service"], check=False, capture_output=True)
    logs.append(f"[foreign] FRPS running on port {tunnel_port}")

    # 2. Detect Iran server arch and transfer matching frpc binary directly over SCP
    # so deployment works even if the Iran server cannot reach github.com.
    env = os.environ.copy()
    env["SSHPASS"] = ssh_pass
    ssh_base = [
        "sshpass", "-e", "ssh",
        "-o", "StrictHostKeyChecking=accept-new",
        "-o", "ConnectTimeout=10",
        "-o", "NumberOfPasswordPrompts=1",
        "-p", str(ssh_port),
        f"{ssh_user}@{bridge_host}",
    ]
    scp_base = [
        "sshpass", "-e", "scp",
        "-o", "StrictHostKeyChecking=accept-new",
        "-o", "ConnectTimeout=10",
        "-o", "NumberOfPasswordPrompts=1",
        "-P", str(ssh_port),
    ]

    remote_arch_res = subprocess.run(ssh_base + ["uname -m"], env=env, capture_output=True, text=True, timeout=20)
    if remote_arch_res.returncode != 0:
        return {"ok": False, "error": f"SSH connection to Iran server failed (exit {remote_arch_res.returncode})", "output": (remote_arch_res.stdout or "") + (remote_arch_res.stderr or "")}
    remote_arch = (remote_arch_res.stdout or "").strip()
    local_frpc = os.path.join(FRP_DIR, "frpc")
    frpc_pushed = False
    if os.path.isfile(local_frpc) and remote_arch == arch:
        subprocess.run(ssh_base + [f"mkdir -p {FRP_DIR}"], env=env, capture_output=True, text=True, timeout=20)
        scp_res = subprocess.run(scp_base + [local_frpc, f"{ssh_user}@{bridge_host}:{FRP_DIR}/frpc"], env=env, capture_output=True, text=True, timeout=90)
        if scp_res.returncode == 0:
            frpc_pushed = True
            logs.append("[iran] Transferred frpc binary directly from foreign server (no GitHub needed on Iran server)")
        else:
            logs.append("[iran] WARN: SCP transfer failed, falling back to direct download on Iran server")

    # 3. Update OS, install required packages, open firewall ports (if active), and start FRPC.
    proxy_lines = []
    for p in ports:
        proxy_lines.append(
            f'[[proxies]]\nname = "fh-tcp-{p}"\ntype = "tcp"\nlocalIP = "127.0.0.1"\nlocalPort = {p}\nremotePort = {p}\n'
            f'\n[[proxies]]\nname = "fh-udp-{p}"\ntype = "udp"\nlocalIP = "127.0.0.1"\nlocalPort = {p}\nremotePort = {p}\n'
        )
    proxies_toml = "\n".join(proxy_lines)
    ports_space = " ".join(str(p) for p in ports)
    dl_fallback = "" if frpc_pushed else f"""if [ ! -x {FRP_DIR}/frpc ]; then
  if [ "$ARCH" = "aarch64" ]; then A="arm64"; else A="amd64"; fi
  curl -fsSL "https://github.com/fatedier/frp/releases/download/v{FRP_VER}/frp_{FRP_VER}_linux_${{A}}.tar.gz" | tar -xz -C {FRP_DIR} --strip-components=1
fi"""
    remote_script = f"""set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
echo "[iran] Updating OS and installing required packages..."
if command -v apt-get >/dev/null 2>&1; then
  apt-get update -qq
  apt-get upgrade -y -qq -o Dpkg::Options::="--force-confdef" -o Dpkg::Options::="--force-confold"
  apt-get install -y -qq --no-install-recommends curl tar gzip ca-certificates iproute2 openssl
elif command -v dnf >/dev/null 2>&1; then
  dnf -y -q makecache || true
  dnf -y -q install curl tar gzip ca-certificates iproute openssl
fi
mkdir -p {FRP_DIR}
ARCH=$(uname -m)
{dl_fallback}
chmod 0755 {FRP_DIR}/frpc
cat > {FRP_DIR}/frpc.toml <<'EOF'
serverAddr = "{foreign_host}"
serverPort = {tunnel_port}
auth.method = "token"
auth.token = "{token}"
transport.tcpMux = true

{proxies_toml}
EOF
chmod 600 {FRP_DIR}/frpc.toml
if command -v ufw >/dev/null 2>&1 && ufw status | grep -qi "active"; then
  for p in {ports_space}; do
    ufw allow "$p"/tcp comment "Firehawk Over-Tun" >/dev/null 2>&1 || true
    ufw allow "$p"/udp comment "Firehawk Over-Tun" >/dev/null 2>&1 || true
  done
  echo "[iran] Opened UFW rules for ports: {ports_space}"
elif command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active --quiet firewalld; then
  for p in {ports_space}; do
    firewall-cmd --permanent --add-port="$p"/tcp >/dev/null 2>&1 || true
    firewall-cmd --permanent --add-port="$p"/udp >/dev/null 2>&1 || true
  done
  firewall-cmd --reload >/dev/null 2>&1 || true
  echo "[iran] Opened firewalld rules for ports: {ports_space}"
fi
cat > /etc/systemd/system/firehawk-tun-frpc.service <<'EOF'
[Unit]
Description=Firehawk Over-Tun FRPC (Iran Bridge)
After=network-online.target
[Service]
ExecStart={FRP_DIR}/frpc -c {FRP_DIR}/frpc.toml
Restart=always
RestartSec=3
[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable firehawk-tun-frpc.service
systemctl restart firehawk-tun-frpc.service
sleep 1
systemctl is-active firehawk-tun-frpc.service
echo "IRAN_FRPC_ACTIVE ports={','.join(str(p) for p in ports)}"
"""

    r_remote = subprocess.run(ssh_base + ["bash -s"], input=remote_script, env=env, capture_output=True, text=True, timeout=240)
    logs.append("[iran] " + ((r_remote.stdout or "") + (r_remote.stderr or "")).strip())
    if r_remote.returncode != 0:
        return {"ok": False, "error": f"remote Iran bridge setup failed (SSH exit {r_remote.returncode})", "output": "\n".join(logs)}

    return {"ok": True, "output": "\n".join(logs), "token": token}


def handle(req: dict):
    act = str(req.get("action", "")).strip().lower()
    tun_id = str(req.get("id", "")).strip()
    if tun_id and not ID_RE.match(tun_id):
        return {"ok": False, "error": "invalid tunnel id"}

    if act == "deploy-frp":
        return deploy_frp(req)
    if act == "status":
        out = subprocess.run(
            ["systemctl", "list-units", "--type=service", "--no-pager", "frp*", "firehawk-tun*"],
            capture_output=True, text=True, timeout=10,
        )
        return {"ok": True, "output": (out.stdout or "") + (out.stderr or "")}
    if act == "probe":
        out = subprocess.run(["ss", "-tlnp"], capture_output=True, text=True, timeout=10)
        return {"ok": True, "output": (out.stdout or "") + (out.stderr or "")}
    if act == "stop":
        if not tun_id:
            out = subprocess.run(
                ["systemctl", "stop", "firehawk-tun-frps.service"],
                capture_output=True, text=True, timeout=15,
            )
        else:
            out = subprocess.run(
                ["systemctl", "stop", f"firehawk-tun-{tun_id}.service"],
                capture_output=True, text=True, timeout=15,
            )
        return {"ok": out.returncode == 0, "output": (out.stdout or "") + (out.stderr or ""), "error": "" if out.returncode == 0 else "stop failed"}
    if act == "rollback":
        out = subprocess.run(
            ["systemctl", "disable", "--now", "firehawk-tun-frps.service"],
            capture_output=True, text=True, timeout=15,
        )
        return {"ok": out.returncode == 0, "output": (out.stdout or "") + (out.stderr or "")}
    return {"ok": False, "error": "unsupported action"}


def main():
    if os.geteuid() != 0:
        print("firehawk-tun-helper must run as root", file=sys.stderr)
        sys.exit(1)
    os.makedirs(os.path.dirname(SOCK_PATH), mode=0o750, exist_ok=True)
    if os.path.exists(SOCK_PATH):
        os.unlink(SOCK_PATH)

    srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    srv.bind(SOCK_PATH)
    gid = grp.getgrnam(SERVICE_USER).gr_gid
    os.chown(SOCK_PATH, 0, gid)
    os.chmod(SOCK_PATH, 0o660)
    srv.listen(4)

    while True:
        conn, _ = srv.accept()
        with conn:
            conn.settimeout(10)
            try:
                raw = conn.recv(8192).decode("utf-8", errors="replace").strip()
                resp = handle(json.loads(raw))
            except Exception as exc:
                resp = {"ok": False, "error": str(exc)}
            conn.sendall((json.dumps(resp) + "\n").encode("utf-8"))


if __name__ == "__main__":
    main()
