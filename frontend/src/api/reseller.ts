export interface ResellerRecord {
  id: number;
  username: string;
  displayName: string;
  active: boolean;
  suspendedReason: string;
  lastLoginAt: number;
  lastLoginIp: string;
  totpEnabled: boolean;
  totalQuotaBytes: number;
  archivedUsedBytes: number;
  maxClients: number;
  expiryTime: number;
  allowedInbounds: string;
  autoSuspend: boolean;
  quotaMode: string;
  balanceCents: number;
  allowNegativeBalance: boolean;
  creditLimitCents: number;
  currency: string;
  pricePerGbCents: number;
  pricePerMonthCents: number;
  baseClientFeeCents: number;
  telegram: string;
  note: string;
  createdAt: number;
  updatedAt: number;
}

export interface ResellerSummary extends ResellerRecord {
  clientCount: number;
  trafficUsedBytes: number;
}

export interface ResellerStats {
  totalClients: number;
  activeClients: number;
  expiredClients: number;
  trafficUsedBytes: number;
  archivedUsedBytes: number;
  totalQuotaBytes: number;
  balanceCents: number;
  creditLimitCents: number;
  currency: string;
  maxClients: number;
  expiryTime: number;
}

export interface ResellerLedgerEntry {
  id: number;
  resellerId: number;
  deltaCents: number;
  balanceAfterCents: number;
  currency: string;
  kind: string;
  refType: string;
  refId: string;
  idempotencyKey?: string;
  actorType: string;
  actorId: number;
  description: string;
  createdAt: number;
}

export interface ResellerAuditEntry {
  id: number;
  actorType: string;
  actorId: number;
  resellerId?: number;
  action: string;
  targetType: string;
  targetId: string;
  ip: string;
  userAgent: string;
  detailJson: string;
  createdAt: number;
}

export interface AllowedInboundView {
  id: number;
  remark: string;
  protocol: string;
  port: number;
  enable: boolean;
}

export interface ResellerClientView {
  clientId: number;
  email: string;
  subId: string;
  uuid: string;
  enable: boolean;
  totalGB: number;
  expiryTime: number;
  inboundIds: number[];
  usedBytes: number;
  createdAt: number;
}

export interface ApiEnvelope<T> {
  success: boolean;
  msg?: string;
  obj?: T;
}

export class ResellerApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.name = 'ResellerApiError';
    this.status = status;
  }
}

function basePrefix(): string {
  const raw = window.X_UI_BASE_PATH || '/';
  return raw.endsWith('/') ? raw.slice(0, -1) : raw;
}

function readCSRFToken(): string {
  return document.querySelector('meta[name="csrf-token"]')?.getAttribute('content') || '';
}

async function requestJson<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {
    'X-Requested-With': 'XMLHttpRequest',
  };
  if (method !== 'GET' && method !== 'HEAD') {
    headers['Content-Type'] = 'application/json';
    const csrf = readCSRFToken();
    if (csrf) headers['X-CSRF-Token'] = csrf;
  }
  const resp = await fetch(`${basePrefix()}${path}`, {
    method,
    headers,
    credentials: 'same-origin',
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  let payload: ApiEnvelope<T> | null = null;
  try {
    payload = (await resp.json()) as ApiEnvelope<T>;
  } catch {
    payload = null;
  }
  if (!resp.ok || (payload && !payload.success)) {
    throw new ResellerApiError(resp.status, payload?.msg || `HTTP ${resp.status}`);
  }
  return (payload?.obj ?? (undefined as unknown)) as T;
}

export function formatMoney(cents: number, currency = 'USD'): string {
  const amount = (cents / 100).toFixed(2);
  return `${amount} ${currency}`;
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let val = bytes;
  let i = 0;
  while (val >= 1024 && i < units.length - 1) {
    val /= 1024;
    i += 1;
  }
  return `${val.toFixed(i === 0 ? 0 : 2)} ${units[i]}`;
}

export function parseAllowedInboundIds(raw: string): number[] {
  try {
    const parsed = JSON.parse(raw || '[]') as unknown;
    return Array.isArray(parsed) ? parsed.filter((n): n is number => typeof n === 'number') : [];
  } catch {
    return [];
  }
}

export const adminResellerApi = {
  list: () => requestJson<ResellerSummary[]>('GET', '/panel/api/admin/resellers'),
  get: (id: number) =>
    requestJson<{ reseller: ResellerRecord; stats: ResellerStats }>(
      'GET',
      `/panel/api/admin/resellers/${id}`,
    ),
  create: (payload: Record<string, unknown>) =>
    requestJson<ResellerRecord>('POST', '/panel/api/admin/resellers', payload),
  update: (id: number, payload: Record<string, unknown>) =>
    requestJson<ResellerRecord>('PATCH', `/panel/api/admin/resellers/${id}`, payload),
  suspend: (id: number, reason: string) =>
    requestJson<void>('POST', `/panel/api/admin/resellers/${id}/suspend`, {
      reason,
    }),
  restore: (id: number) => requestJson<void>('POST', `/panel/api/admin/resellers/${id}/restore`),
  resetPassword: (id: number, password: string) =>
    requestJson<void>('POST', `/panel/api/admin/resellers/${id}/reset-password`, { password }),
  adjustBalance: (
    id: number,
    payload: {
      deltaCents: number;
      kind: string;
      idempotencyKey?: string;
      description: string;
    },
  ) =>
    requestJson<ResellerLedgerEntry>('POST', `/panel/api/admin/resellers/${id}/balance`, payload),
  ledger: (id: number) =>
    requestJson<ResellerLedgerEntry[]>('GET', `/panel/api/admin/resellers/${id}/ledger?limit=100`),
  audit: (id: number) =>
    requestJson<ResellerAuditEntry[]>('GET', `/panel/api/admin/resellers/${id}/audit?limit=100`),
};

export const resellerPortalApi = {
  login: (username: string, password: string) =>
    requestJson<ResellerRecord>('POST', '/reseller/api/login', {
      username,
      password,
    }),
  logout: () => requestJson<void>('POST', '/reseller/api/logout'),
  me: () => requestJson<ResellerRecord>('GET', '/reseller/api/me'),
  stats: () => requestJson<ResellerStats>('GET', '/reseller/api/stats'),
  inbounds: () => requestJson<AllowedInboundView[]>('GET', '/reseller/api/inbounds'),
  clients: () => requestJson<ResellerClientView[]>('GET', '/reseller/api/clients'),
  createClient: (payload: {
    email: string;
    inboundIds: number[];
    quotaGB: number;
    months: number;
    comment?: string;
  }) => requestJson<ResellerClientView>('POST', '/reseller/api/clients', payload),
  renewClient: (clientId: number, payload: { addMonths: number; addQuotaGB: number }) =>
    requestJson<ResellerClientView>('POST', `/reseller/api/clients/${clientId}/renew`, payload),
  suspendClient: (clientId: number) =>
    requestJson<ResellerClientView>('POST', `/reseller/api/clients/${clientId}/suspend`),
  restoreClient: (clientId: number) =>
    requestJson<ResellerClientView>('POST', `/reseller/api/clients/${clientId}/restore`),
  deleteClient: (clientId: number) =>
    requestJson<void>('DELETE', `/reseller/api/clients/${clientId}`),
  ledger: () => requestJson<ResellerLedgerEntry[]>('GET', '/reseller/api/ledger?limit=100'),
  audit: () => requestJson<ResellerAuditEntry[]>('GET', '/reseller/api/audit?limit=100'),
};
