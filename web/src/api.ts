import type {
  AgyLoginState,
  BranchList,
  CreateSessionOptions,
  DiffResult,
  GHDeviceLoginState,
  GHRepo,
  GitStatus,
  InstalledTool,
  MeResponse,
  OutdatedTool,
  PendingPermission,
  PromptPart,
  RegistryTool,
  SearchResult,
  Session,
  SessionEvent,
  ToolJob,
  UsageResponse,
  WorkspaceInfo,
  WSMessage,
} from './types';

class ApiError extends Error {
  status: number;
  needsPw?: boolean;
  constructor(status: number, message: string, needsPw?: boolean) {
    super(message);
    this.status = status;
    this.needsPw = needsPw;
  }
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
    credentials: 'same-origin',
  });
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!res.ok) {
    const obj = (data ?? {}) as { error?: string; needsPw?: string };
    throw new ApiError(res.status, obj.error || `HTTP ${res.status}`, obj.needsPw === 'true');
  }
  return data as T;
}

export { ApiError };

export const api = {
  me: () => req<MeResponse>('/api/v1/me'),
  login: (password: string) =>
    req<{ ok: boolean }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ password }),
    }),
  logout: () => req<{ ok: boolean }>('/api/v1/auth/logout', { method: 'POST' }),

  agyAuthStatus: () => req<{ signedIn: boolean; login: AgyLoginState }>('/api/v1/auth/agy/status'),
  agyAuthStart: () => req<AgyLoginState>('/api/v1/auth/agy/start', { method: 'POST' }),
  agyAuthCode: (code: string) =>
    req<{ signedIn: boolean; login: AgyLoginState }>('/api/v1/auth/agy/code', {
      method: 'POST',
      body: JSON.stringify({ code }),
    }),

  listSessions: (sync = false) =>
    req<{ sessions: Session[]; pendingPermissions: PendingPermission[] }>(
      `/api/v1/sessions${sync ? '?sync=true' : ''}`
    ),
  createSession: (opts: CreateSessionOptions) =>
    req<Session>('/api/v1/sessions', {
      method: 'POST',
      body: JSON.stringify(opts),
    }),
  patchSession: (id: string, patch: { title?: string; pinned?: boolean; archived?: boolean }) =>
    req<Session>(`/api/v1/sessions/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    }),
  deleteSession: (id: string) =>
    req<{ ok: boolean }>(`/api/v1/sessions/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  forkSession: (id: string) =>
    req<Session>(`/api/v1/sessions/${encodeURIComponent(id)}/fork`, {
      method: 'POST',
    }),
  setConfig: (id: string, configId: string, value: string) =>
    req<Session>(`/api/v1/sessions/${encodeURIComponent(id)}/config`, {
      method: 'POST',
      body: JSON.stringify({ configId, value }),
    }),
  sendPrompt: (id: string, parts: PromptPart[]) =>
    req<{ ok: boolean }>(`/api/v1/sessions/${encodeURIComponent(id)}/prompt`, {
      method: 'POST',
      body: JSON.stringify({ parts }),
    }),
  cancel: (id: string) =>
    req<{ ok: boolean }>(`/api/v1/sessions/${encodeURIComponent(id)}/cancel`, {
      method: 'POST',
    }),
  respondPermission: (id: string, requestId: string, optionId: string, cancelled = false) =>
    req<{ ok: boolean }>(`/api/v1/sessions/${encodeURIComponent(id)}/permission`, {
      method: 'POST',
      body: JSON.stringify({ requestId, optionId, cancelled }),
    }),
  listEvents: (id: string, afterSeq = 0) =>
    req<{ events: SessionEvent[]; pendingPermissions: PendingPermission[] }>(
      `/api/v1/sessions/${encodeURIComponent(id)}/events?after_seq=${afterSeq}`
    ),
  search: (q: string) => req<{ results: SearchResult[] }>(`/api/v1/search?q=${encodeURIComponent(q)}`),

  listWorkspaces: () => req<{ root: string; workspaces: WorkspaceInfo[] }>('/api/v1/workspaces'),
  createWorkspace: (name: string, gitUrl?: string) =>
    req<WorkspaceInfo>('/api/v1/workspaces', {
      method: 'POST',
      body: JSON.stringify({ name, gitUrl }),
    }),
  searchFiles: (cwd: string, q: string) =>
    req<{ files: string[] }>(
      `/api/v1/workspaces/files?cwd=${encodeURIComponent(cwd)}&q=${encodeURIComponent(q)}`
    ),
  gitDiff: (cwd: string) => req<DiffResult>(`/api/v1/workspaces/diff?cwd=${encodeURIComponent(cwd)}`),
  listBranches: (cwd: string) =>
    req<BranchList>(`/api/v1/workspaces/branches?cwd=${encodeURIComponent(cwd)}`),

  gitStatus: () => req<GitStatus>('/api/v1/git/status'),
  gitDeviceLoginStart: () =>
    req<GHDeviceLoginState>('/api/v1/git/login/device', { method: 'POST' }),
  gitDeviceLoginStatus: () =>
    req<{ state: GHDeviceLoginState; status: GitStatus }>('/api/v1/git/login/device'),
  gitLogin: (token: string, gitName?: string, gitEmail?: string) =>
    req<GitStatus>('/api/v1/git/login', {
      method: 'POST',
      body: JSON.stringify({ token, gitName: gitName ?? '', gitEmail: gitEmail ?? '' }),
    }),
  gitLogout: () => req<{ ok: boolean }>('/api/v1/git/logout', { method: 'POST' }),
  listGHRepos: (q = '', refresh = false) =>
    req<{ repos: GHRepo[] }>(
      `/api/v1/git/repos?q=${encodeURIComponent(q)}${refresh ? '&refresh=true' : ''}`
    ),
  createGHRepo: (name: string, description: string, isPrivate: boolean) =>
    req<WorkspaceInfo>('/api/v1/git/repos', {
      method: 'POST',
      body: JSON.stringify({ name, description, private: isPrivate }),
    }),
  cloneGHRepo: (repo: string, name?: string) =>
    req<WorkspaceInfo>('/api/v1/git/clone', {
      method: 'POST',
      body: JSON.stringify({ repo, name: name ?? '' }),
    }),
  pullWorkspace: (cwd: string) =>
    req<WorkspaceInfo>('/api/v1/workspaces/pull', {
      method: 'POST',
      body: JSON.stringify({ cwd }),
    }),
  deleteWorkspace: (cwd: string) =>
    req<{ ok: boolean }>('/api/v1/workspaces', {
      method: 'DELETE',
      body: JSON.stringify({ cwd }),
    }),

  usage: (refresh = false) => req<UsageResponse>(`/api/v1/usage${refresh ? '?refresh=true' : ''}`),

  vapidKey: () => req<{ publicKey: string }>('/api/v1/push/vapid-key'),
  subscribePush: (sub: PushSubscriptionJSON) =>
    req<{ ok: boolean }>('/api/v1/push/subscribe', {
      method: 'POST',
      body: JSON.stringify(sub),
    }),
  unsubscribePush: (endpoint: string) =>
    req<{ ok: boolean }>('/api/v1/push/subscribe', {
      method: 'DELETE',
      body: JSON.stringify({ endpoint }),
    }),
  testPush: () => req<{ ok: boolean }>('/api/v1/push/test', { method: 'POST' }),

  listTools: () =>
    req<{ available: boolean; tools: InstalledTool[]; jobs: ToolJob[]; error?: string }>('/api/v1/tools'),
  checkOutdatedTools: (bump = true) =>
    req<{ outdated: OutdatedTool[] }>(`/api/v1/tools/outdated?bump=${bump ? 'true' : 'false'}`),
  searchRegistry: (q: string) =>
    req<{ results: RegistryTool[] }>(`/api/v1/tools/registry?q=${encodeURIComponent(q)}`),
  listToolVersions: (tool: string) =>
    req<{ versions: string[] }>(`/api/v1/tools/versions?tool=${encodeURIComponent(tool)}`),
  installTool: (tool: string, version: string) =>
    req<{ job: ToolJob }>('/api/v1/tools/install', {
      method: 'POST',
      body: JSON.stringify({ tool, version }),
    }),
  removeTool: (tool: string) =>
    req<{ job: ToolJob }>('/api/v1/tools/remove', {
      method: 'POST',
      body: JSON.stringify({ tool }),
    }),
  upgradeTools: (tool?: string, bump = false) =>
    req<{ job: ToolJob }>('/api/v1/tools/upgrade', {
      method: 'POST',
      body: JSON.stringify({ tool: tool ?? '', bump }),
    }),
  pruneTools: () => req<{ job: ToolJob }>('/api/v1/tools/prune', { method: 'POST' }),
};

export function createWSConnection(
  onMessage: (msg: WSMessage) => void,
  onStatus: (connected: boolean) => void
) {
  let ws: WebSocket | null = null;
  let closed = false;
  let reconnectTimer: number | null = null;
  let activeSessionId = '';
  let lastSeq = 0;

  const connect = () => {
    if (closed) return;
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    ws = new WebSocket(`${proto}//${location.host}/api/v1/ws`);

    ws.onopen = () => {
      onStatus(true);
      send({ type: 'visibility', visible: document.visibilityState === 'visible' });
      if (activeSessionId) {
        send({ type: 'subscribe_session', sessionId: activeSessionId, afterSeq: lastSeq });
      }
    };

    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(String(ev.data)) as WSMessage;
        onMessage(msg);
      } catch {
        // ignore malformed frame
      }
    };

    ws.onclose = () => {
      onStatus(false);
      if (!closed) {
        reconnectTimer = window.setTimeout(connect, 1500);
      }
    };

    ws.onerror = () => {
      ws?.close();
    };
  };

  const send = (payload: Record<string, unknown>) => {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(payload));
    }
  };

  const onVisibility = () => {
    const visible = document.visibilityState === 'visible';
    send({ type: 'visibility', visible });
    if (visible && (!ws || ws.readyState !== WebSocket.OPEN)) {
      if (reconnectTimer) window.clearTimeout(reconnectTimer);
      connect();
    } else if (visible && activeSessionId) {
      send({ type: 'subscribe_session', sessionId: activeSessionId, afterSeq: lastSeq });
    }
  };

  document.addEventListener('visibilitychange', onVisibility);
  connect();

  return {
    subscribeSession(sessionId: string, afterSeq: number) {
      activeSessionId = sessionId;
      lastSeq = afterSeq;
      send({ type: 'subscribe_session', sessionId, afterSeq });
    },
    setLastSeq(seq: number) {
      if (seq > lastSeq) lastSeq = seq;
    },
    close() {
      closed = true;
      document.removeEventListener('visibilitychange', onVisibility);
      if (reconnectTimer) window.clearTimeout(reconnectTimer);
      ws?.close();
    },
  };
}
