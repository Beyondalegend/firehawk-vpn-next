import { fireEvent, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import ResellersPage from '@/pages/resellers/ResellersPage';
import ResellerPortalPage from '@/pages/reseller-portal/ResellerPortalPage';
import { ResellerApiError } from '@/api/reseller';
import { renderWithProviders } from './test-utils';

vi.mock('@/layouts/AppSidebar', () => ({ default: () => null }));

const mockAdminApi = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  suspend: vi.fn(),
  restore: vi.fn(),
  resetPassword: vi.fn(),
  adjustBalance: vi.fn(),
  ledger: vi.fn(),
  audit: vi.fn(),
  operations: vi.fn(),
  reconcileOperation: vi.fn(),
}));

const mockPortalApi = vi.hoisted(() => ({
  login: vi.fn(),
  logout: vi.fn(),
  me: vi.fn(),
  stats: vi.fn(),
  inbounds: vi.fn(),
  clients: vi.fn(),
  createClient: vi.fn(),
  renewClient: vi.fn(),
  suspendClient: vi.fn(),
  restoreClient: vi.fn(),
  deleteClient: vi.fn(),
  ledger: vi.fn(),
  audit: vi.fn(),
  operations: vi.fn(),
  reconcileOperation: vi.fn(),
}));

vi.mock('@/api/reseller', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/reseller')>();
  return {
    ...actual,
    adminResellerApi: mockAdminApi,
    resellerPortalApi: mockPortalApi,
  };
});

describe('ResellersPage (Super Admin)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockAdminApi.list.mockResolvedValue([
      {
        id: 1,
        username: 'alpha',
        displayName: 'Alpha Partner',
        active: true,
        suspendedReason: '',
        lastLoginAt: 0,
        lastLoginIp: '',
        totpEnabled: false,
        totalQuotaBytes: 0,
        archivedUsedBytes: 0,
        maxClients: 10,
        expiryTime: 0,
        allowedInbounds: '[1]',
        autoSuspend: true,
        quotaMode: 'usage',
        balanceCents: 2500,
        allowNegativeBalance: false,
        creditLimitCents: 0,
        currency: 'USD',
        pricePerGbCents: 10,
        pricePerMonthCents: 200,
        baseClientFeeCents: 100,
        telegram: '@alpha',
        note: '',
        createdAt: 0,
        updatedAt: 0,
        clientCount: 3,
        trafficUsedBytes: 1024,
      },
    ]);
  });

  it('renders reseller list, totals, and runtime sync tracking notice', async () => {
    renderWithProviders(<ResellersPage />);
    expect(await screen.findByText('alpha')).toBeTruthy();
    expect(screen.getByText('Alpha Partner')).toBeTruthy();
    expect(screen.getByText(/Runtime integration active/i)).toBeTruthy();
    expect(screen.getByText('25.00 USD')).toBeTruthy();
  });

  it('filters resellers via search input', async () => {
    renderWithProviders(<ResellersPage />);
    expect(await screen.findByText('alpha')).toBeTruthy();
    fireEvent.change(screen.getByPlaceholderText(/Search username/i), {
      target: { value: 'does-not-exist' },
    });
    await waitFor(() => {
      expect(screen.queryByText('alpha')).toBeNull();
    });
  });
});

describe('ResellerPortalPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('renders login view when unauthenticated', async () => {
    mockPortalApi.me.mockRejectedValue(new ResellerApiError(401, 'authentication required'));
    renderWithProviders(<ResellerPortalPage />);
    expect(await screen.findByText('Reseller Portal')).toBeTruthy();
    expect(screen.getByText('Firehawk VPN')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Sign In' })).toBeTruthy();
  });

  it('renders dashboard with honest runtime sync notice when authenticated', async () => {
    mockPortalApi.me.mockResolvedValue({
      id: 1,
      username: 'alpha',
      displayName: 'Alpha Partner',
      active: true,
      maxClients: 5,
      currency: 'USD',
      balanceCents: 1500,
      baseClientFeeCents: 100,
      pricePerGbCents: 10,
      pricePerMonthCents: 200,
    });
    mockPortalApi.stats.mockResolvedValue({
      totalClients: 1,
      activeClients: 1,
      expiredClients: 0,
      trafficUsedBytes: 2048,
      archivedUsedBytes: 0,
      totalQuotaBytes: 0,
      balanceCents: 1500,
      creditLimitCents: 0,
      currency: 'USD',
      maxClients: 5,
      expiryTime: 0,
    });
    mockPortalApi.inbounds.mockResolvedValue([
      { id: 1, remark: 'Main', protocol: 'vless', port: 443, enable: true },
    ]);
    mockPortalApi.clients.mockResolvedValue([
      {
        clientId: 10,
        email: 'user@alpha',
        subId: 'sub10',
        uuid: 'u-10',
        enable: true,
        totalGB: 10737418240,
        expiryTime: 0,
        inboundIds: [1],
        usedBytes: 2048,
        syncState: 'queued',
        lastSyncAt: 0,
        lastOpId: 1,
        createdAt: 0,
      },
    ]);
    mockPortalApi.ledger.mockResolvedValue([]);
    mockPortalApi.operations.mockResolvedValue([]);

    renderWithProviders(<ResellerPortalPage />);
    expect(await screen.findByText('Firehawk VPN Reseller Portal')).toBeTruthy();
    expect(screen.getByText(/Live runtime sync status enabled/i)).toBeTruthy();
    expect(screen.getByText('user@alpha')).toBeTruthy();
    expect(screen.getByText('queued')).toBeTruthy();
  });
});
