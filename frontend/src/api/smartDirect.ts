export interface SmartDirectProfile {
  id: string;
  name: string;
  category: 'speed' | 'anti-dpi' | 'stable' | 'cdn' | string;
  protocol: string;
  transport: string;
  security: string;
  score: number;
  downloadScore: number;
  uploadScore: number;
  pingLabel: string;
  defaultRemark: string;
  description: string;
  recommended: boolean;
  needsDomain: boolean;
}

export interface SNIProbeResult {
  host: string;
  ok: boolean;
  latencyMs: number;
  tlsVersion: string;
  alpn: string;
  score: number;
  error?: string;
}

export interface SmartDirectStatus {
  publicIp: string;
  suggestedPort: number;
  tcpCongestion: string;
  hasPanelTls: boolean;
  defaultSnis: string[];
  profiles: SmartDirectProfile[];
}

export interface SmartDirectScanResult {
  publicIp: string;
  suggestedPort: number;
  tcpCongestion: string;
  bestSni: string;
  results: SNIProbeResult[];
}

export interface SmartDirectApplyPayload {
  profileId: string;
  port: number;
  sni: string;
  remark: string;
  clientEmail?: string;
  quotaGB?: number;
  expiryDays?: number;
  serverHost?: string;
}

export interface SmartDirectApplyResult {
  inboundId: number;
  tag: string;
  remark: string;
  protocol: string;
  transport: string;
  security: string;
  tlsMode: string;
  port: number;
  sni: string;
  clientEmail: string;
  subId: string;
  subUrl: string;
  shareLink: string;
  publicKey?: string;
  shortId?: string;
  needsRestart: boolean;
}

interface Envelope<T> {
  success: boolean;
  msg?: string;
  obj?: T;
}

function basePrefix(): string {
  const win = window as unknown as { X_UI_BASE_PATH?: string };
  const raw = win.X_UI_BASE_PATH || '/';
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
  let payload: Envelope<T> | null = null;
  try {
    payload = (await resp.json()) as Envelope<T>;
  } catch {
    payload = null;
  }
  if (!resp.ok || (payload && !payload.success)) {
    throw new Error(payload?.msg || `HTTP ${resp.status}`);
  }
  return (payload?.obj ?? (undefined as unknown)) as T;
}

export const smartDirectApi = {
  status: () => requestJson<SmartDirectStatus>('GET', '/panel/api/admin/smart-direct/status'),
  scan: (customSni?: string) =>
    requestJson<SmartDirectScanResult>('POST', '/panel/api/admin/smart-direct/scan', {
      customSni: customSni || '',
    }),
  apply: (payload: SmartDirectApplyPayload) =>
    requestJson<SmartDirectApplyResult>('POST', '/panel/api/admin/smart-direct/apply', payload),
};
