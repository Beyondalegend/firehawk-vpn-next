import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Button,
  Card,
  Col,
  Descriptions,
  Drawer,
  Form,
  Input,
  InputNumber,
  Layout,
  Modal,
  Popconfirm,
  Row,
  Select,
  Space,
  Statistic,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import {
  AuditOutlined,
  CheckCircleOutlined,
  DollarOutlined,
  EditOutlined,
  KeyOutlined,
  PlusOutlined,
  ReloadOutlined,
  StopOutlined,
  TeamOutlined,
  WalletOutlined,
} from '@ant-design/icons';

import {
  adminResellerApi,
  formatBytes,
  formatMoney,
  parseAllowedInboundIds,
  type ResellerAuditEntry,
  type ResellerLedgerEntry,
  type ResellerOperation,
  type ResellerSummary,
} from '@/api/reseller';
import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import '@/styles/page-shell.css';

interface ResellerFormValues {
  username?: string;
  password?: string;
  displayName?: string;
  maxClients?: number;
  totalQuotaGB?: number;
  allowedInboundsText?: string;
  currency?: string;
  baseClientFeeCents?: number;
  pricePerGbCents?: number;
  pricePerMonthCents?: number;
  allowNegativeBalance?: boolean;
  creditLimitCents?: number;
  telegram?: string;
  note?: string;
}

interface BalanceFormValues {
  deltaCents: number;
  kind: string;
  idempotencyKey?: string;
  description: string;
}

const GB = 1024 * 1024 * 1024;

function parseInboundText(text: string | undefined): number[] {
  if (!text) return [];
  return text
    .split(',')
    .map((s) => Number(s.trim()))
    .filter((n) => Number.isInteger(n) && n > 0);
}

export default function ResellersPage() {
  const { isDark, isUltra } = useTheme();
  const [messageApi, contextHolder] = message.useMessage();
  const [rows, setRows] = useState<ResellerSummary[]>([]);
  const [loading, setLoading] = useState(false);
  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'active' | 'suspended'>('all');

  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<ResellerSummary | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [form] = Form.useForm<ResellerFormValues>();

  const [balanceTarget, setBalanceTarget] = useState<ResellerSummary | null>(null);
  const [balanceForm] = Form.useForm<BalanceFormValues>();

  const [resetTarget, setResetTarget] = useState<ResellerSummary | null>(null);
  const [resetForm] = Form.useForm<{ password: string }>();

  const [detailTarget, setDetailTarget] = useState<ResellerSummary | null>(null);
  const [ledgerRows, setLedgerRows] = useState<ResellerLedgerEntry[]>([]);
  const [auditRows, setAuditRows] = useState<ResellerAuditEntry[]>([]);
  const [operationRows, setOperationRows] = useState<ResellerOperation[]>([]);
  const [detailLoading, setDetailLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const data = await adminResellerApi.list();
      setRows(Array.isArray(data) ? data : []);
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Failed to load resellers');
    } finally {
      setLoading(false);
    }
  }, [messageApi]);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const data = await adminResellerApi.list();
        if (!cancelled) setRows(Array.isArray(data) ? data : []);
      } catch (err) {
        if (!cancelled) {
          messageApi.error(err instanceof Error ? err.message : 'Failed to load resellers');
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [messageApi]);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return rows.filter((r) => {
      if (statusFilter === 'active' && !r.active) return false;
      if (statusFilter === 'suspended' && r.active) return false;
      if (!q) return true;
      return (
        r.username.toLowerCase().includes(q) ||
        r.displayName.toLowerCase().includes(q) ||
        r.telegram.toLowerCase().includes(q)
      );
    });
  }, [rows, search, statusFilter]);

  const totals = useMemo(() => {
    return rows.reduce(
      (acc, r) => {
        acc.total += 1;
        if (r.active) acc.active += 1;
        acc.clients += r.clientCount || 0;
        acc.balanceCents += r.balanceCents || 0;
        return acc;
      },
      { total: 0, active: 0, clients: 0, balanceCents: 0 },
    );
  }, [rows]);

  const openCreate = () => {
    setEditing(null);
    form.resetFields();
    form.setFieldsValue({
      currency: 'USD',
      maxClients: 0,
      totalQuotaGB: 0,
      baseClientFeeCents: 0,
      pricePerGbCents: 0,
      pricePerMonthCents: 0,
      allowNegativeBalance: false,
      creditLimitCents: 0,
    });
    setFormOpen(true);
  };

  const openEdit = (r: ResellerSummary) => {
    setEditing(r);
    form.setFieldsValue({
      displayName: r.displayName,
      maxClients: r.maxClients,
      totalQuotaGB: Math.round((r.totalQuotaBytes || 0) / GB),
      allowedInboundsText: parseAllowedInboundIds(r.allowedInbounds).join(', '),
      currency: r.currency,
      baseClientFeeCents: r.baseClientFeeCents,
      pricePerGbCents: r.pricePerGbCents,
      pricePerMonthCents: r.pricePerMonthCents,
      allowNegativeBalance: r.allowNegativeBalance,
      creditLimitCents: r.creditLimitCents,
      telegram: r.telegram,
      note: r.note,
    });
    setFormOpen(true);
  };

  const submitForm = async (values: ResellerFormValues) => {
    setSubmitting(true);
    try {
      const payload = {
        displayName: values.displayName || '',
        maxClients: values.maxClients || 0,
        totalQuotaBytes: (values.totalQuotaGB || 0) * GB,
        allowedInbounds: parseInboundText(values.allowedInboundsText),
        currency: values.currency || 'USD',
        baseClientFeeCents: values.baseClientFeeCents || 0,
        pricePerGbCents: values.pricePerGbCents || 0,
        pricePerMonthCents: values.pricePerMonthCents || 0,
        allowNegativeBalance: !!values.allowNegativeBalance,
        creditLimitCents: values.creditLimitCents || 0,
        telegram: values.telegram || '',
        note: values.note || '',
      };
      if (editing) {
        await adminResellerApi.update(editing.id, payload);
        messageApi.success('Reseller updated');
      } else {
        await adminResellerApi.create({
          ...payload,
          username: values.username,
          password: values.password,
        });
        messageApi.success('Reseller created');
      }
      setFormOpen(false);
      await load();
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Save failed');
    } finally {
      setSubmitting(false);
    }
  };

  const openDetails = async (r: ResellerSummary) => {
    setDetailTarget(r);
    setDetailLoading(true);
    try {
      const [ledger, audit, ops] = await Promise.all([
        adminResellerApi.ledger(r.id),
        adminResellerApi.audit(r.id),
        adminResellerApi.operations(r.id),
      ]);
      setLedgerRows(Array.isArray(ledger) ? ledger : []);
      setAuditRows(Array.isArray(audit) ? audit : []);
      setOperationRows(Array.isArray(ops) ? ops : []);
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Failed to load details');
    } finally {
      setDetailLoading(false);
    }
  };

  const handleSuspendToggle = async (r: ResellerSummary) => {
    try {
      if (r.active) {
        await adminResellerApi.suspend(r.id, 'Suspended by administrator');
        messageApi.success(`Suspended ${r.username}`);
      } else {
        await adminResellerApi.restore(r.id);
        messageApi.success(`Restored ${r.username}`);
      }
      await load();
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Action failed');
    }
  };

  const handleBalanceSubmit = async (values: BalanceFormValues) => {
    if (!balanceTarget) return;
    try {
      await adminResellerApi.adjustBalance(balanceTarget.id, {
        deltaCents: values.deltaCents,
        kind: values.kind,
        idempotencyKey: values.idempotencyKey?.trim() || undefined,
        description: values.description,
      });
      messageApi.success('Balance updated');
      setBalanceTarget(null);
      balanceForm.resetFields();
      await load();
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Balance adjustment failed');
    }
  };

  const handleResetPassword = async (values: { password: string }) => {
    if (!resetTarget) return;
    try {
      await adminResellerApi.resetPassword(resetTarget.id, values.password);
      messageApi.success(`Password reset for ${resetTarget.username}`);
      setResetTarget(null);
      resetForm.resetFields();
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Password reset failed');
    }
  };

  const columns: ColumnsType<ResellerSummary> = [
    {
      title: 'Username',
      dataIndex: 'username',
      key: 'username',
      render: (val: string, record) => (
        <Space direction="vertical" size={0}>
          <Typography.Text strong>{val}</Typography.Text>
          {record.displayName && (
            <Typography.Text type="secondary">{record.displayName}</Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: 'Status',
      dataIndex: 'active',
      key: 'active',
      render: (active: boolean) => (
        <Tag color={active ? 'green' : 'red'}>{active ? 'Active' : 'Suspended'}</Tag>
      ),
    },
    {
      title: 'Clients',
      key: 'clients',
      render: (_, r) => `${r.clientCount} / ${r.maxClients > 0 ? r.maxClients : '∞'}`,
    },
    {
      title: 'Traffic',
      key: 'traffic',
      render: (_, r) =>
        `${formatBytes(r.trafficUsedBytes)} / ${r.totalQuotaBytes > 0 ? formatBytes(r.totalQuotaBytes) : '∞'}`,
    },
    {
      title: 'Balance',
      key: 'balance',
      render: (_, r) => formatMoney(r.balanceCents, r.currency),
    },
    {
      title: 'Pricing (cents)',
      key: 'pricing',
      render: (_, r) =>
        `Base ${r.baseClientFeeCents} · GB ${r.pricePerGbCents} · Mo ${r.pricePerMonthCents}`,
    },
    {
      title: 'Actions',
      key: 'actions',
      render: (_, r) => (
        <Space wrap size={4}>
          <Button
            size="small"
            icon={<EditOutlined aria-hidden />}
            onClick={() => openEdit(r)}
            aria-label={`Edit ${r.username}`}
          >
            Edit
          </Button>
          <Button
            size="small"
            icon={<WalletOutlined aria-hidden />}
            onClick={() => {
              setBalanceTarget(r);
              balanceForm.setFieldsValue({ kind: 'topup', deltaCents: 1000, description: '' });
            }}
          >
            Balance
          </Button>
          <Button
            size="small"
            icon={<AuditOutlined aria-hidden />}
            onClick={() => void openDetails(r)}
          >
            History
          </Button>
          <Button
            size="small"
            icon={<KeyOutlined aria-hidden />}
            onClick={() => {
              setResetTarget(r);
              resetForm.resetFields();
            }}
            aria-label={`Reset password for ${r.username}`}
          />
          <Popconfirm
            title={r.active ? `Suspend ${r.username}?` : `Restore ${r.username}?`}
            description={
              r.active ? 'Existing reseller sessions will be revoked immediately.' : undefined
            }
            onConfirm={() => void handleSuspendToggle(r)}
          >
            <Button
              size="small"
              danger={r.active}
              icon={r.active ? <StopOutlined aria-hidden /> : <CheckCircleOutlined aria-hidden />}
            >
              {r.active ? 'Suspend' : 'Restore'}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  const pageClass = ['resellers-page', isDark && 'is-dark', isUltra && 'is-ultra']
    .filter(Boolean)
    .join(' ');

  return (
    <Layout className={pageClass}>
      {contextHolder}
      <AppSidebar />
      <Layout className="content-shell">
        <Layout.Content className="content-area">
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            <Row justify="space-between" align="middle" gutter={[12, 12]}>
              <Col>
                <Typography.Title level={3} style={{ margin: 0 }}>
                  <TeamOutlined aria-hidden /> Resellers
                </Typography.Title>
              </Col>
              <Col>
                <Space>
                  <Button icon={<ReloadOutlined aria-hidden />} onClick={() => void load()}>
                    Refresh
                  </Button>
                  <Button type="primary" icon={<PlusOutlined aria-hidden />} onClick={openCreate}>
                    New Reseller
                  </Button>
                </Space>
              </Col>
            </Row>

            <Alert
              type="info"
              showIcon
              title="Runtime integration active: ClientService + Xray sync tracking"
              description="Reseller client mutations delegate to the panel ClientService and track four lifecycle states (financial reservation, DB mutation, runtime sync, final status). Queued restarts appear as queued until Xray confirms reload. Reseller TOTP 2FA remains pending."
            />

            <Row gutter={[12, 12]}>
              <Col xs={12} md={6}>
                <Card>
                  <Statistic title="Total Resellers" value={totals.total} />
                </Card>
              </Col>
              <Col xs={12} md={6}>
                <Card>
                  <Statistic title="Active Resellers" value={totals.active} />
                </Card>
              </Col>
              <Col xs={12} md={6}>
                <Card>
                  <Statistic title="Reseller Clients" value={totals.clients} />
                </Card>
              </Col>
              <Col xs={12} md={6}>
                <Card>
                  <Statistic
                    title="Total Balance (minor)"
                    value={totals.balanceCents}
                    prefix={<DollarOutlined aria-hidden />}
                  />
                </Card>
              </Col>
            </Row>

            <Card>
              <Space wrap style={{ marginBottom: 16 }}>
                <Input.Search
                  allowClear
                  aria-label="Search resellers"
                  placeholder="Search username, name, Telegram"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  style={{ width: 260 }}
                />
                <Select
                  aria-label="Filter by status"
                  value={statusFilter}
                  onChange={setStatusFilter}
                  style={{ width: 160 }}
                  options={[
                    { value: 'all', label: 'All statuses' },
                    { value: 'active', label: 'Active' },
                    { value: 'suspended', label: 'Suspended' },
                  ]}
                />
              </Space>

              <Table
                rowKey="id"
                loading={loading}
                columns={columns}
                dataSource={filtered}
                scroll={{ x: 960 }}
                pagination={{ pageSize: 20 }}
              />
            </Card>
          </Space>
        </Layout.Content>
      </Layout>

      <Modal
        open={formOpen}
        title={editing ? `Edit ${editing.username}` : 'Create Reseller'}
        onCancel={() => setFormOpen(false)}
        onOk={() => form.submit()}
        confirmLoading={submitting}
        width={620}
      >
        <Form form={form} layout="vertical" onFinish={(v) => void submitForm(v)}>
          {!editing && (
            <Row gutter={12}>
              <Col xs={24} sm={12}>
                <Form.Item
                  name="username"
                  label="Username"
                  rules={[{ required: true, message: 'Username is required' }]}
                >
                  <Input autoComplete="off" />
                </Form.Item>
              </Col>
              <Col xs={24} sm={12}>
                <Form.Item
                  name="password"
                  label="Password (min 8 chars)"
                  rules={[{ required: true, min: 8, message: 'Minimum 8 characters' }]}
                >
                  <Input.Password autoComplete="new-password" />
                </Form.Item>
              </Col>
            </Row>
          )}
          <Row gutter={12}>
            <Col xs={24} sm={12}>
              <Form.Item name="displayName" label="Display Name">
                <Input />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item name="currency" label="Currency">
                <Input maxLength={8} />
              </Form.Item>
            </Col>
          </Row>
          <Row gutter={12}>
            <Col xs={12} sm={8}>
              <Form.Item name="maxClients" label="Max Clients (0=∞)">
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={12} sm={8}>
              <Form.Item name="totalQuotaGB" label="Quota GB (0=∞)">
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item name="allowedInboundsText" label="Allowed Inbound IDs">
                <Input placeholder="1, 2, 3" />
              </Form.Item>
            </Col>
          </Row>
          <Row gutter={12}>
            <Col xs={8}>
              <Form.Item name="baseClientFeeCents" label="Base Fee (cents)">
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={8}>
              <Form.Item name="pricePerGbCents" label="Per GB (cents)">
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={8}>
              <Form.Item name="pricePerMonthCents" label="Per Month (cents)">
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
          </Row>
          <Row gutter={12}>
            <Col xs={12}>
              <Form.Item
                name="allowNegativeBalance"
                label="Allow Negative Balance"
                valuePropName="checked"
              >
                <Switch />
              </Form.Item>
            </Col>
            <Col xs={12}>
              <Form.Item name="creditLimitCents" label="Credit Limit (cents)">
                <InputNumber min={0} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item name="telegram" label="Telegram">
            <Input placeholder="@handle" />
          </Form.Item>
          <Form.Item name="note" label="Note">
            <Input.TextArea rows={2} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={!!balanceTarget}
        title={`Adjust Balance: ${balanceTarget?.username || ''}`}
        onCancel={() => setBalanceTarget(null)}
        onOk={() => balanceForm.submit()}
      >
        <Form form={balanceForm} layout="vertical" onFinish={(v) => void handleBalanceSubmit(v)}>
          <Form.Item name="kind" label="Type" rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'topup', label: 'Top-up (+)' },
                { value: 'refund', label: 'Refund (+)' },
                { value: 'adjustment', label: 'Adjustment (+/-)' },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="deltaCents"
            label="Amount (cents, negative to deduct)"
            rules={[{ required: true }]}
          >
            <InputNumber style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="idempotencyKey" label="Idempotency Key (optional)">
            <Input placeholder="unique-ref-id" />
          </Form.Item>
          <Form.Item name="description" label="Description" rules={[{ required: true }]}>
            <Input />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={!!resetTarget}
        title={`Reset Password: ${resetTarget?.username || ''}`}
        onCancel={() => setResetTarget(null)}
        onOk={() => resetForm.submit()}
      >
        <Form form={resetForm} layout="vertical" onFinish={(v) => void handleResetPassword(v)}>
          <Form.Item name="password" label="New Password" rules={[{ required: true, min: 8 }]}>
            <Input.Password autoComplete="new-password" />
          </Form.Item>
        </Form>
      </Modal>

      <Drawer
        open={!!detailTarget}
        title={detailTarget ? `Reseller History: ${detailTarget.username}` : 'History'}
        size="large"
        onClose={() => setDetailTarget(null)}
      >
        {detailTarget && (
          <Descriptions size="small" column={2} bordered style={{ marginBottom: 16 }}>
            <Descriptions.Item label="Balance">
              {formatMoney(detailTarget.balanceCents, detailTarget.currency)}
            </Descriptions.Item>
            <Descriptions.Item label="TOTP 2FA">
              <Tag color="default">Pending (not yet implemented)</Tag>
            </Descriptions.Item>
          </Descriptions>
        )}
        <Tabs
          items={[
            {
              key: 'ledger',
              label: 'Transactions',
              children: (
                <Table
                  rowKey="id"
                  size="small"
                  loading={detailLoading}
                  dataSource={ledgerRows}
                  columns={[
                    { title: 'Kind', dataIndex: 'kind' },
                    {
                      title: 'Delta',
                      render: (_, e) => formatMoney(e.deltaCents, e.currency),
                    },
                    {
                      title: 'After',
                      render: (_, e) => formatMoney(e.balanceAfterCents, e.currency),
                    },
                    { title: 'Description', dataIndex: 'description' },
                  ]}
                  pagination={{ pageSize: 15 }}
                />
              ),
            },
            {
              key: 'operations',
              label: 'Operations',
              children: (
                <Table
                  rowKey="id"
                  size="small"
                  loading={detailLoading}
                  dataSource={operationRows}
                  columns={[
                    { title: 'Type', dataIndex: 'opType' },
                    { title: 'Client', dataIndex: 'clientEmail' },
                    { title: 'Finance', dataIndex: 'financialState' },
                    { title: 'DB', dataIndex: 'dbState' },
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
                              {t.targetKind === 'local' ? 'local' : `node#${t.nodeId}`}: {t.state}
                            </Tag>
                          ))}
                        </Space>
                      ),
                    },
                    { title: 'Status', dataIndex: 'status' },
                    {
                      title: 'Action',
                      render: (_, op) =>
                        op.status === 'pending_sync' && detailTarget ? (
                          <Button
                            size="small"
                            onClick={() =>
                              void (async () => {
                                try {
                                  await adminResellerApi.reconcileOperation(detailTarget.id, op.id);
                                  await openDetails(detailTarget);
                                } catch (err) {
                                  messageApi.error(
                                    err instanceof Error ? err.message : 'Reconcile failed',
                                  );
                                }
                              })()
                            }
                          >
                            Reconcile
                          </Button>
                        ) : null,
                    },
                  ]}
                  pagination={{ pageSize: 15 }}
                />
              ),
            },
            {
              key: 'audit',
              label: 'Audit Logs',
              children: (
                <Table
                  rowKey="id"
                  size="small"
                  loading={detailLoading}
                  dataSource={auditRows}
                  columns={[
                    { title: 'Action', dataIndex: 'action' },
                    { title: 'Actor', render: (_, a) => `${a.actorType}#${a.actorId}` },
                    { title: 'IP', dataIndex: 'ip' },
                    { title: 'Target', render: (_, a) => `${a.targetType}:${a.targetId}` },
                  ]}
                  pagination={{ pageSize: 15 }}
                />
              ),
            },
          ]}
        />
      </Drawer>
    </Layout>
  );
}
