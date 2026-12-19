import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Card,
  Col,
  Descriptions,
  Form,
  Input,
  InputNumber,
  Layout,
  Modal,
  Popconfirm,
  Row,
  Select,
  Space,
  Spin,
  Statistic,
  Table,
  Tabs,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  DesktopOutlined,
  LockOutlined,
  LogoutOutlined,
  MoonFilled,
  MoonOutlined,
  PlusOutlined,
  ReloadOutlined,
  SunOutlined,
  UserOutlined,
} from '@ant-design/icons';

import {
  ResellerApiError,
  formatBytes,
  formatMoney,
  resellerPortalApi,
  type AllowedInboundView,
  type ResellerClientView,
  type ResellerLedgerEntry,
  type ResellerOperation,
  type ResellerRecord,
  type ResellerStats,
} from '@/api/reseller';
import firehawkCrest from '@/assets/firehawk-crest.png';
import { selectTagRender } from '@/components/form/SelectTag';
import { useTheme } from '@/hooks/useTheme';
import { getLanguageDirection } from '@/i18n/react';
import { useTranslation } from 'react-i18next';
import '@/styles/page-shell.css';
import '@/pages/login/LoginPage.css';

export default function ResellerPortalPage() {
  const { i18n } = useTranslation();
  const { mode, isDark, isUltra, cycleTheme } = useTheme();
  const [messageApi, contextHolder] = message.useMessage();
  const direction = getLanguageDirection(i18n.language);

  const [checking, setChecking] = useState(true);
  const [me, setMe] = useState<ResellerRecord | null>(null);
  const [stats, setStats] = useState<ResellerStats | null>(null);
  const [inbounds, setInbounds] = useState<AllowedInboundView[]>([]);
  const [clients, setClients] = useState<ResellerClientView[]>([]);
  const [ledger, setLedger] = useState<ResellerLedgerEntry[]>([]);
  const [operations, setOperations] = useState<ResellerOperation[]>([]);

  const [loginBusy, setLoginBusy] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [renewTarget, setRenewTarget] = useState<ResellerClientView | null>(null);
  const [createForm] = Form.useForm<{
    email: string;
    inboundIds: number[];
    quotaGB: number;
    months: number;
    comment?: string;
  }>();
  const [renewForm] = Form.useForm<{ addMonths: number; addQuotaGB: number }>();

  const handleAuthError = useCallback(
    (err: unknown) => {
      if (err instanceof ResellerApiError && err.status === 401) {
        setMe(null);
        setStats(null);
        setClients([]);
        setLedger([]);
        messageApi.warning('Session expired or account suspended. Please sign in again.');
        return true;
      }
      return false;
    },
    [messageApi],
  );

  const loadDashboard = useCallback(async () => {
    try {
      const [profile, st, inbs, cl, lg, ops] = await Promise.all([
        resellerPortalApi.me(),
        resellerPortalApi.stats(),
        resellerPortalApi.inbounds(),
        resellerPortalApi.clients(),
        resellerPortalApi.ledger(),
        resellerPortalApi.operations(),
      ]);
      setMe(profile);
      setStats(st);
      setInbounds(Array.isArray(inbs) ? inbs : []);
      setClients(Array.isArray(cl) ? cl : []);
      setLedger(Array.isArray(lg) ? lg : []);
      setOperations(Array.isArray(ops) ? ops : []);
    } catch (err) {
      if (!handleAuthError(err)) {
        messageApi.error(err instanceof Error ? err.message : 'Failed to load portal data');
      }
    }
  }, [handleAuthError, messageApi]);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const profile = await resellerPortalApi.me();
        if (!cancelled) {
          setMe(profile);
          await loadDashboard();
        }
      } catch {
        if (!cancelled) setMe(null);
      } finally {
        if (!cancelled) setChecking(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [loadDashboard]);

  const onLogin = async (values: { username: string; password: string }) => {
    setLoginBusy(true);
    try {
      await resellerPortalApi.login(values.username, values.password);
      await loadDashboard();
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Invalid credentials');
    } finally {
      setLoginBusy(false);
    }
  };

  const onLogout = async () => {
    try {
      await resellerPortalApi.logout();
    } finally {
      setMe(null);
      setStats(null);
      setClients([]);
      setLedger([]);
    }
  };

  const onCreateClient = async (values: {
    email: string;
    inboundIds: number[];
    quotaGB: number;
    months: number;
    comment?: string;
  }) => {
    try {
      const res = await resellerPortalApi.createClient({
        ...values,
        idempotencyKey: `create-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`,
      });
      if (res.runtimeSync === 'synced') {
        messageApi.success('Client created and synced with Xray runtime');
      } else {
        messageApi.info(`Client created; runtime sync is ${res.runtimeSync}`);
      }
      setCreateOpen(false);
      createForm.resetFields();
      await loadDashboard();
    } catch (err) {
      if (!handleAuthError(err)) {
        messageApi.error(err instanceof Error ? err.message : 'Create failed');
      }
    }
  };

  const onRenewClient = async (values: { addMonths: number; addQuotaGB: number }) => {
    if (!renewTarget) return;
    try {
      const res = await resellerPortalApi.renewClient(renewTarget.clientId, {
        ...values,
        idempotencyKey: `renew-${renewTarget.clientId}-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`,
      });
      messageApi.success(`Client renewed; runtime sync is ${res.runtimeSync}`);
      setRenewTarget(null);
      renewForm.resetFields();
      await loadDashboard();
    } catch (err) {
      if (!handleAuthError(err)) {
        messageApi.error(err instanceof Error ? err.message : 'Renew failed');
      }
    }
  };

  const themeIcon =
    mode === 'system' ? (
      <DesktopOutlined aria-hidden />
    ) : !isDark ? (
      <SunOutlined aria-hidden />
    ) : !isUltra ? (
      <MoonOutlined aria-hidden />
    ) : (
      <MoonFilled aria-hidden />
    );

  if (checking) {
    return (
      <Layout className={`login-app${isDark ? ' is-dark' : ''}`} dir={direction}>
        <Layout.Content className="login-wrapper">
          <Spin size="large" />
        </Layout.Content>
      </Layout>
    );
  }

  if (!me) {
    const loginClass = ['login-app', isDark && 'is-dark', isUltra && 'is-ultra']
      .filter(Boolean)
      .join(' ');
    return (
      <Layout className={loginClass} dir={direction}>
        {contextHolder}
        <Layout.Content className="login-content">
          <div className="login-toolbar">
            <Button
              shape="circle"
              size="large"
              className="login-toolbar-btn"
              aria-label="Toggle theme"
              icon={themeIcon}
              onClick={cycleTheme}
            />
          </div>
          <div className="login-wrapper">
            <div className="login-card">
              <div className="brand">
                <img
                  src={firehawkCrest}
                  alt="Firehawk VPN"
                  width={64}
                  height={64}
                  className="brand-crest"
                />
                <h1 className="brand-name">Firehawk VPN</h1>
                <span className="brand-accent" aria-hidden="true" />
              </div>
              <h2 className="welcome">Reseller Portal</h2>
              <Form layout="vertical" onFinish={(v) => void onLogin(v)}>
                <Form.Item name="username" label="Username" rules={[{ required: true }]}>
                  <Input
                    prefix={<UserOutlined aria-hidden />}
                    autoComplete="username"
                    size="large"
                  />
                </Form.Item>
                <Form.Item name="password" label="Password" rules={[{ required: true }]}>
                  <Input.Password
                    prefix={<LockOutlined aria-hidden />}
                    autoComplete="current-password"
                    size="large"
                  />
                </Form.Item>
                <Button type="primary" htmlType="submit" size="large" block loading={loginBusy}>
                  Sign In
                </Button>
              </Form>
            </div>
          </div>
        </Layout.Content>
      </Layout>
    );
  }

  const pageClass = ['resellers-page', isDark && 'is-dark', isUltra && 'is-ultra']
    .filter(Boolean)
    .join(' ');

  return (
    <Layout className={pageClass} dir={direction}>
      {contextHolder}
      <Layout.Content style={{ maxWidth: 1180, margin: '0 auto', padding: 24, width: '100%' }}>
        <Space direction="vertical" size={16} style={{ width: '100%' }}>
          <Row justify="space-between" align="middle" gutter={[12, 12]}>
            <Col>
              <Space>
                <img src={firehawkCrest} alt="Firehawk VPN" width={36} height={36} />
                <div>
                  <Typography.Title level={4} style={{ margin: 0 }}>
                    Firehawk VPN Reseller Portal
                  </Typography.Title>
                  <Typography.Text type="secondary">
                    {me.displayName || me.username}
                  </Typography.Text>
                </div>
              </Space>
            </Col>
            <Col>
              <Space>
                <Button aria-label="Toggle theme" icon={themeIcon} onClick={cycleTheme} />
                <Button icon={<ReloadOutlined aria-hidden />} onClick={() => void loadDashboard()}>
                  Refresh
                </Button>
                <Button icon={<LogoutOutlined aria-hidden />} onClick={() => void onLogout()}>
                  Sign Out
                </Button>
              </Space>
            </Col>
          </Row>

          <Alert
            type="info"
            showIcon
            title="Live runtime sync status enabled"
            description="Client changes flow through the trusted panel ClientService. Tags show actual runtime confirmation: synced, queued (waiting for Xray reload), or failed (available for reconciliation)."
          />

          <Row gutter={[12, 12]}>
            <Col xs={12} md={6}>
              <Card>
                <Statistic
                  title="Clients"
                  value={stats?.totalClients ?? 0}
                  suffix={me.maxClients > 0 ? `/ ${me.maxClients}` : ''}
                />
              </Card>
            </Col>
            <Col xs={12} md={6}>
              <Card>
                <Statistic title="Active Clients" value={stats?.activeClients ?? 0} />
              </Card>
            </Col>
            <Col xs={12} md={6}>
              <Card>
                <Statistic title="Traffic Used" value={formatBytes(stats?.trafficUsedBytes ?? 0)} />
              </Card>
            </Col>
            <Col xs={12} md={6}>
              <Card>
                <Statistic
                  title="Balance"
                  value={formatMoney(stats?.balanceCents ?? me.balanceCents, me.currency)}
                />
              </Card>
            </Col>
          </Row>

          <Card>
            <Tabs
              items={[
                {
                  key: 'clients',
                  label: 'Clients',
                  children: (
                    <>
                      <Space style={{ marginBottom: 12 }}>
                        <Button
                          type="primary"
                          icon={<PlusOutlined aria-hidden />}
                          onClick={() => setCreateOpen(true)}
                        >
                          New Client
                        </Button>
                      </Space>
                      <Table
                        rowKey="clientId"
                        dataSource={clients}
                        scroll={{ x: 760 }}
                        columns={[
                          { title: 'Email', dataIndex: 'email' },
                          {
                            title: 'Status',
                            render: (_, c) => (
                              <Space size={4}>
                                <Tag color={c.enable ? 'green' : 'red'}>
                                  {c.enable ? 'Enabled' : 'Disabled'}
                                </Tag>
                                <Tag
                                  color={
                                    c.syncState === 'synced'
                                      ? 'green'
                                      : c.syncState === 'failed'
                                        ? 'red'
                                        : 'gold'
                                  }
                                >
                                  {c.syncState || 'queued'}
                                </Tag>
                              </Space>
                            ),
                          },
                          {
                            title: 'Quota',
                            render: (_, c) =>
                              `${formatBytes(c.usedBytes)} / ${c.totalGB > 0 ? formatBytes(c.totalGB) : '∞'}`,
                          },
                          {
                            title: 'Expiry',
                            render: (_, c) =>
                              c.expiryTime > 0
                                ? new Date(c.expiryTime).toLocaleDateString()
                                : 'No expiry',
                          },
                          {
                            title: 'Actions',
                            render: (_, c) => (
                              <Space size={4}>
                                <Button
                                  size="small"
                                  onClick={() => {
                                    setRenewTarget(c);
                                    renewForm.setFieldsValue({
                                      addMonths: 1,
                                      addQuotaGB: 10,
                                    });
                                  }}
                                >
                                  Renew
                                </Button>
                                <Button
                                  size="small"
                                  onClick={() =>
                                    void (async () => {
                                      try {
                                        if (c.enable) {
                                          await resellerPortalApi.suspendClient(c.clientId);
                                        } else {
                                          await resellerPortalApi.restoreClient(c.clientId);
                                        }
                                        await loadDashboard();
                                      } catch (err) {
                                        if (!handleAuthError(err)) {
                                          messageApi.error(
                                            err instanceof Error ? err.message : 'Action failed',
                                          );
                                        }
                                      }
                                    })()
                                  }
                                >
                                  {c.enable ? 'Suspend' : 'Restore'}
                                </Button>
                                <Popconfirm
                                  title={`Delete ${c.email}?`}
                                  onConfirm={() =>
                                    void (async () => {
                                      try {
                                        await resellerPortalApi.deleteClient(c.clientId);
                                        await loadDashboard();
                                      } catch (err) {
                                        if (!handleAuthError(err)) {
                                          messageApi.error(
                                            err instanceof Error ? err.message : 'Delete failed',
                                          );
                                        }
                                      }
                                    })()
                                  }
                                >
                                  <Button size="small" danger>
                                    Delete
                                  </Button>
                                </Popconfirm>
                              </Space>
                            ),
                          },
                        ]}
                      />
                    </>
                  ),
                },
                {
                  key: 'operations',
                  label: 'Sync Operations',
                  children: (
                    <Table
                      rowKey="id"
                      dataSource={operations}
                      columns={[
                        { title: 'Type', dataIndex: 'opType' },
                        { title: 'Client', dataIndex: 'clientEmail' },
                        { title: 'Finance', dataIndex: 'financialState' },
                        {
                          title: 'Runtime',
                          render: (_, op) => (
                            <Space wrap size={4}>
                              <Tag
                                color={
                                  op.runtimeState === 'synced'
                                    ? 'green'
                                    : op.runtimeState === 'failed'
                                      ? 'red'
                                      : 'gold'
                                }
                              >
                                {op.runtimeState}
                              </Tag>
                              {op.targets?.map((t) => (
                                <Tag
                                  key={`${t.targetKind}-${t.nodeId}`}
                                  color={
                                    t.state === 'synced'
                                      ? 'green'
                                      : t.state === 'failed'
                                        ? 'red'
                                        : 'gold'
                                  }
                                >
                                  {t.targetKind === 'local' ? 'local' : `node#${t.nodeId}`}:{' '}
                                  {t.state}
                                </Tag>
                              ))}
                            </Space>
                          ),
                        },
                        { title: 'Status', dataIndex: 'status' },
                        {
                          title: 'Action',
                          render: (_, op) =>
                            op.status === 'pending_sync' ? (
                              <Button
                                size="small"
                                onClick={() =>
                                  void (async () => {
                                    try {
                                      await resellerPortalApi.reconcileOperation(op.id);
                                      await loadDashboard();
                                    } catch (err) {
                                      if (!handleAuthError(err)) {
                                        messageApi.error(
                                          err instanceof Error ? err.message : 'Reconcile failed',
                                        );
                                      }
                                    }
                                  })()
                                }
                              >
                                Reconcile
                              </Button>
                            ) : null,
                        },
                      ]}
                    />
                  ),
                },
                {
                  key: 'ledger',
                  label: 'Transactions',
                  children: (
                    <Table
                      rowKey="id"
                      dataSource={ledger}
                      columns={[
                        { title: 'Kind', dataIndex: 'kind' },
                        {
                          title: 'Delta',
                          render: (_, e) => formatMoney(e.deltaCents, e.currency),
                        },
                        {
                          title: 'Balance After',
                          render: (_, e) => formatMoney(e.balanceAfterCents, e.currency),
                        },
                        { title: 'Description', dataIndex: 'description' },
                      ]}
                    />
                  ),
                },
                {
                  key: 'profile',
                  label: 'Profile & Security',
                  children: (
                    <Space direction="vertical" size={12} style={{ width: '100%' }}>
                      <Descriptions bordered size="small" column={2}>
                        <Descriptions.Item label="Username">{me.username}</Descriptions.Item>
                        <Descriptions.Item label="Currency">{me.currency}</Descriptions.Item>
                        <Descriptions.Item label="Base Fee">
                          {formatMoney(me.baseClientFeeCents, me.currency)}
                        </Descriptions.Item>
                        <Descriptions.Item label="Price / GB">
                          {formatMoney(me.pricePerGbCents, me.currency)}
                        </Descriptions.Item>
                        <Descriptions.Item label="Price / Month">
                          {formatMoney(me.pricePerMonthCents, me.currency)}
                        </Descriptions.Item>
                        <Descriptions.Item label="Allowed Inbounds">
                          {inbounds.length > 0
                            ? inbounds.map((i) => `${i.remark || i.protocol} (#${i.id})`).join(', ')
                            : 'None assigned'}
                        </Descriptions.Item>
                      </Descriptions>
                      <Alert
                        type="info"
                        showIcon
                        title="Two-Factor Authentication (TOTP)"
                        description="TOTP enrollment and verification are not yet implemented for reseller accounts. Contact your administrator for password resets."
                      />
                    </Space>
                  ),
                },
              ]}
            />
          </Card>
        </Space>
      </Layout.Content>

      <Modal
        open={createOpen}
        title="New Client"
        onCancel={() => setCreateOpen(false)}
        onOk={() => createForm.submit()}
      >
        <Form form={createForm} layout="vertical" onFinish={(v) => void onCreateClient(v)}>
          <Form.Item name="email" label="Client Email" rules={[{ required: true }]}>
            <Input />
          </Form.Item>
          <Form.Item name="inboundIds" label="Inbounds" rules={[{ required: true }]}>
            <Select
              mode="multiple"
              tagRender={selectTagRender}
              options={inbounds.map((i) => ({
                value: i.id,
                label: `${i.remark || i.protocol} (:${i.port})`,
              }))}
            />
          </Form.Item>
          <Row gutter={12}>
            <Col xs={12}>
              <Form.Item name="quotaGB" label="Quota (GB)" initialValue={10}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={12}>
              <Form.Item name="months" label="Duration (months)" initialValue={1}>
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item name="comment" label="Comment">
            <Input />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={!!renewTarget}
        title={`Renew: ${renewTarget?.email || ''}`}
        onCancel={() => setRenewTarget(null)}
        onOk={() => renewForm.submit()}
      >
        <Form form={renewForm} layout="vertical" onFinish={(v) => void onRenewClient(v)}>
          <Form.Item name="addMonths" label="Add Months">
            <InputNumber min={0} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="addQuotaGB" label="Add Quota (GB)">
            <InputNumber min={0} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>
    </Layout>
  );
}
