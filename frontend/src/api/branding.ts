export interface ShopBranding {
  title: string;
  announce: string;
  supportUrl: string;
  logo: string;
  accentColor: string;
}

export interface BrandDomains {
  panel: string;
  sub: string;
  reseller: string;
}

export interface CertStatus {
  configured: boolean;
  certFile?: string;
  keyFile?: string;
  subject?: string;
  issuer?: string;
  dnsNames?: string[];
  notAfter?: string;
  daysLeft?: number;
  error?: string;
}

export interface BrandingOverview {
  publicIp: string;
  branding: ShopBranding;
  domains: BrandDomains;
  panelCert: CertStatus;
  subCert: CertStatus;
  sslHelperAvailable: boolean;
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
  const headers: Record<string, string> = { 'X-Requested-With': 'XMLHttpRequest' };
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

export const brandingApi = {
  get: () => requestJson<BrandingOverview>('GET', '/panel/api/admin/branding'),
  saveShop: (payload: ShopBranding) =>
    requestJson<ShopBranding>('PUT', '/panel/api/admin/branding/shop', payload),
  saveDomains: (payload: BrandDomains) =>
    requestJson<BrandDomains>('PUT', '/panel/api/admin/branding/domains', payload),
  issueSSL: (role: 'panel' | 'sub' | 'reseller', domain: string) =>
    requestJson<{ output: string }>('POST', '/panel/api/admin/branding/ssl/issue', {
      role,
      domain,
    }),
};
