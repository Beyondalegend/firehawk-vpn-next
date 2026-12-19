import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Input,
  InputNumber,
  Popconfirm,
  Segmented,
  Space,
  Spin,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  CheckCircleOutlined,
  CopyOutlined,
  DeleteOutlined,
  KeyOutlined,
  LockOutlined,
  RadarChartOutlined,
  RocketOutlined,
  StopOutlined,
  SwapOutlined,
  UserOutlined,
} from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import { overTunApi, type OverTunOverview, type TunnelLink } from '@/api/overtun';
import './OverTunPage.css';

interface GeneratedBundle {
  token: string;
  mode: 'frp' | 'ssh';
  bridgeHost: string;
  foreignHost: string;
  sshPort: number;
  sshUser: string;
  tunnelPort: number;
  ports: number[];
  foreignScript: string;
  iranScript: string;
  sshOneLiner: string;
}

function randomToken(bytesLen = 16): string {
  const arr = new Uint8Array(bytesLen);
  crypto.getRandomValues(arr);
  return Array.from(arr, (b) => b.toString(16).padStart(2, '0')).join('');
}

function parsePorts(raw: string): number[] {
  const out = new Set<number>();
  raw
    .split(/[\s,;]+/)
    .map((s) => Number(s.trim()))
    .filter((n) => Number.isInteger(n) && n >= 1 && n <= 65535)
    .forEach((n) => out.add(n));
  return out.size > 0 ? Array.from(out) : [443, 8443];
}

function buildScripts(input: {
  mode: 'frp' | 'ssh';
  bridgeHost: string;
  foreignHost: string;
  sshPort: number;
  sshUser: string;
  tunnelPort: number;
  ports: number[];
  token: string;
}): GeneratedBundle {
  const { mode, bridgeHost, foreignHost, sshPort, sshUser, tunnelPort, ports, token } = input;
  const frpVer = '0.63.0';

  const foreignScript = `#!/usr/bin/env bash
# Firehawk Over-Tun — FOREIGN Server (frps ${frpVer})
set -euo pipefail
mkdir -p /opt/firehawk-frp && cd /opt/firehawk-frp
ARCH=$(uname -m); [[ "$ARCH" == "aarch64" ]] && A="arm64" || A="amd64"
curl -fsSL "https://github.com/fatedier/frp/releases/download/v${frpVer}/frp_${frpVer}_linux_\${A}.tar.gz" | tar -xz --strip-components=1
cat > /opt/firehawk-frp/frps.toml <<'EOF'
bindPort = ${tunnelPort}
auth.method = "token"
auth.token = "${token}"
transport.tcpMux = true
EOF
cat > /etc/systemd/system/firehawk-tun-frps.service <<'EOF'
[Unit]
Description=Firehawk Over-Tun FRPS (Foreign)
After=network.target
[Service]
ExecStart=/opt/firehawk-frp/frps -c /opt/firehawk-frp/frps.toml
Restart=always
RestartSec=3
[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload && systemctl enable --now firehawk-tun-frps
echo "✓ Foreign FRPS listening on port ${tunnelPort}"`;

  const proxyBlocks = ports
    .map(
      (p) => `[[proxies]]
name = "fh-tcp-${p}"
type = "tcp"
localIP = "127.0.0.1"
localPort = ${p}
remotePort = ${p}

[[proxies]]
name = "fh-udp-${p}"
type = "udp"
localIP = "127.0.0.1"
localPort = ${p}
remotePort = ${p}`,
    )
    .join('\n\n');

  const portsSpace = ports.join(' ');
  const iranScript = `#!/usr/bin/env bash
# Firehawk Over-Tun — IRAN Bridge Server (frpc ${frpVer})
# Updates OS, installs required packages, configures frpc, and opens active firewall rules.
# Forwards ports: ${ports.join(', ')} <-> ${foreignHost}
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
if command -v apt-get >/dev/null 2>&1; then
  apt-get update -qq
  apt-get upgrade -y -qq -o Dpkg::Options::="--force-confdef" -o Dpkg::Options::="--force-confold"
  apt-get install -y -qq --no-install-recommends curl tar gzip ca-certificates iproute2 openssl
elif command -v dnf >/dev/null 2>&1; then
  dnf -y -q makecache || true
  dnf -y -q install curl tar gzip ca-certificates iproute openssl
fi
mkdir -p /opt/firehawk-frp && cd /opt/firehawk-frp
ARCH=$(uname -m); [[ "$ARCH" == "aarch64" ]] && A="arm64" || A="amd64"
curl -fsSL "https://github.com/fatedier/frp/releases/download/v${frpVer}/frp_${frpVer}_linux_\${A}.tar.gz" | tar -xz --strip-components=1
cat > /opt/firehawk-frp/frpc.toml <<'EOF'
serverAddr = "${foreignHost}"
serverPort = ${tunnelPort}
auth.method = "token"
auth.token = "${token}"
transport.tcpMux = true

${proxyBlocks}
EOF
chmod 600 /opt/firehawk-frp/frpc.toml
if command -v ufw >/dev/null 2>&1 && ufw status | grep -qi "active"; then
  for p in ${portsSpace}; do
    ufw allow "$p"/tcp comment "Firehawk Over-Tun" >/dev/null 2>&1 || true
    ufw allow "$p"/udp comment "Firehawk Over-Tun" >/dev/null 2>&1 || true
  done
elif command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active --quiet firewalld; then
  for p in ${portsSpace}; do
    firewall-cmd --permanent --add-port="$p"/tcp >/dev/null 2>&1 || true
    firewall-cmd --permanent --add-port="$p"/udp >/dev/null 2>&1 || true
  done
  firewall-cmd --reload >/dev/null 2>&1 || true
fi
cat > /etc/systemd/system/firehawk-tun-frpc.service <<'EOF'
[Unit]
Description=Firehawk Over-Tun FRPC (Iran Bridge)
After=network-online.target
[Service]
ExecStart=/opt/firehawk-frp/frpc -c /opt/firehawk-frp/frpc.toml
Restart=always
RestartSec=3
[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload && systemctl enable --now firehawk-tun-frpc
echo "✓ Iran Bridge FRPC connected to ${foreignHost}:${tunnelPort}"`;

  const forwardFlags = ports.map((p) => `-L 0.0.0.0:${p}:127.0.0.1:${p}`).join(' ');
  const sshOneLiner = `ssh -p ${sshPort} -N -o ServerAliveInterval=30 -o ExitOnForwardFailure=yes ${forwardFlags} ${sshUser}@${bridgeHost}`;

  return {
    token,
    mode,
    bridgeHost,
    foreignHost,
    sshPort,
    sshUser,
    tunnelPort,
    ports,
    foreignScript,
    iranScript,
    sshOneLiner,
  };
}

export default function OverTunPage() {
  const { isDark } = useTheme();
  const [messageApi, contextHolder] = message.useMessage();
  const [loading, setLoading] = useState(true);
  const [generating, setGenerating] = useState(false);
  const [deploying, setDeploying] = useState(false);
  const [overview, setOverview] = useState<OverTunOverview | null>(null);
  const [output, setOutput] = useState('');

  // Simple 1-step wizard inputs (password is NEVER persisted).
  const [profileName, setProfileName] = useState('Iran-Bridge-1');
  const [mode, setMode] = useState<'frp' | 'ssh'>('frp');
  const [bridgeHost, setBridgeHost] = useState('');
  const [foreignHost, setForeignHost] = useState('');
  const [sshPort, setSshPort] = useState<number>(22);
  const [sshUser, setSshUser] = useState('root');
  const [sshPass, setSshPass] = useState('');
  const [tunnelPort, setTunnelPort] = useState<number>(7000);
  const [forwardPorts, setForwardPorts] = useState('443,8443,2053');
  const [bundle, setBundle] = useState<GeneratedBundle | null>(null);

  const reloadList = useCallback(async () => {
    try {
      setOverview(await overTunApi.list());
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Failed to load Over-Tun');
    }
  }, [messageApi]);

  useEffect(() => {
    let active = true;
    overTunApi
      .list()
      .then((data) => {
        if (active) setOverview(data);
      })
      .catch((err) => {
        if (active) {
          messageApi.error(err instanceof Error ? err.message : 'Failed to load Over-Tun');
        }
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [messageApi]);

  const copyText = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      messageApi.success(`${label} copied`);
    } catch {
      messageApi.error(`Unable to copy ${label}`);
    }
  };

  const handleGenerate = async () => {
    const iran = bridgeHost.trim();
    const foreign = foreignHost.trim() || window.location.hostname || 'FOREIGN_SERVER_IP';
    if (!iran) {
      messageApi.warning('Please enter the Iran / Bridge server IP or domain.');
      return;
    }
    const ports = parsePorts(forwardPorts);
    const token = randomToken(16);
    setGenerating(true);
    try {
      const next = buildScripts({
        mode,
        bridgeHost: iran,
        foreignHost: foreign,
        sshPort: sshPort || 22,
        sshUser: sshUser.trim() || 'root',
        tunnelPort: tunnelPort || 7000,
        ports,
        token,
      });
      setBundle(next);

      // Save profile metadata ONLY — SSH password is never sent or stored.
      await overTunApi.upsert({
        name: profileName.trim() || `Tunnel-${iran}`,
        mode,
        bridgeHost: iran,
        foreignHost: foreign,
        sshPort: sshPort || 22,
        tunnelPort: tunnelPort || 7000,
        forwardPorts: ports.join(','),
        enabled: true,
      });
      setSshPass('');
      void reloadList();
      messageApi.success('Ready-to-copy tunnel configs generated!');
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Failed to save tunnel profile');
    } finally {
      setGenerating(false);
    }
  };

  const handleAutoDeploy = async () => {
    const iran = bridgeHost.trim();
    const foreign = foreignHost.trim() || window.location.hostname;
    if (!iran) {
      messageApi.warning('Please enter the Iran / Bridge server IP or domain.');
      return;
    }
    if (!sshPass) {
      messageApi.warning('Please enter the Iran server SSH password for automatic setup.');
      return;
    }
    const ports = parsePorts(forwardPorts);
    setDeploying(true);
    setOutput(`Deploying FRPS on ${foreign} and FRPC on ${iran}...`);
    try {
      const res = await overTunApi.deploy({
        name: profileName.trim() || `Iran-${iran}`,
        bridgeHost: iran,
        foreignHost: foreign,
        sshPort: sshPort || 22,
        sshUser: sshUser.trim() || 'root',
        sshPassword: sshPass,
        tunnelPort: tunnelPort || 7000,
        forwardPorts: ports.join(','),
      });
      setOutput(res.output || 'Deployed successfully!');
      setSshPass('');
      void reloadList();
      messageApi.success('Iran ↔ Foreign tunnel deployed and active!');
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Auto-deploy failed';
      setOutput(`ERROR: ${msg}`);
      messageApi.error(msg);
    } finally {
      setDeploying(false);
    }
  };

  const runAction = async (act: 'probe' | 'status' | 'stop' | 'rollback', id?: string) => {
    setOutput(`Running ${act}...`);
    try {
      const res = await overTunApi.action(act, id);
      setOutput(res.output || 'Done.');
      messageApi.success(`${act} completed`);
    } catch (err) {
      const msg = err instanceof Error ? err.message : `${act} failed`;
      setOutput(`ERROR: ${msg}`);
      messageApi.error(msg);
    }
  };

  const columns = [
    {
      title: 'Name',
      dataIndex: 'name',
      key: 'name',
      render: (name: string) => <Typography.Text strong>{name}</Typography.Text>,
    },
    {
      title: 'Mode',
      dataIndex: 'mode',
      key: 'mode',
      render: (m: string) => <Tag color={m === 'frp' ? 'green' : 'cyan'}>{m.toUpperCase()}</Tag>,
    },
    {
      title: 'Bridge ↔ Foreign',
      key: 'hosts',
      render: (_: unknown, row: TunnelLink) => (
        <Typography.Text code>
          {row.bridgeHost} ↔ {row.foreignHost}
        </Typography.Text>
      ),
    },
    {
      title: 'SSH / Tunnel',
      key: 'ports',
      render: (_: unknown, row: TunnelLink) => `${row.sshPort} / ${row.tunnelPort}`,
    },
    {
      title: 'Forwarded Ports',
      dataIndex: 'forwardPorts',
      key: 'forwardPorts',
      render: (p: string) => p || '—',
    },
    {
      title: 'Actions',
      key: 'actions',
      render: (_: unknown, row: TunnelLink) => (
        <Space>
          <Button
            size="small"
            icon={<StopOutlined aria-hidden />}
            onClick={() => void runAction('stop', row.id)}
          >
            Stop
          </Button>
          <Popconfirm
            title="Remove this tunnel profile?"
            onConfirm={async () => {
              await overTunApi.remove(row.id);
              messageApi.success('Removed');
              void reloadList();
            }}
          >
            <Button
              size="small"
              danger
              aria-label={`Remove ${row.name}`}
              icon={<DeleteOutlined aria-hidden />}
            />
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <div className={`ot-page ${isDark ? 'is-dark' : ''}`}>
      {contextHolder}

      <section className="ot-hero">
        <div className="ot-hero-title-row">
          <div className="ot-badge-icon">
            <SwapOutlined aria-hidden />
          </div>
          <div>
            <Typography.Title level={4} style={{ margin: 0 }}>
              Over-Tun Tunnel Studio <Tag color="green">v2.1</Tag>
            </Typography.Title>
            <Typography.Text type="secondary">
              Enter your bridge server IP, SSH port, username &amp; password to generate ready
              copy-paste tunnel configs (FRP or SSH).
            </Typography.Text>
          </div>
        </div>
        <Space wrap>
          <Tag color={overview?.helperAvailable ? 'green' : 'gold'}>
            Live Helper: {overview?.helperAvailable ? 'Connected' : 'Copy-Paste Mode'}
          </Tag>
          <Button
            icon={<RadarChartOutlined aria-hidden />}
            onClick={() => void runAction('status')}
          >
            Check Status
          </Button>
          <Button icon={<RadarChartOutlined aria-hidden />} onClick={() => void runAction('probe')}>
            Probe Ports
          </Button>
        </Space>
      </section>

      <section className="ot-card">
        <div
          style={{ display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: 10 }}
        >
          <Typography.Title level={5} style={{ margin: 0 }}>
            <RocketOutlined aria-hidden style={{ color: '#10b981', marginInlineEnd: 8 }} />
            One-Click Tunnel Config Generator
          </Typography.Title>
          <Segmented
            value={mode}
            onChange={(v) => setMode(v as 'frp' | 'ssh')}
            options={[
              { label: 'FRP (Recommended)', value: 'frp' },
              { label: 'SSH Tunnel', value: 'ssh' },
            ]}
          />
        </div>

        <div className="ot-wizard-grid">
          <div>
            <span className="ot-field-label">Iran / Bridge Server IP *</span>
            <Input
              aria-label="Iran bridge server IP"
              value={bridgeHost}
              onChange={(e) => setBridgeHost(e.target.value)}
              placeholder="185.19.33.48"
            />
          </div>
          <div>
            <span className="ot-field-label">SSH Port</span>
            <InputNumber
              aria-label="SSH port"
              min={1}
              max={65535}
              value={sshPort}
              onChange={(v) => setSshPort(Number(v) || 22)}
              style={{ width: '100%' }}
            />
          </div>
          <div>
            <span className="ot-field-label">Username</span>
            <Input
              aria-label="SSH username"
              prefix={<UserOutlined aria-hidden />}
              value={sshUser}
              onChange={(e) => setSshUser(e.target.value)}
              placeholder="root"
            />
          </div>
          <div>
            <span className="ot-field-label">Password (never saved)</span>
            <Input.Password
              aria-label="SSH password"
              prefix={<LockOutlined aria-hidden />}
              value={sshPass}
              onChange={(e) => setSshPass(e.target.value)}
              placeholder="Temporary only"
            />
          </div>
          <div>
            <span className="ot-field-label">Foreign Server IP (auto)</span>
            <Input
              aria-label="Foreign server IP"
              value={foreignHost}
              onChange={(e) => setForeignHost(e.target.value)}
              placeholder={window.location.hostname || '194.29.79.12'}
            />
          </div>
          <div>
            <span className="ot-field-label">Forwarded Ports</span>
            <Input
              aria-label="Forwarded ports"
              value={forwardPorts}
              onChange={(e) => setForwardPorts(e.target.value)}
              placeholder="443,8443,2053"
            />
          </div>
          <div>
            <span className="ot-field-label">Tunnel Bind Port</span>
            <InputNumber
              aria-label="Tunnel bind port"
              min={1}
              max={65535}
              value={tunnelPort}
              onChange={(v) => setTunnelPort(Number(v) || 7000)}
              style={{ width: '100%' }}
            />
          </div>
          <div>
            <span className="ot-field-label">Profile Name</span>
            <Input
              aria-label="Tunnel profile name"
              value={profileName}
              onChange={(e) => setProfileName(e.target.value)}
              placeholder="Iran-Bridge-1"
            />
          </div>
        </div>

        <Alert
          type="success"
          showIcon
          title="Security guarantee"
          description="Your SSH password is used strictly in-memory for one-time SSH setup and is NEVER stored in the database or logs. Click Auto-Deploy for automatic setup (requires `sudo firehawk-vpn-cli enable-helpers`), or Generate for instant copy-paste scripts."
        />

        <Space wrap>
          <Button
            size="large"
            className="ot-gen-btn"
            icon={<RocketOutlined aria-hidden />}
            loading={deploying}
            onClick={() => void handleAutoDeploy()}
          >
            Auto-Deploy Now (Iran + Foreign)
          </Button>
          <Button
            size="large"
            icon={<KeyOutlined aria-hidden />}
            loading={generating}
            onClick={() => void handleGenerate()}
          >
            Generate Ready-to-Copy Scripts
          </Button>
        </Space>
      </section>

      {bundle && (
        <section className="ot-script-grid">
          <div className="ot-script-card">
            <div className="ot-script-head">
              <span>
                <CheckCircleOutlined aria-hidden style={{ color: '#34d399', marginInlineEnd: 6 }} />
                1. Foreign Server Script (FRPS)
              </span>
              <Button
                size="small"
                type="primary"
                icon={<CopyOutlined aria-hidden />}
                onClick={() => void copyText(bundle.foreignScript, 'Foreign script')}
              >
                Copy
              </Button>
            </div>
            <pre className="ot-script-pre">{bundle.foreignScript}</pre>
          </div>

          <div className="ot-script-card">
            <div className="ot-script-head">
              <span>
                <CheckCircleOutlined aria-hidden style={{ color: '#34d399', marginInlineEnd: 6 }} />
                2. Iran Bridge Script (FRPC)
              </span>
              <Button
                size="small"
                type="primary"
                icon={<CopyOutlined aria-hidden />}
                onClick={() => void copyText(bundle.iranScript, 'Iran script')}
              >
                Copy
              </Button>
            </div>
            <pre className="ot-script-pre">{bundle.iranScript}</pre>
          </div>

          <div className="ot-script-card" style={{ gridColumn: '1 / -1' }}>
            <div className="ot-script-head">
              <span>
                <SwapOutlined aria-hidden style={{ color: '#38bdf8', marginInlineEnd: 6 }} />
                3. Alternative One-Line SSH Tunnel ({bundle.sshUser}@{bundle.bridgeHost}:
                {bundle.sshPort})
              </span>
              <Button
                size="small"
                icon={<CopyOutlined aria-hidden />}
                onClick={() => void copyText(bundle.sshOneLiner, 'SSH command')}
              >
                Copy SSH Command
              </Button>
            </div>
            <pre className="ot-script-pre">{bundle.sshOneLiner}</pre>
          </div>
        </section>
      )}

      <section className="ot-card">
        <Typography.Title level={5} style={{ margin: 0 }}>
          Saved Tunnel Profiles
        </Typography.Title>
        {loading ? (
          <div style={{ textAlign: 'center', padding: 32 }}>
            <Spin size="large" />
          </div>
        ) : (
          <Table<TunnelLink>
            rowKey="id"
            dataSource={overview?.links || []}
            columns={columns}
            pagination={false}
          />
        )}
      </section>

      {output && (
        <section className="ot-card">
          <Typography.Text strong>Helper Output</Typography.Text>
          <pre className="ot-script-pre" style={{ borderRadius: 10 }}>
            {output}
          </pre>
        </section>
      )}
    </div>
  );
}
