export interface TunnelLink {
  id: string;
  name: string;
  mode: 'frp' | 'ssh' | string;
  bridgeHost: string;
  foreignHost: string;
  sshPort: number;
  tunnelPort: number;
  forwardPorts: string;
  enabled: boolean;
  status: string;
  lastMessage?: string;
  updatedAt: number;
}

export interface OverTunOverview {
  helperAvailable: boolean;
  socketPath: string;
  links: TunnelLink[];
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

export const overTunApi = {
  list: () => requestJson<OverTunOverview>('GET', '/panel/api/admin/overtun'),
  upsert: (payload: Partial<TunnelLink>) =>
    requestJson<TunnelLink>('POST', '/panel/api/admin/overtun/links', payload),
  remove: (id: string) => requestJson<void>('DELETE', `/panel/api/admin/overtun/links/${id}`),
  action: (action: 'probe' | 'status' | 'stop' | 'rollback', id?: string) =>
    requestJson<{ output: string }>('POST', '/panel/api/admin/overtun/action', { action, id }),
  deploy: (payload: {
    name?: string;
    bridgeHost: string;
    foreignHost: string;
    sshPort: number;
    sshUser: string;
    sshPassword: string;
    tunnelPort: number;
    forwardPorts: string;
    token?: string;
  }) =>
    requestJson<{ output: string; link: TunnelLink }>(
      'POST',
      '/panel/api/admin/overtun/deploy',
      payload,
    ),
};
