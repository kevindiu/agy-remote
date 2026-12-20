export interface ConfigChoice {
  value: string;
  name: string;
  description?: string;
}

export interface ConfigOption {
  id: string;
  name: string;
  category: string;
  type: string;
  currentValue: string;
  options: ConfigChoice[];
}

export interface AvailableCommand {
  name: string;
  description: string;
}

export interface Session {
  id: string;
  title: string;
  cwd: string;
  status: 'idle' | 'running' | 'waiting_permission' | 'error' | string;
  modelId: string;
  thoughtLevel: string;
  mode: string;
  configOptions: ConfigOption[];
  availableCommands: AvailableCommand[];
  contextUsed: number;
  contextSize: number;
  pinned: boolean;
  archived: boolean;
  unreadCount: number;
  lastSeq: number;
  lastMessagePreview: string;
  createdAt: string;
  updatedAt: string;
}

export interface PromptPart {
  type: 'text' | 'image';
  text?: string;
  data?: string;
  mimeType?: string;
}

export interface PermissionOption {
  optionId: string;
  name: string;
  kind: string;
}

export interface PendingPermission {
  requestId: string;
  sessionId: string;
  toolCall: {
    toolCallId?: string;
    name?: string;
    title?: string;
    kind?: string;
    args?: Record<string, unknown>;
    rawInput?: Record<string, unknown>;
  };
  options: PermissionOption[];
}

export interface SessionEvent {
  id?: number;
  sessionId: string;
  seq: number;
  eventType:
    | 'user'
    | 'assistant'
    | 'thought'
    | 'tool_call'
    | 'permission_request'
    | 'permission_resolved'
    | 'turn_complete'
    | 'error'
    | string;
  payload: Record<string, unknown>;
  createdAt?: string;
}

export interface SearchResult {
  session: Session;
  snippet: string;
}

export interface WorkspaceInfo {
  name: string;
  path: string;
  isGit: boolean;
  branch?: string;
  dirtyCount: number;
}

export interface GitStatus {
  signedIn: boolean;
  login?: string;
  viaEnv: boolean;
  gitName?: string;
  gitEmail?: string;
}

export interface GHDeviceLoginState {
  status: 'idle' | 'starting' | 'waiting_browser' | 'done' | 'failed' | string;
  code?: string;
  url?: string;
  message?: string;
}

export interface GHRepo {
  nameWithOwner: string;
  name: string;
  url: string;
  isPrivate: boolean;
  defaultBranch: string;
  updatedAt: string;
  description: string;
  localPath?: string;
}

export interface BranchList {
  isGit: boolean;
  current: string;
  branches: string[];
}

export interface CreateSessionOptions {
  cwd: string;
  title?: string;
  branch?: string;
  newBranch?: string;
  pull?: boolean;
  useWorktree?: boolean;
}

export interface DiffResult {
  cwd: string;
  branch: string;
  files: { status: string; path: string }[];
  diff: string;
  truncated: boolean;
}

export interface MeResponse {
  user: { login: string; method: string };
  mode: string;
  passwordEnabled: boolean;
  agySignedIn: boolean;
  acpRunning: boolean;
  agentInfo?: { agentInfo?: { name: string; version: string } } | null;
  toolsAvailable: boolean;
  pushConfigured: boolean;
}

export interface AgyLoginState {
  status: 'idle' | 'starting' | 'waiting_code' | 'done' | 'failed' | string;
  url?: string;
  message?: string;
}

export interface UsageBucket {
  id: string;
  name: string;
  description?: string;
  window: string;
  remaining_fraction: number;
  reset_time?: string;
}

export interface UsageGroup {
  name: string;
  description?: string;
  buckets: UsageBucket[];
}

export interface UsageResponse {
  command?: {
    data?: {
      description?: string;
      groups?: UsageGroup[];
    };
  };
}

export interface InstalledTool {
  name: string;
  version: string;
  requestedVersion: string;
  installed: boolean;
  active: boolean;
  installPath?: string;
}

export interface OutdatedTool {
  name: string;
  requested: string;
  current: string;
  bump?: string;
  latest: string;
}

export interface RegistryTool {
  name: string;
  backend?: string;
}

export interface ToolJob {
  id: string;
  action: 'install' | 'remove' | 'upgrade' | 'prune' | string;
  target: string;
  status: 'running' | 'succeeded' | 'failed' | string;
  log: string;
  error?: string;
  startedAt: string;
  finishedAt?: string;
}

export interface WSMessage {
  type:
    | 'catchup'
    | 'event'
    | 'session_updated'
    | 'permission_request'
    | 'permission_resolved'
    | 'tools_job_update'
    | 'pong';
  sessionId?: string;
  seq?: number;
  eventType?: string;
  payload?: Record<string, unknown>;
  events?: SessionEvent[];
  session?: Session;
  permission?: PendingPermission;
  pendingPermissions?: PendingPermission[];
  requestId?: string;
  job?: ToolJob;
  createdAt?: string;
}
