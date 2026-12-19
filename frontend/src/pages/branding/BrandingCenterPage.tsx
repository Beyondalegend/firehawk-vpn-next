import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Input,
  Segmented,
  Spin,
  Tabs,
  Tag,
  Typography,
  Upload,
  message,
} from 'antd';
import {
  BgColorsOutlined,
  CustomerServiceOutlined,
  GlobalOutlined,
  SafetyCertificateOutlined,
  SaveOutlined,
  UploadOutlined,
} from '@ant-design/icons';
import type { UploadProps } from 'antd';

import firehawkMark from '@/assets/firehawk-mark.png';
import { useTheme } from '@/hooks/useTheme';
import {
  brandingApi,
  type BrandDomains,
  type BrandingOverview,
  type CertStatus,
  type ShopBranding,
} from '@/api/branding';
import './BrandingCenterPage.css';

function renderCertTag(cert?: CertStatus) {
  if (!cert || !cert.configured) return <Tag color="default">No SSL</Tag>;
  if (cert.error) return <Tag color="red">Error</Tag>;
  const days = cert.daysLeft ?? 0;
  return <Tag color={days <= 3 ? 'red' : days <= 10 ? 'gold' : 'green'}>Active · {days}d left</Tag>;
}

export default function BrandingCenterPage() {
  const { isDark } = useTheme();
  const [messageApi, contextHolder] = message.useMessage();
  const [loading, setLoading] = useState(true);
  const [savingShop, setSavingShop] = useState(false);
  const [savingDomains, setSavingDomains] = useState(false);
  const [issuingRole, setIssuingRole] = useState<string | null>(null);
  const [overview, setOverview] = useState<BrandingOverview | null>(null);
  const [sslOutput, setSslOutput] = useState('');
  const [previewMode, setPreviewMode] = useState<'desktop' | 'mobile'>('desktop');

  const [shop, setShop] = useState<ShopBranding>({
    title: '',
    announce: '',
    supportUrl: '',
    logo: '',
    accentColor: '#ff6b00',
  });
  const [domains, setDomains] = useState<BrandDomains>({
    panel: '',
    sub: '',
    reseller: '',
  });

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const data = await brandingApi.get();
      setOverview(data);
      setShop(data.branding);
      setDomains(data.domains);
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Failed to load branding center');
    } finally {
      setLoading(false);
    }
  }, [messageApi]);

  useEffect(() => {
    let active = true;
    brandingApi
      .get()
      .then((data) => {
        if (!active) return;
        setOverview(data);
        setShop(data.branding);
        setDomains(data.domains);
      })
      .catch((err) => {
        if (!active) return;
        messageApi.error(err instanceof Error ? err.message : 'Failed to load branding center');
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [messageApi]);

  const handleSaveShop = async () => {
    setSavingShop(true);
    try {
      const saved = await brandingApi.saveShop(shop);
      setShop(saved);
      messageApi.success('Shop branding saved — subscription pages updated live.');
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Failed to save branding');
    } finally {
      setSavingShop(false);
    }
  };

  const handleSaveDomains = async () => {
    setSavingDomains(true);
    try {
      const saved = await brandingApi.saveDomains(domains);
      setDomains(saved);
      messageApi.success('Domains saved.');
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Failed to save domains');
    } finally {
      setSavingDomains(false);
    }
  };

  const handleIssueSSL = async (role: 'panel' | 'sub' | 'reseller') => {
    const domain = domains[role].trim();
    if (!domain) {
      messageApi.warning(`Enter a domain or IP for ${role} first.`);
      return;
    }
    setIssuingRole(role);
    setSslOutput(`Requesting SSL certificate for ${role}: ${domain}...\n`);
    try {
      const saved = await brandingApi.saveDomains(domains);
      setDomains(saved);
      const res = await brandingApi.issueSSL(role, domain);
      setSslOutput((prev) => `${prev}${res.output || 'Certificate issued successfully.'}\n`);
      messageApi.success(`SSL issued for ${domain}`);
      void load();
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'SSL issuance failed';
      setSslOutput((prev) => `${prev}ERROR: ${msg}\n`);
      messageApi.error(msg);
    } finally {
      setIssuingRole(null);
    }
  };

  const beforeLogoUpload: UploadProps['beforeUpload'] = (file) => {
    const allowed = ['image/png', 'image/jpeg', 'image/webp'];
    if (!allowed.includes(file.type)) {
      messageApi.error('Only PNG, JPEG, or WebP logos are allowed (SVG is disabled for security).');
      return Upload.LIST_IGNORE;
    }
    if (file.size > 256 * 1024) {
      messageApi.error('Logo must be 256 KB or smaller.');
      return Upload.LIST_IGNORE;
    }
    const reader = new FileReader();
    reader.onload = () => {
      if (typeof reader.result === 'string') {
        setShop((prev) => ({ ...prev, logo: reader.result as string }));
      }
    };
    reader.readAsDataURL(file);
    return false;
  };

  const effectiveLogo = shop.logo || firehawkMark;
  const effectiveColor = /^#[0-9a-fA-F]{6}$/.test(shop.accentColor) ? shop.accentColor : '#ff6b00';

  if (loading) {
    return (
      <div className="br-page" style={{ alignItems: 'center', padding: 64 }}>
        {contextHolder}
        <Spin size="large" />
      </div>
    );
  }

  return (
    <div className={`br-page ${isDark ? 'is-dark' : ''}`}>
      {contextHolder}

      <section className="br-hero">
        <div>
          <Typography.Title level={4} style={{ margin: 0 }}>
            <GlobalOutlined aria-hidden style={{ marginInlineEnd: 8, color: '#ff6b00' }} />
            Domains, SSL &amp; Shop Branding Center
          </Typography.Title>
          <Typography.Text type="secondary">
            Manage panel/subscription domains, issue SSL certificates via scoped helper, and preview
            your live shop subscription page.
          </Typography.Text>
        </div>
        <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
          <Tag color="cyan">Server IP: {overview?.publicIp || 'Auto'}</Tag>
          <Tag color={overview?.sslHelperAvailable ? 'green' : 'gold'}>
            SSL Helper: {overview?.sslHelperAvailable ? 'Connected' : 'SSH CLI Mode'}
          </Tag>
        </div>
      </section>

      <Tabs
        defaultActiveKey="domains"
        items={[
          {
            key: 'domains',
            label: (
              <span>
                <SafetyCertificateOutlined aria-hidden /> Domains &amp; SSL
              </span>
            ),
            children: (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
                {!overview?.sslHelperAvailable && (
                  <Alert
                    type="info"
                    showIcon
                    title="Direct in-panel SSL issuance requires the scoped root helper"
                    description="Because Firehawk runs as the non-root `firehawk` account for security, enable `firehawk-net-helper` on the VPS or run `sudo firehawk-vpn-cli ssl` over SSH to issue/renew certificates."
                  />
                )}

                <div className="br-domain-grid">
                  {(
                    [
                      {
                        key: 'panel' as const,
                        title: 'Main Panel Domain',
                        placeholder: 'panel.yourdomain.com',
                        cert: overview?.panelCert,
                      },
                      {
                        key: 'sub' as const,
                        title: 'Subscription Domain',
                        placeholder: 'sub.yourdomain.com',
                        cert: overview?.subCert,
                      },
                      {
                        key: 'reseller' as const,
                        title: 'Reseller Portal Domain',
                        placeholder: 'reseller.yourdomain.com',
                        cert: overview?.panelCert,
                      },
                    ] as const
                  ).map((item) => (
                    <div key={item.key} className="br-card">
                      <div style={{ display: 'flex', justifyContent: 'space-between' }}>
                        <Typography.Text strong>{item.title}</Typography.Text>
                        {renderCertTag(item.cert)}
                      </div>
                      <Input
                        aria-label={item.title}
                        value={domains[item.key]}
                        placeholder={item.placeholder}
                        onChange={(e) =>
                          setDomains((prev) => ({ ...prev, [item.key]: e.target.value }))
                        }
                      />
                      {item.cert?.subject && (
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          CN: {item.cert.subject} · Issuer: {item.cert.issuer || '—'}
                        </Typography.Text>
                      )}
                      <Button
                        type="primary"
                        icon={<SafetyCertificateOutlined aria-hidden />}
                        loading={issuingRole === item.key}
                        onClick={() => void handleIssueSSL(item.key)}
                      >
                        Save &amp; Issue SSL
                      </Button>
                    </div>
                  ))}
                </div>

                <div>
                  <Button
                    icon={<SaveOutlined aria-hidden />}
                    loading={savingDomains}
                    onClick={() => void handleSaveDomains()}
                  >
                    Save Domain Names Only
                  </Button>
                </div>

                <div>
                  <Typography.Text strong>SSL Helper Output</Typography.Text>
                  <div className="br-console">
                    {sslOutput || 'Ready. Click "Save & Issue SSL" on any domain card.'}
                  </div>
                </div>
              </div>
            ),
          },
          {
            key: 'shop',
            label: (
              <span>
                <BgColorsOutlined aria-hidden /> Shop Logo &amp; Sub Simulator
              </span>
            ),
            children: (
              <div className="br-shop-layout">
                <div className="br-card">
                  <Typography.Title level={5} style={{ margin: 0 }}>
                    Shop Branding Settings
                  </Typography.Title>

                  <div>
                    <Typography.Text strong>Shop Title</Typography.Text>
                    <Input
                      aria-label="Shop Title"
                      value={shop.title}
                      placeholder="Firehawk VPN"
                      onChange={(e) => setShop((prev) => ({ ...prev, title: e.target.value }))}
                    />
                  </div>

                  <div>
                    <Typography.Text strong>Announcement / Banner Text</Typography.Text>
                    <Input.TextArea
                      aria-label="Announcement text"
                      rows={3}
                      value={shop.announce}
                      placeholder="Welcome! Tap to copy your subscription link."
                      onChange={(e) => setShop((prev) => ({ ...prev, announce: e.target.value }))}
                    />
                  </div>

                  <div>
                    <Typography.Text strong>Support Link (Telegram / Website)</Typography.Text>
                    <Input
                      aria-label="Support link"
                      value={shop.supportUrl}
                      placeholder="https://t.me/Firehawkvpn_bot"
                      prefix={<CustomerServiceOutlined aria-hidden />}
                      onChange={(e) => setShop((prev) => ({ ...prev, supportUrl: e.target.value }))}
                    />
                  </div>

                  <div>
                    <Typography.Text strong>Accent Color (Hex)</Typography.Text>
                    <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
                      <Input
                        aria-label="Accent color picker"
                        type="color"
                        value={effectiveColor}
                        onChange={(e) =>
                          setShop((prev) => ({ ...prev, accentColor: e.target.value }))
                        }
                        style={{ width: 52, padding: 2 }}
                      />
                      <Input
                        aria-label="Accent color hex"
                        value={shop.accentColor}
                        placeholder="#ff6b00"
                        onChange={(e) =>
                          setShop((prev) => ({ ...prev, accentColor: e.target.value }))
                        }
                      />
                    </div>
                  </div>

                  <div>
                    <Typography.Text strong>Shop Logo (PNG/JPEG/WebP, max 256 KB)</Typography.Text>
                    <div style={{ display: 'flex', gap: 8, marginTop: 6, flexWrap: 'wrap' }}>
                      <Upload
                        showUploadList={false}
                        accept="image/png,image/jpeg,image/webp"
                        beforeUpload={beforeLogoUpload}
                      >
                        <Button icon={<UploadOutlined aria-hidden />}>Upload Logo</Button>
                      </Upload>
                      {shop.logo && (
                        <Button danger onClick={() => setShop((prev) => ({ ...prev, logo: '' }))}>
                          Reset to Default
                        </Button>
                      )}
                    </div>
                    <Input
                      aria-label="Shop logo URL"
                      style={{ marginTop: 8 }}
                      value={shop.logo}
                      placeholder="Or paste https://... logo URL"
                      onChange={(e) => setShop((prev) => ({ ...prev, logo: e.target.value }))}
                    />
                  </div>

                  <Button
                    type="primary"
                    size="large"
                    icon={<SaveOutlined aria-hidden />}
                    loading={savingShop}
                    onClick={() => void handleSaveShop()}
                  >
                    Save Shop Branding
                  </Button>
                </div>

                <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                    }}
                  >
                    <Typography.Text strong>Live Subscription Simulator</Typography.Text>
                    <Segmented
                      size="small"
                      value={previewMode}
                      onChange={(v) => setPreviewMode(v as 'desktop' | 'mobile')}
                      options={[
                        { label: 'Desktop', value: 'desktop' },
                        { label: 'Mobile', value: 'mobile' },
                      ]}
                    />
                  </div>

                  <div className={`br-sim-frame ${previewMode === 'mobile' ? 'is-mobile' : ''}`}>
                    <div className="br-sim-header">
                      <img src={effectiveLogo} alt="Shop logo preview" className="br-sim-logo" />
                      <div>
                        <div style={{ fontWeight: 700, fontSize: 16 }}>
                          {shop.title || 'Firehawk VPN'}
                        </div>
                        <div style={{ fontSize: 12, opacity: 0.7 }}>demo-user · 30d left</div>
                      </div>
                    </div>

                    {shop.announce && (
                      <div
                        style={{
                          padding: '8px 12px',
                          borderRadius: 10,
                          fontSize: 12,
                          background: 'rgba(255,255,255,0.08)',
                          borderInlineStart: `3px solid ${effectiveColor}`,
                        }}
                      >
                        {shop.announce}
                      </div>
                    )}

                    <div>
                      <div
                        style={{
                          display: 'flex',
                          justifyContent: 'space-between',
                          fontSize: 12,
                          marginBottom: 6,
                        }}
                      >
                        <span>32 GB / 50 GB used</span>
                        <span style={{ color: effectiveColor }}>Active</span>
                      </div>
                      <div className="br-sim-bar">
                        <div className="br-sim-bar-fill" style={{ background: effectiveColor }} />
                      </div>
                    </div>

                    <div className="br-sim-btn" style={{ background: effectiveColor }}>
                      Copy Subscription Link
                    </div>

                    {shop.supportUrl && (
                      <div style={{ textAlign: 'center', fontSize: 12, opacity: 0.85 }}>
                        <CustomerServiceOutlined aria-hidden style={{ marginInlineEnd: 6 }} />
                        Support: {shop.supportUrl}
                      </div>
                    )}
                  </div>
                </div>
              </div>
            ),
          },
        ]}
      />
    </div>
  );
}
