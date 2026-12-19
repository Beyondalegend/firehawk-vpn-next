import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Button,
  Descriptions,
  Input,
  InputNumber,
  Modal,
  Progress,
  QRCode,
  Segmented,
  Spin,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  CheckCircleOutlined,
  CopyOutlined,
  GlobalOutlined,
  PlusOutlined,
  RadarChartOutlined,
  RocketOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { useTheme } from '@/hooks/useTheme';
import {
  smartDirectApi,
  type SNIProbeResult,
  type SmartDirectApplyResult,
  type SmartDirectProfile,
  type SmartDirectStatus,
} from '@/api/smartDirect';
import { overTunApi } from '@/api/overtun';
import './SmartDirectPage.css';

interface CardDraft {
  port: number;
  sni: string;
  remark: string;
}

const CATEGORY_LABELS: Record<string, string> = {
  all: 'All',
  speed: 'Max Speed',
  'anti-dpi': 'Anti-DPI',
  stable: 'Stable',
  cdn: 'CDN / TLS',
};

const PING_TEXT: Record<string, string> = {
  'very-low': 'Very Low',
  low: 'Low',
  good: 'Good',
  medium: 'Medium',
};

function replaceLinkHost(link: string, newHost: string): string {
  try {
    const parsed = new URL(link);
    parsed.hostname = newHost;
    return parsed.toString();
  } catch {
    return link.replace(/@[^:/?#]+/, `@${newHost}`);
  }
}

export default function SmartDirectPage() {
  const { isDark } = useTheme();
  const [messageApi, contextHolder] = message.useMessage();

  const [loading, setLoading] = useState(true);
  const [scanning, setScanning] = useState(false);
  const [applyingId, setApplyingId] = useState<string | null>(null);
  const [status, setStatus] = useState<SmartDirectStatus | null>(null);
  const [customSni, setCustomSni] = useState('');
  const [sniResults, setSniResults] = useState<SNIProbeResult[]>([]);
  const [bestSni, setBestSni] = useState('aws.amazon.com');
  const [category, setCategory] = useState<string>('all');
  const [showSniTable, setShowSniTable] = useState(false);

  const [clientEmail, setClientEmail] = useState('');
  const [quotaGB, setQuotaGB] = useState<number>(0);
  const [expiryDays, setExpiryDays] = useState<number>(30);
  const [drafts, setDrafts] = useState<Record<string, CardDraft>>({});
  const [createdResult, setCreatedResult] = useState<SmartDirectApplyResult | null>(null);
  const [setupMode, setSetupMode] = useState<'direct' | 'bridge'>('direct');
  const [iranHost, setIranHost] = useState('');
  const [iranSshPort, setIranSshPort] = useState<number>(22);
  const [iranSshUser, setIranSshUser] = useState('root');
  const [iranSshPass, setIranSshPass] = useState('');
  const [tunnelLink, setTunnelLink] = useState('');
  const [tunnelStatusMsg, setTunnelStatusMsg] = useState('');

  const initDrafts = useCallback((profiles: SmartDirectProfile[], port: number, sni: string) => {
    setDrafts((prev) => {
      const next: Record<string, CardDraft> = {};
      profiles.forEach((p, idx) => {
        next[p.id] = prev[p.id] ?? {
          port: port + idx,
          sni: p.needsDomain ? '' : sni,
          remark: `${p.defaultRemark}-${port + idx}`,
        };
      });
      return next;
    });
  }, []);

  useEffect(() => {
    let active = true;
    smartDirectApi
      .status()
      .then((data) => {
        if (!active) return;
        setStatus(data);
        const initialSni = data.defaultSnis?.[0] || 'aws.amazon.com';
        setBestSni(initialSni);
        initDrafts(data.profiles || [], data.suggestedPort || 14443, initialSni);
      })
      .catch((err) => {
        if (!active) return;
        messageApi.error(err instanceof Error ? err.message : 'Failed to load Smart Direct status');
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [initDrafts, messageApi]);

  const applySniToRealityCards = (sni: string) => {
    setBestSni(sni);
    setDrafts((prev) => {
      const next = { ...prev };
      (status?.profiles || []).forEach((p) => {
        if (p.security === 'reality' && next[p.id]) {
          next[p.id] = { ...next[p.id], sni };
        }
      });
      return next;
    });
  };

  const handleScan = async () => {
    setScanning(true);
    try {
      const res = await smartDirectApi.scan(customSni.trim() || undefined);
      setSniResults(res.results || []);
      setShowSniTable(true);
      if (res.bestSni) {
        applySniToRealityCards(res.bestSni);
      }
      if (status) {
        setStatus({
          ...status,
          publicIp: res.publicIp || status.publicIp,
          suggestedPort: res.suggestedPort || status.suggestedPort,
          tcpCongestion: res.tcpCongestion || status.tcpCongestion,
        });
      }
      messageApi.success(`SNI scan complete — best match: ${res.bestSni}`);
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'SNI scan failed');
    } finally {
      setScanning(false);
    }
  };

  const updateDraft = (id: string, patch: Partial<CardDraft>) => {
    setDrafts((prev) => ({
      ...prev,
      [id]: { ...prev[id], ...patch },
    }));
  };

  const handleApply = async (profile: SmartDirectProfile) => {
    const draft = drafts[profile.id];
    if (!draft) return;
    setApplyingId(profile.id);
    try {
      const result = await smartDirectApi.apply({
        profileId: profile.id,
        port: draft.port,
        sni: draft.sni.trim() || bestSni,
        remark: draft.remark.trim() || `${profile.defaultRemark}-${draft.port}`,
        clientEmail: clientEmail.trim() || undefined,
        quotaGB: quotaGB > 0 ? quotaGB : 0,
        expiryDays: expiryDays > 0 ? expiryDays : 0,
        serverHost: status?.publicIp || undefined,
      });
      setCreatedResult(result);
      setTunnelLink('');
      setTunnelStatusMsg('');
      if (setupMode === 'bridge' && iranHost.trim()) {
        const replaced = replaceLinkHost(result.shareLink, iranHost.trim());
        setTunnelLink(replaced);
        if (iranSshPass) {
          try {
            const dep = await overTunApi.deploy({
              name: `SD-${result.remark}`,
              bridgeHost: iranHost.trim(),
              foreignHost: status?.publicIp || window.location.hostname,
              sshPort: iranSshPort || 22,
              sshUser: iranSshUser.trim() || 'root',
              sshPassword: iranSshPass,
              tunnelPort: 7000,
              forwardPorts: String(result.port),
            });
            setTunnelStatusMsg(`Auto-tunnel active!\n${dep.output}`);
            setIranSshPass('');
            messageApi.success('Foreign inbound + Iran tunnel deployed!');
          } catch (depErr) {
            const msg = depErr instanceof Error ? depErr.message : 'Auto-deploy unavailable';
            setTunnelStatusMsg(`Auto-deploy note: ${msg}`);
            messageApi.warning(`Inbound created! Tunnel step: ${msg}`);
          }
        } else {
          setTunnelStatusMsg(
            'Enter the Iran server SSH password to auto-deploy, or copy this tunnel link after connecting Over-Tun.',
          );
          messageApi.success(`Created ${result.remark} on port ${result.port}`);
        }
      } else {
        messageApi.success(`Created ${result.remark} on port ${result.port}`);
      }
      // Bump draft port so a second click never collides with the port just created.
      updateDraft(profile.id, {
        port: draft.port + 10 <= 65535 ? draft.port + 10 : draft.port + 1,
        remark: `${profile.defaultRemark}-${draft.port + 10 <= 65535 ? draft.port + 10 : draft.port + 1}`,
      });
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Failed to create inbound');
    } finally {
      setApplyingId(null);
    }
  };

  const copyText = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      messageApi.success(`${label} copied`);
    } catch {
      messageApi.error(`Unable to copy ${label}`);
    }
  };

  const filteredProfiles = useMemo(() => {
    const all = status?.profiles || [];
    if (category === 'all') return all;
    return all.filter((p) => p.category === category);
  }, [status, category]);

  const bestLatency = useMemo(() => {
    const match = sniResults.find((r) => r.host === bestSni && r.ok);
    return match ? `${match.latencyMs}ms` : null;
  }, [sniResults, bestSni]);

  const sniColumns = [
    {
      title: 'SNI Host',
      dataIndex: 'host',
      key: 'host',
      render: (host: string, row: SNIProbeResult) => (
        <span>
          <Typography.Text code>{host}</Typography.Text>{' '}
          {row.host === bestSni && row.ok ? <Tag color="gold">Best</Tag> : null}
        </span>
      ),
    },
    {
      title: 'Status',
      dataIndex: 'ok',
      key: 'ok',
      render: (ok: boolean, row: SNIProbeResult) =>
        ok ? <Tag color="green">OK</Tag> : <Tag color="red">{row.error || 'Failed'}</Tag>,
    },
    {
      title: 'Latency',
      dataIndex: 'latencyMs',
      key: 'latencyMs',
      render: (ms: number, row: SNIProbeResult) => (row.ok ? `${ms} ms` : '—'),
    },
    {
      title: 'TLS / ALPN',
      key: 'tls',
      render: (_: unknown, row: SNIProbeResult) =>
        row.ok ? (
          <span>
            <Tag color={row.tlsVersion === 'TLS 1.3' ? 'cyan' : 'default'}>{row.tlsVersion}</Tag>
            <Tag color={row.alpn === 'h2' ? 'blue' : 'default'}>{row.alpn}</Tag>
          </span>
        ) : (
          '—'
        ),
    },
    {
      title: 'Score',
      dataIndex: 'score',
      key: 'score',
      render: (score: number, row: SNIProbeResult) => (row.ok ? `${score}/100` : '—'),
    },
    {
      title: 'Action',
      key: 'action',
      render: (_: unknown, row: SNIProbeResult) =>
        row.ok ? (
          <Button
            size="small"
            type={row.host === bestSni ? 'primary' : 'default'}
            onClick={() => {
              applySniToRealityCards(row.host);
              messageApi.success(`Applied ${row.host} to Reality cards`);
            }}
          >
            Use SNI
          </Button>
        ) : null,
    },
  ];

  return (
    <div className={`sd-page ${isDark ? 'is-dark' : ''}`}>
      {contextHolder}

      <section className="sd-hero">
        <div className="sd-hero-top">
          <div className="sd-title-group">
            <div className="sd-icon-badge">
              <ThunderboltOutlined aria-hidden />
            </div>
            <div>
              <h1 className="sd-hero-title">Smart Direct Connection</h1>
              <p className="sd-hero-sub">
                Live TLS 1.3 / ALPN h2 SNI scanner &amp; one-click Inbound + Client + Share Link
                generator
              </p>
            </div>
          </div>

          <div className="sd-scan-controls">
            <Input
              aria-label="Custom SNI hostname"
              value={customSni}
              onChange={(e) => setCustomSni(e.target.value)}
              placeholder="Custom SNI (e.g. dl.google.com)"
              prefix={<GlobalOutlined aria-hidden />}
              style={{ width: 240 }}
              onPressEnter={() => void handleScan()}
            />
            <Button
              type="primary"
              icon={<RadarChartOutlined aria-hidden />}
              loading={scanning}
              onClick={() => void handleScan()}
            >
              {scanning ? 'Scanning...' : 'Scan SNIs'}
            </Button>
          </div>
        </div>

        <div className="sd-pills">
          <span className="sd-pill">
            Server IP: <strong>{status?.publicIp || 'Auto'}</strong>
          </span>
          <span className="sd-pill sd-pill-sni">
            Best SNI: <strong>{bestSni}</strong>
            {bestLatency ? ` · ${bestLatency}` : ''}
          </span>
          <span className="sd-pill">
            Suggested Port: <strong>{status?.suggestedPort || 14443}</strong>
          </span>
          <span className={`sd-pill ${status?.tcpCongestion === 'bbr' ? 'sd-pill-ok' : ''}`}>
            TCP: <strong>{status?.tcpCongestion || 'unknown'}</strong>
          </span>
          <span className={`sd-pill ${status?.hasPanelTls ? 'sd-pill-ok' : ''}`}>
            Panel TLS: <strong>{status?.hasPanelTls ? 'Active' : 'Off'}</strong>
          </span>
        </div>
      </section>

      <div className="sd-toolbar">
        <Segmented
          value={category}
          onChange={(v) => setCategory(String(v))}
          options={Object.entries(CATEGORY_LABELS).map(([value, label]) => ({ value, label }))}
        />
        <Button onClick={() => setShowSniTable((v) => !v)} disabled={sniResults.length === 0}>
          {showSniTable ? 'Hide SNI Results' : `Show SNI Results (${sniResults.length})`}
        </Button>
      </div>

      <div className="sd-client-defaults">
        <Segmented
          value={setupMode}
          onChange={(v) => setSetupMode(v as 'direct' | 'bridge')}
          options={[
            { label: 'Direct (Foreign Only)', value: 'direct' },
            { label: 'Foreign + Iran Tunnel (1-Click)', value: 'bridge' },
          ]}
        />
        <Typography.Text strong style={{ marginInlineEnd: 4 }}>
          Client Defaults:
        </Typography.Text>
        <Input
          aria-label="Default client name"
          placeholder="Client name (auto if empty)"
          value={clientEmail}
          onChange={(e) => setClientEmail(e.target.value)}
          style={{ width: 200 }}
        />
        <InputNumber
          aria-label="Default quota in GB"
          min={0}
          max={100000}
          value={quotaGB}
          onChange={(v) => setQuotaGB(Number(v) || 0)}
          addonAfter="GB (0=∞)"
          style={{ width: 165 }}
        />
        <InputNumber
          aria-label="Default expiry in days"
          min={0}
          max={3650}
          value={expiryDays}
          onChange={(v) => setExpiryDays(Number(v) || 0)}
          addonAfter="days"
          style={{ width: 135 }}
        />
      </div>

      {setupMode === 'bridge' && (
        <div
          className="sd-client-defaults"
          style={{
            borderColor: 'rgba(16, 185, 129, 0.45)',
            background: 'rgba(16, 185, 129, 0.08)',
          }}
        >
          <Typography.Text strong style={{ color: '#34d399' }}>
            Iran Bridge Server:
          </Typography.Text>
          <Input
            aria-label="Iran server IP"
            placeholder="Iran IP (e.g. 185.19.33.48)"
            value={iranHost}
            onChange={(e) => setIranHost(e.target.value)}
            style={{ width: 200 }}
          />
          <InputNumber
            aria-label="Iran SSH port"
            min={1}
            max={65535}
            value={iranSshPort}
            onChange={(v) => setIranSshPort(Number(v) || 22)}
            addonAfter="SSH"
            style={{ width: 120 }}
          />
          <Input
            aria-label="Iran SSH username"
            placeholder="root"
            value={iranSshUser}
            onChange={(e) => setIranSshUser(e.target.value)}
            style={{ width: 110 }}
          />
          <Input.Password
            aria-label="Iran SSH password"
            placeholder="Password (never saved)"
            value={iranSshPass}
            onChange={(e) => setIranSshPass(e.target.value)}
            style={{ width: 200 }}
          />
        </div>
      )}

      {showSniTable && sniResults.length > 0 && (
        <div className="sd-sni-panel">
          <Table<SNIProbeResult>
            rowKey="host"
            dataSource={sniResults}
            columns={sniColumns}
            pagination={false}
            size="small"
          />
        </div>
      )}

      {loading ? (
        <div style={{ textAlign: 'center', padding: 48 }}>
          <Spin size="large" />
        </div>
      ) : (
        <div className="sd-grid">
          {filteredProfiles.map((profile) => {
            const draft = drafts[profile.id] || {
              port: status?.suggestedPort || 14443,
              sni: profile.needsDomain ? '' : bestSni,
              remark: profile.defaultRemark,
            };
            return (
              <article
                key={profile.id}
                className={`sd-card ${profile.recommended ? 'is-recommended' : ''}`}
              >
                <div className="sd-card-head">
                  <span className="sd-score-badge">{profile.score}/100</span>
                  <div style={{ display: 'flex', gap: 6 }}>
                    {profile.recommended && <Tag color="gold">Recommended</Tag>}
                    <Tag color={profile.category === 'cdn' ? 'blue' : 'orange'}>
                      {CATEGORY_LABELS[profile.category] || profile.category}
                    </Tag>
                  </div>
                </div>

                <div>
                  <h2 className="sd-card-name">{profile.name}</h2>
                  <p className="sd-card-desc">{profile.description}</p>
                </div>

                <div className="sd-metrics">
                  <div className="sd-metric">
                    <span>Download</span>
                    <strong>{profile.downloadScore}%</strong>
                    <Progress
                      percent={profile.downloadScore}
                      showInfo={false}
                      size="small"
                      strokeColor="#ff6b00"
                    />
                  </div>
                  <div className="sd-metric">
                    <span>Upload</span>
                    <strong>{profile.uploadScore}%</strong>
                    <Progress
                      percent={profile.uploadScore}
                      showInfo={false}
                      size="small"
                      strokeColor="#ffd000"
                    />
                  </div>
                  <div className="sd-metric">
                    <span>Ping</span>
                    <strong>{PING_TEXT[profile.pingLabel] || profile.pingLabel}</strong>
                    <span style={{ opacity: 0.7 }}>{profile.transport.toUpperCase()}</span>
                  </div>
                </div>

                <div className="sd-inputs">
                  <div>
                    <span className="sd-field-label">Port</span>
                    <InputNumber
                      aria-label={`${profile.name} port`}
                      min={1}
                      max={65535}
                      value={draft.port}
                      onChange={(v) => updateDraft(profile.id, { port: Number(v) || 14443 })}
                      style={{ width: '100%' }}
                    />
                  </div>
                  <div>
                    <span className="sd-field-label">
                      {profile.needsDomain ? 'CDN Domain / Host' : 'SNI'}
                    </span>
                    <Input
                      aria-label={`${profile.name} ${profile.needsDomain ? 'CDN domain' : 'SNI'}`}
                      value={draft.sni}
                      placeholder={profile.needsDomain ? 'cdn.example.com' : bestSni}
                      onChange={(e) => updateDraft(profile.id, { sni: e.target.value })}
                    />
                  </div>
                </div>

                <div>
                  <span className="sd-field-label">Remark</span>
                  <Input
                    aria-label={`${profile.name} remark`}
                    value={draft.remark}
                    onChange={(e) => updateDraft(profile.id, { remark: e.target.value })}
                  />
                </div>

                <Button
                  type="primary"
                  size="large"
                  icon={<PlusOutlined aria-hidden />}
                  loading={applyingId === profile.id}
                  className="sd-apply-btn"
                  onClick={() => void handleApply(profile)}
                >
                  Create Inbound + Client + Link
                </Button>
              </article>
            );
          })}
        </div>
      )}

      <Modal
        open={Boolean(createdResult)}
        onCancel={() => setCreatedResult(null)}
        title={
          <span>
            <CheckCircleOutlined aria-hidden style={{ color: '#52c41a', marginInlineEnd: 8 }} />
            Smart Direct Config Ready
          </span>
        }
        footer={[
          <Button
            key="copy-link"
            type="primary"
            icon={<CopyOutlined aria-hidden />}
            onClick={() => createdResult && void copyText(createdResult.shareLink, 'Share link')}
          >
            Copy Config Link
          </Button>,
          <Button
            key="copy-sub"
            icon={<RocketOutlined aria-hidden />}
            onClick={() => createdResult && void copyText(createdResult.subUrl, 'Subscription URL')}
          >
            Copy Sub URL
          </Button>,
          <Button key="close" onClick={() => setCreatedResult(null)}>
            Close
          </Button>,
        ]}
        width={620}
      >
        {createdResult && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <Descriptions bordered size="small" column={2}>
              <Descriptions.Item label="Inbound ID">{createdResult.inboundId}</Descriptions.Item>
              <Descriptions.Item label="Protocol">
                {createdResult.protocol.toUpperCase()} / {createdResult.transport.toUpperCase()}
              </Descriptions.Item>
              <Descriptions.Item label="Port">{createdResult.port}</Descriptions.Item>
              <Descriptions.Item label="TLS / Security">{createdResult.tlsMode}</Descriptions.Item>
              <Descriptions.Item label="SNI">{createdResult.sni}</Descriptions.Item>
              <Descriptions.Item label="Client">{createdResult.clientEmail}</Descriptions.Item>
            </Descriptions>

            <div className="sd-qr-wrap">
              <QRCode value={tunnelLink || createdResult.shareLink} size={180} bordered={false} />
            </div>

            {tunnelLink && (
              <div>
                <Typography.Text strong style={{ color: '#34d399' }}>
                  Iran Tunnel Link (Give this to customers):
                </Typography.Text>
                <div className="sd-result-link">{tunnelLink}</div>
                <Button
                  size="small"
                  type="primary"
                  style={{ marginTop: 6 }}
                  icon={<CopyOutlined aria-hidden />}
                  onClick={() => void copyText(tunnelLink, 'Iran tunnel link')}
                >
                  Copy Iran Tunnel Link
                </Button>
              </div>
            )}

            {tunnelStatusMsg && (
              <pre
                style={{
                  margin: 0,
                  padding: 10,
                  borderRadius: 8,
                  background: '#0d1016',
                  color: '#a7f3d0',
                  fontSize: 11,
                  whiteSpace: 'pre-wrap',
                }}
              >
                {tunnelStatusMsg}
              </pre>
            )}

            <div>
              <Typography.Text strong>Foreign Direct Link:</Typography.Text>
              <div className="sd-result-link">{createdResult.shareLink}</div>
            </div>

            <div>
              <Typography.Text strong>Subscription URL:</Typography.Text>
              <div className="sd-result-link">{createdResult.subUrl}</div>
            </div>

            {createdResult.needsRestart && (
              <Tag color="gold">Xray hot-reload queued automatically (applies within seconds).</Tag>
            )}
          </div>
        )}
      </Modal>
    </div>
  );
}
