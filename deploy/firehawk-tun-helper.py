#!/usr/bin/env python3
"""Scoped privileged Over-Tun helper for Firehawk VPN Next.

Listens on /run/firehawk-vpn/tun-helper.sock (mode 0660 root:firehawk).
Accepts ONLY fixed JSON verbs (probe, status, stop, rollback). Never executes
arbitrary commands from the non-root web process.
"""

import grp
import json
import os
import re
import socket
import subprocess
import sys

SOCK_PATH = "/run/firehawk-vpn/tun-helper.sock"
SERVICE_USER = "firehawk"
ID_RE = re.compile(r"^tun-[a-f0-9]{12}$")


def handle(req: dict):
    act = str(req.get("action", "")).strip().lower()
    tun_id = str(req.get("id", "")).strip()
    if tun_id and not ID_RE.match(tun_id):
        return {"ok": False, "error": "invalid tunnel id"}

    if act == "status":
        out = subprocess.run(
            ["systemctl", "list-units", "--type=service", "--no-pager", "frp*", "firehawk-tun*"],
            capture_output=True, text=True, timeout=10,
        )
        return {"ok": True, "output": (out.stdout or "") + (out.stderr or "")}
    if act == "probe":
        out = subprocess.run(
            ["ss", "-tlnp"],
            capture_output=True, text=True, timeout=10,
        )
        return {"ok": True, "output": (out.stdout or "") + (out.stderr or "")}
    if act == "stop":
        if not tun_id:
            return {"ok": False, "error": "tunnel id is required"}
        out = subprocess.run(
            ["systemctl", "stop", f"firehawk-tun-{tun_id}.service"],
            capture_output=True, text=True, timeout=15,
        )
        return {"ok": out.returncode == 0, "output": (out.stdout or "") + (out.stderr or ""), "error": "" if out.returncode == 0 else "stop failed"}
    if act == "rollback":
        return {"ok": True, "output": "No active automated change to roll back."}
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
            conn.settimeout(5)
            try:
                raw = conn.recv(4096).decode("utf-8", errors="replace").strip()
                resp = handle(json.loads(raw))
            except Exception as exc:
                resp = {"ok": False, "error": str(exc)}
            conn.sendall((json.dumps(resp) + "\n").encode("utf-8"))


if __name__ == "__main__":
    main()
