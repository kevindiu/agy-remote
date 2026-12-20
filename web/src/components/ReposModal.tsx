import { useEffect, useState } from 'react';
import {
  Download,
  FolderGit2,
  GitBranch,
  Loader2,
  Lock,
  MessageSquarePlus,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api';
import { GitHubConnectBox } from './GitHubConnectBox';
import type { GHRepo, GitStatus, WorkspaceInfo } from '../types';

interface Props {
  open: boolean;
  onClose: () => void;
  onStartChat: (cwd: string) => void;
}

type Tab = 'github' | 'local' | 'manual';

export function ReposModal({ open, onClose, onStartChat }: Props) {
  const [tab, setTab] = useState<Tab>('github');
  const [gitStatus, setGitStatus] = useState<GitStatus | null>(null);
  const [ghRepos, setGhRepos] = useState<GHRepo[]>([]);
  const [ghQuery, setGhQuery] = useState('');
  const [ghLoading, setGhLoading] = useState(false);

  const [workspaces, setWorkspaces] = useState<WorkspaceInfo[]>([]);
  const [root, setRoot] = useState('/workspaces');

  const [showNewRepo, setShowNewRepo] = useState(false);
  const [newRepoName, setNewRepoName] = useState('');
  const [newRepoDesc, setNewRepoDesc] = useState('');
  const [newRepoPrivate, setNewRepoPrivate] = useState(true);

  const [newName, setNewName] = useState('');
  const [gitUrl, setGitUrl] = useState('');

  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [infoMsg, setInfoMsg] = useState('');

  const loadLocal = async () => {
    const res = await api.listWorkspaces();
    setRoot(res.root);
    setWorkspaces(res.workspaces);
  };

  const loadGitHub = async (refresh = false) => {
    setGhLoading(true);
    setError('');
    try {
      const st = await api.gitStatus();
      setGitStatus(st);
      if (st.signedIn) {
        const res = await api.listGHRepos(ghQuery, refresh);
        setGhRepos(res.repos);
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setGhLoading(false);
    }
  };

  useEffect(() => {
    if (!open) return;
    setError('');
    setInfoMsg('');
    loadLocal().catch((e) => setError(String(e)));
    void loadGitHub(false);
  }, [open]);

  useEffect(() => {
    if (!open || tab !== 'github' || !gitStatus?.signedIn) return;
    const t = window.setTimeout(() => {
      api
        .listGHRepos(ghQuery, false)
        .then((res) => setGhRepos(res.repos))
        .catch(() => {});
    }, 180);
    return () => window.clearTimeout(t);
  }, [ghQuery, tab, open, gitStatus?.signedIn]);

  if (!open) return null;

  const handleCreateGHRepo = async () => {
    if (!newRepoName.trim()) return;
    setBusy(true);
    setError('');
    setInfoMsg('');
    try {
      const created = await api.createGHRepo(newRepoName.trim(), newRepoDesc.trim(), newRepoPrivate);
      setNewRepoName('');
      setNewRepoDesc('');
      setShowNewRepo(false);
      await loadLocal();
      const res = await api.listGHRepos(ghQuery, true);
      setGhRepos(res.repos);
      setInfoMsg(`Created & cloned ${created.name}.`);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleClone = async (repo: GHRepo, openChatAfter: boolean) => {
    setBusy(true);
    setError('');
    setInfoMsg('');
    try {
      let cwd = repo.localPath;
      if (!cwd) {
        const cloned = await api.cloneGHRepo(repo.nameWithOwner, repo.name);
        cwd = cloned.path;
        await loadLocal();
        const res = await api.listGHRepos(ghQuery, false);
        setGhRepos(res.repos);
        setInfoMsg(`Cloned ${repo.nameWithOwner}.`);
      }
      if (openChatAfter && cwd) {
        onStartChat(cwd);
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleSync = async (cwd: string, label: string) => {
    setBusy(true);
    setError('');
    setInfoMsg('');
    try {
      const updated = await api.pullWorkspace(cwd);
      await loadLocal();
      setInfoMsg(`Synced ${label} (${updated.branch || 'HEAD'}).`);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteLocal = async (cwd: string, label: string) => {
    if (!window.confirm(`Delete local clone of "${label}" from ${root}? (Your GitHub repo is NOT affected.)`)) {
      return;
    }
    setBusy(true);
    setError('');
    setInfoMsg('');
    try {
      await api.deleteWorkspace(cwd);
      await loadLocal();
      if (gitStatus?.signedIn) {
        const res = await api.listGHRepos(ghQuery, false);
        setGhRepos(res.repos);
      }
      setInfoMsg(`Removed local clone "${label}".`);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleManualAdd = async () => {
    if (!newName.trim() && !gitUrl.trim()) return;
    setBusy(true);
    setError('');
    setInfoMsg('');
    try {
      const ws = await api.createWorkspace(newName.trim(), gitUrl.trim());
      await loadLocal();
      setNewName('');
      setGitUrl('');
      setTab('local');
      setInfoMsg(`Added workspace ${ws.name}.`);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 backdrop-blur-xs flex items-end sm:items-center justify-center sm:p-4"
      onClick={onClose}
    >
      <div
        className="w-full sm:max-w-2xl h-[88dvh] rounded-t-3xl sm:rounded-2xl bg-[#11151f] border border-white/10 flex flex-col overflow-hidden safe-bottom"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between px-4 py-3 border-b border-white/10 shrink-0">
          <div>
            <h3 className="font-semibold text-base">Repos &amp; GitHub</h3>
            <p className="text-[11px] text-zinc-400">Clone, create, sync, or remove local copies in {root}</p>
          </div>
          <button type="button" onClick={onClose} className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="px-4 pt-3 shrink-0 space-y-2">
          <div className="grid grid-cols-3 gap-1 p-1 rounded-xl bg-black/30 border border-white/10 text-xs">
            {(
              [
                ['github', 'GitHub'],
                ['local', `Local (${workspaces.length})`],
                ['manual', 'URL / Folder'],
              ] as const
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                onClick={() => setTab(id)}
                className={`py-1.5 rounded-lg font-medium transition ${
                  tab === id
                    ? 'bg-sky-500/20 text-sky-300 border border-sky-500/30'
                    : 'text-zinc-400 hover:text-zinc-200'
                }`}
              >
                {label}
              </button>
            ))}
          </div>

          {error && (
            <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2 break-words">
              {error}
            </div>
          )}
          {infoMsg && (
            <div className="text-xs rounded-xl bg-emerald-500/10 border border-emerald-500/30 text-emerald-200 px-3 py-2">
              {infoMsg}
            </div>
          )}
        </div>

        <div className="flex-1 min-h-0 overflow-y-auto p-4 space-y-3">
          {tab === 'github' && (
            <>
              {!gitStatus?.signedIn ? (
                <div className="rounded-2xl border border-white/10 bg-white/[0.02] p-4 space-y-3">
                  <div className="flex items-center gap-2 text-sm font-semibold text-zinc-100">
                    <GitBranch className="h-4 w-4 text-sky-400" />
                    Sign in to GitHub
                  </div>
                  <p className="text-xs text-zinc-400">
                    Browse your public &amp; private repositories, create new repos, and clone directly into your workspace.
                  </p>
                  <GitHubConnectBox
                    onConnected={(st) => {
                      setGitStatus(st);
                      void loadGitHub(true);
                    }}
                  />
                </div>
              ) : (
                <>
                  <div className="flex items-center gap-2">
                    <div className="relative flex-1">
                      <Search className="h-3.5 w-3.5 text-zinc-500 absolute left-3 top-1/2 -translate-y-1/2" />
                      <input
                        value={ghQuery}
                        onChange={(e) => setGhQuery(e.target.value)}
                        placeholder={`Search ${gitStatus.login ? `@${gitStatus.login}` : 'GitHub'} repos…`}
                        className="w-full rounded-xl bg-black/30 border border-white/10 pl-8 pr-3 py-2 text-xs focus:outline-none focus:border-sky-500"
                      />
                    </div>
                    <button
                      type="button"
                      onClick={() => setShowNewRepo((v) => !v)}
                      className="flex items-center gap-1 px-3 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 text-white text-xs font-semibold shrink-0"
                    >
                      <Plus className="h-3.5 w-3.5" />
                      New Repo
                    </button>
                    <button
                      type="button"
                      onClick={() => void loadGitHub(true)}
                      className="p-2 rounded-xl bg-white/5 hover:bg-white/10 border border-white/10 text-zinc-300 shrink-0"
                      title="Refresh repos"
                    >
                      <RefreshCw className={`h-4 w-4 ${ghLoading ? 'animate-spin' : ''}`} />
                    </button>
                  </div>

                  {showNewRepo && (
                    <div className="rounded-2xl border border-sky-500/30 bg-sky-500/5 p-3.5 space-y-2.5">
                      <div className="text-xs font-semibold text-sky-200">Create GitHub Repository</div>
                      <input
                        value={newRepoName}
                        onChange={(e) => setNewRepoName(e.target.value)}
                        placeholder="repo-name"
                        className="w-full rounded-xl bg-black/40 border border-white/10 px-3 py-2 text-xs font-mono focus:outline-none focus:border-sky-500"
                      />
                      <input
                        value={newRepoDesc}
                        onChange={(e) => setNewRepoDesc(e.target.value)}
                        placeholder="Description (optional)"
                        className="w-full rounded-xl bg-black/40 border border-white/10 px-3 py-2 text-xs focus:outline-none focus:border-sky-500"
                      />
                      <div className="flex items-center justify-between pt-0.5">
                        <label className="flex items-center gap-1.5 text-xs text-zinc-300 cursor-pointer">
                          <input
                            type="checkbox"
                            checked={newRepoPrivate}
                            onChange={(e) => setNewRepoPrivate(e.target.checked)}
                            className="rounded accent-sky-500"
                          />
                          Private repo
                        </label>
                        <button
                          type="button"
                          disabled={busy || !newRepoName.trim()}
                          onClick={() => void handleCreateGHRepo()}
                          className="px-3.5 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-40 text-white text-xs font-semibold"
                        >
                          Create &amp; Clone
                        </button>
                      </div>
                    </div>
                  )}

                  <div className="space-y-1.5">
                    {ghLoading && ghRepos.length === 0 ? (
                      <div className="flex justify-center py-10">
                        <Loader2 className="h-5 w-5 animate-spin text-zinc-400" />
                      </div>
                    ) : ghRepos.length === 0 ? (
                      <div className="text-center text-xs text-zinc-500 py-10">No repositories found.</div>
                    ) : (
                      ghRepos.map((repo) => (
                        <div
                          key={repo.nameWithOwner}
                          className="flex items-center gap-2 rounded-xl border border-white/10 bg-white/[0.03] px-3 py-2.5"
                        >
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center gap-1.5 text-sm font-medium text-zinc-100">
                              {repo.isPrivate && <Lock className="h-3.5 w-3.5 text-amber-400 shrink-0" />}
                              <span className="truncate">{repo.nameWithOwner}</span>
                              {repo.localPath && (
                                <span className="text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-300 shrink-0">
                                  Cloned
                                </span>
                              )}
                            </div>
                            <div className="flex items-center gap-2 mt-0.5 text-[11px] text-zinc-500">
                              {repo.defaultBranch && (
                                <span className="font-mono shrink-0">{repo.defaultBranch}</span>
                              )}
                              {repo.description && <span className="truncate">{repo.description}</span>}
                            </div>
                          </div>
                          <div className="flex items-center gap-1 shrink-0">
                            {repo.localPath ? (
                              <>
                                <button
                                  type="button"
                                  disabled={busy}
                                  onClick={() => void handleClone(repo, true)}
                                  className="flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-sky-500/20 hover:bg-sky-500/30 text-sky-300 text-xs font-medium disabled:opacity-40"
                                  title="Start chat in this repo"
                                >
                                  <MessageSquarePlus className="h-3.5 w-3.5" />
                                  <span className="hidden sm:inline">Chat</span>
                                </button>
                                <button
                                  type="button"
                                  disabled={busy}
                                  onClick={() => void handleSync(repo.localPath!, repo.name)}
                                  className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400 hover:text-sky-300 disabled:opacity-40"
                                  title="Pull latest"
                                >
                                  <RefreshCw className="h-4 w-4" />
                                </button>
                                <button
                                  type="button"
                                  disabled={busy}
                                  onClick={() => void handleDeleteLocal(repo.localPath!, repo.name)}
                                  className="p-1.5 rounded-lg hover:bg-rose-500/20 text-zinc-500 hover:text-rose-400 disabled:opacity-40"
                                  title="Remove local clone"
                                >
                                  <Trash2 className="h-4 w-4" />
                                </button>
                              </>
                            ) : (
                              <>
                                <button
                                  type="button"
                                  disabled={busy}
                                  onClick={() => void handleClone(repo, false)}
                                  className="flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-white/10 hover:bg-white/15 text-zinc-200 text-xs font-medium disabled:opacity-40"
                                >
                                  <Download className="h-3.5 w-3.5" />
                                  Clone
                                </button>
                                <button
                                  type="button"
                                  disabled={busy}
                                  onClick={() => void handleClone(repo, true)}
                                  className="flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-sky-500 hover:bg-sky-400 text-white text-xs font-medium disabled:opacity-40"
                                  title="Clone and start chat"
                                >
                                  <MessageSquarePlus className="h-3.5 w-3.5" />
                                  <span className="hidden sm:inline">Chat</span>
                                </button>
                              </>
                            )}
                          </div>
                        </div>
                      ))
                    )}
                  </div>
                </>
              )}
            </>
          )}

          {tab === 'local' && (
            <div className="space-y-1.5">
              {workspaces.length === 0 ? (
                <div className="rounded-xl border border-dashed border-white/10 py-10 text-center text-xs text-zinc-500">
                  No local workspaces yet. Clone a repo from the GitHub or URL tab.
                </div>
              ) : (
                workspaces.map((ws) => (
                  <div
                    key={ws.path}
                    className="flex items-center gap-2.5 rounded-xl border border-white/10 bg-white/[0.03] px-3 py-2.5"
                  >
                    <FolderGit2 className="h-4 w-4 text-sky-400 shrink-0" />
                    <div className="min-w-0 flex-1">
                      <div className="text-sm font-medium text-zinc-100 truncate">{ws.name}</div>
                      {ws.branch && (
                        <div className="flex items-center gap-1 text-[11px] text-zinc-400 mt-0.5">
                          <GitBranch className="h-3 w-3" />
                          <span>{ws.branch}</span>
                          {ws.dirtyCount > 0 && <span className="text-amber-400">*{ws.dirtyCount}</span>}
                        </div>
                      )}
                    </div>
                    <div className="flex items-center gap-1 shrink-0">
                      <button
                        type="button"
                        disabled={busy}
                        onClick={() => onStartChat(ws.path)}
                        className="flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-sky-500/20 hover:bg-sky-500/30 text-sky-300 text-xs font-medium disabled:opacity-40"
                      >
                        <MessageSquarePlus className="h-3.5 w-3.5" />
                        <span className="hidden sm:inline">Chat</span>
                      </button>
                      {ws.isGit && (
                        <button
                          type="button"
                          disabled={busy}
                          onClick={() => void handleSync(ws.path, ws.name)}
                          className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400 hover:text-sky-300 disabled:opacity-40"
                          title="Pull latest"
                        >
                          <RefreshCw className="h-4 w-4" />
                        </button>
                      )}
                      <button
                        type="button"
                        disabled={busy}
                        onClick={() => void handleDeleteLocal(ws.path, ws.name)}
                        className="p-1.5 rounded-lg hover:bg-rose-500/20 text-zinc-500 hover:text-rose-400 disabled:opacity-40"
                        title="Delete local copy"
                      >
                        <Trash2 className="h-4 w-4" />
                      </button>
                    </div>
                  </div>
                ))
              )}
            </div>
          )}

          {tab === 'manual' && (
            <div className="rounded-2xl border border-white/10 bg-white/[0.02] p-4 space-y-3">
              <div>
                <div className="text-sm font-semibold text-zinc-100">Clone git URL or create empty folder</div>
                <p className="text-xs text-zinc-400 mt-0.5">Works with any HTTPS / SSH git repository.</p>
              </div>
              <input
                value={gitUrl}
                onChange={(e) => setGitUrl(e.target.value)}
                placeholder="https://github.com/user/repo.git (optional)"
                className="w-full rounded-xl bg-black/30 border border-white/10 px-3 py-2 text-xs focus:outline-none focus:border-sky-500"
              />
              <div className="flex gap-2">
                <input
                  value={newName}
                  onChange={(e) => setNewName(e.target.value)}
                  placeholder="Folder name (optional for clone)"
                  className="flex-1 rounded-xl bg-black/30 border border-white/10 px-3 py-2 text-xs focus:outline-none focus:border-sky-500"
                />
                <button
                  type="button"
                  disabled={busy || (!newName.trim() && !gitUrl.trim())}
                  onClick={() => void handleManualAdd()}
                  className="px-4 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-40 text-white text-xs font-semibold"
                >
                  Add
                </button>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
