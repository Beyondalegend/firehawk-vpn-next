import { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Spin,
  Table,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  DeleteOutlined,
  PlusOutlined,
  RadarChartOutlined,
  StopOutlined,
  SwapOutlined,
} from '@ant-design/icons';

import { useTheme } from '@/hooks/useTheme';
import { overTunApi, type OverTunOverview, type TunnelLink } from '@/api/overtun';

export default function OverTunPage() {
  const { isDark } = useTheme();
  const [messageApi, contextHolder] = message.useMessage();
  const [loading, setLoading] = useState(true);
  const [overview, setOverview] = useState<OverTunOverview | null>(null);
  const [modalOpen, setModalOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [output, setOutput] = useState('');
  const [form] = Form.useForm<Partial<TunnelLink>>();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setOverview(await overTunApi.list());
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Failed to load Over-Tun');
    } finally {
      setLoading(false);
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

  const handleSave = async () => {
    const vals = await form.validateFields();
    setSaving(true);
    try {
      await overTunApi.upsert({ ...vals, enabled: true });
      messageApi.success('Tunnel profile saved.');
      setModalOpen(false);
      form.resetFields();
      void load();
    } catch (err) {
      messageApi.error(err instanceof Error ? err.message : 'Failed to save tunnel');
    } finally {
      setSaving(false);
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
      render: (m: string) => <Tag color={m === 'frp' ? 'orange' : 'cyan'}>{m.toUpperCase()}</Tag>,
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
      title: 'Tunnel Port',
      dataIndex: 'tunnelPort',
      key: 'tunnelPort',
    },
    {
      title: 'Forwarded Ports',
      dataIndex: 'forwardPorts',
      key: 'forwardPorts',
      render: (p: string) => p || '—',
    },
    {
      title: 'Status',
      dataIndex: 'status',
      key: 'status',
      render: (s: string) => <Tag color="blue">{s || 'configured'}</Tag>,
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
              void load();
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
    <div
      style={{
        padding: 20,
        display: 'flex',
        flexDirection: 'column',
        gap: 16,
      }}
      className={isDark ? 'is-dark' : ''}
    >
      {contextHolder}

      <div
        style={{
          display: 'flex',
          flexWrap: 'wrap',
          justifyContent: 'space-between',
          alignItems: 'center',
          gap: 12,
          padding: 20,
          borderRadius: 16,
          border: '1px solid rgba(255,107,0,0.3)',
          background: isDark
            ? 'linear-gradient(135deg, rgba(255,107,0,0.12), rgba(18,21,28,0.94) 55%)'
            : 'linear-gradient(135deg, rgba(255,107,0,0.1), #fffaf5 65%)',
        }}
      >
        <div>
          <Typography.Title level={4} style={{ margin: 0 }}>
            <SwapOutlined aria-hidden style={{ color: '#ff6b00', marginInlineEnd: 8 }} />
            Over-Tun Control Plane
          </Typography.Title>
          <Typography.Text type="secondary">
            Manage bridge ↔ foreign tunnel profiles (FRP / SSH) with strict non-root helper
            isolation.
          </Typography.Text>
        </div>
        <Space wrap>
          <Tag color={overview?.helperAvailable ? 'green' : 'gold'}>
            Helper: {overview?.helperAvailable ? 'Connected' : 'Not Installed'}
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
          <Button
            type="primary"
            icon={<PlusOutlined aria-hidden />}
            onClick={() => {
              form.setFieldsValue({ mode: 'frp', sshPort: 22, tunnelPort: 7000 });
              setModalOpen(true);
            }}
          >
            Add Tunnel
          </Button>
        </Space>
      </div>

      {!overview?.helperAvailable && (
        <Alert
          type="info"
          showIcon
          title="Over-Tun helper daemon is not running yet"
          description={`Profiles are saved safely inside Firehawk's database. To run live systemctl/port probes from the UI without granting root to the web panel, enable firehawk-tun-helper.service (${overview?.socketPath || '/run/firehawk-vpn/tun-helper.sock'}).`}
        />
      )}

      {loading ? (
        <div style={{ textAlign: 'center', padding: 48 }}>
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

      <div>
        <Typography.Text strong>Helper Output</Typography.Text>
        <pre
          style={{
            marginTop: 6,
            padding: 12,
            borderRadius: 10,
            background: '#0d1016',
            color: '#c9d1d9',
            border: '1px solid rgba(255,255,255,0.12)',
            minHeight: 80,
            maxHeight: 260,
            overflow: 'auto',
            fontSize: 12,
          }}
        >
          {output || 'Ready.'}
        </pre>
      </div>

      <Modal
        open={modalOpen}
        onCancel={() => setModalOpen(false)}
        onOk={() => void handleSave()}
        confirmLoading={saving}
        title="Add Over-Tun Profile"
      >
        <Form form={form} layout="vertical">
          <Form.Item name="name" label="Profile Name" rules={[{ required: true }]}>
            <Input placeholder="Iran-DE-FRP" />
          </Form.Item>
          <Form.Item name="mode" label="Tunnel Mode" rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'frp', label: 'FRP (Recommended)' },
                { value: 'ssh', label: 'SSH Tunnel' },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="bridgeHost"
            label="Bridge Server IP / Domain"
            rules={[{ required: true }]}
          >
            <Input placeholder="185.19.33.48" />
          </Form.Item>
          <Form.Item
            name="foreignHost"
            label="Foreign Server IP / Domain"
            rules={[{ required: true }]}
          >
            <Input placeholder="194.29.79.12" />
          </Form.Item>
          <Space style={{ width: '100%' }}>
            <Form.Item name="sshPort" label="SSH Port">
              <InputNumber min={1} max={65535} />
            </Form.Item>
            <Form.Item name="tunnelPort" label="Tunnel Port">
              <InputNumber min={1} max={65535} />
            </Form.Item>
          </Space>
          <Form.Item name="forwardPorts" label="Forwarded Ports (comma-separated)">
            <Input placeholder="443,8443,2053" />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
