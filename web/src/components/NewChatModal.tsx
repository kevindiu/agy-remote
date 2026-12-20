import { useEffect, useState } from 'react';
import {
  FolderGit2,
  FolderPlus,
  GitBranch,
  Loader2,
  Lock,
  RefreshCw,
  Search,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { CreateSessionOptions, GHRepo, GitStatus, WorkspaceInfo } from '../types';

interface Props {
  open: boolean;
  onClose: () => void;
  onCreate: (opts: CreateSessionOptions) => Promise<void>;
}

type Tab = 'local' | 'github' | 'manual';

export function NewChatModal({ open, onClose, onCreate }: Props) {
  const [tab, setTab] = useState<Tab>('local');
  const [workspaces, setWorkspaces] = useState<WorkspaceInfo[]>([]);
  const [root, setRoot] = useState('/workspaces');
  const [selectedCwd, setSelectedCwd] = useState('');
  const [selectedIsGit, setSelectedIsGit] = useState(false);

  // GitHub state
  const [gitStatus, setGitStatus] = useState<GitStatus | null>(null);
  const [ghRepos, setGhRepos] = useState<GHRepo[]>([]);
  const [ghQuery, setGhQuery] = useState('');
  const [ghLoading, setGhLoading] = useState(false);
  const [selectedRepo, setSelectedRepo] = useState<GHRepo | null>(null);
  const [tokenInput, setTokenInput] = useState('');

  // Manual URL/folder state
  const [newName, setNewName] = useState('');
  const [gitUrl, setGitUrl] = useState('');

  // Branch / Pull / Worktree options
  const [title, setTitle] = useState('');
  const [branches, setBranches] = useState<string[]>([]);
  const [baseBranch, setBaseBranch] = useState('');
  const [newBranch, setNewBranch] = useState('');
  const [pullFirst, setPullFirst] = useState(false);
  const [useWorktree, setUseWorktree] = useState(false);

  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const loadLocal = async () => {
    const res = await api.listWorkspaces();
    setRoot(res.root);
    setWorkspaces(res.workspaces);
    if (!selectedCwd && !selectedRepo) {
      if (res.workspaces.length > 0) {
        setSelectedCwd(res.workspaces[0].path);
        setSelectedIsGit(res.workspaces[0].isGit);
      } else {
        setSelectedCwd(res.root);
        setSelectedIsGit(false);
      }
    }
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
    loadLocal().catch((e) => setError(String(e)));
    api.gitStatus().then(setGitStatus).catch(() => {});
  }, [open]);

  useEffect(() => {
    if (!open || tab !== 'github') return;
    void loadGitHub(false);
  }, [open, tab]);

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

  // Fetch branches when a local git workspace is selected
  useEffect(() => {
    if (!open) return;
    if (selectedRepo) {
      if (selectedRepo.localPath) {
        api
          .listBranches(selectedRepo.localPath)
          .then((res) => {
            setBranches(res.branches);
            setBaseBranch(res.current || selectedRepo.defaultBranch || '');
          })
          .catch(() => setBranches([]));
      } else {
        setBranches(selectedRepo.defaultBranch ? [selectedRepo.defaultBranch] : []);
        setBaseBranch(selectedRepo.defaultBranch || '');
      }
      return;
    }
    if (!selectedIsGit || !selectedCwd) {
      setBranches([]);
      setBaseBranch('');
      return;
    }
    api
      .listBranches(selectedCwd)
      .then((res) => {
        setBranches(res.branches);
        setBaseBranch(res.current || '');
      })
      .catch(() => {
        setBranches([]);
        setBaseBranch('');
      });
  }, [open, selectedCwd, selectedIsGit, selectedRepo]);

  if (!open) return null;

  const showGitOptions = Boolean(selectedRepo || selectedIsGit);

  const handleConnectInline = async () => {
    if (!tokenInput.trim()) return;
    setBusy(true);
    setError('');
    try {
      const st = await api.gitLogin(tokenInput.trim());
      setGitStatus(st);
      setTokenInput('');
      if (st.signedIn) {
        const res = await api.listGHRepos('', true);
        setGhRepos(res.repos);
      }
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
    try {
      const ws = await api.createWorkspace(newName.trim(), gitUrl.trim());
      setWorkspaces((prev) => [...prev.filter((w) => w.path !== ws.path), ws]);
      setSelectedRepo(null);
      setSelectedCwd(ws.path);
      setSelectedIsGit(ws.isGit);
      setNewName('');
      setGitUrl('');
      setTab('local');
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleStart = async () => {
    setBusy(true);
    setError('');
    try {
      let cwd = selectedCwd || root;
      if (selectedRepo) {
        if (selectedRepo.localPath) {
          cwd = selectedRepo.localPath;
        } else {
          const cloned = await api.cloneGHRepo(selectedRepo.nameWithOwner, selectedRepo.name);
          cwd = cloned.path;
        }
      }

      const opts: CreateSessionOptions = {
        cwd,
        title: title.trim() || undefined,
      };
      if (showGitOptions) {
        if (baseBranch.trim()) opts.branch = baseBranch.trim();
        if (newBranch.trim()) opts.newBranch = newBranch.trim();
        if (pullFirst) opts.pull = true;
        if (useWorktree) opts.useWorktree = true;
      }
      await onCreate(opts);
      setTitle('');
      setNewBranch('');
      setPullFirst(false);
      setUseWorktree(false);
      setSelectedRepo(null);
      onClose();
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
        className="w-full sm:max-w-lg rounded-t-3xl sm:rounded-2xl bg-[#131722] border border-white/10 p-4 safe-bottom max-h-[90dvh] flex flex-col gap-3"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between shrink-0">
          <h3 className="font-semibold text-base">New Conversation</h3>
          <button type="button" onClick={onClose} className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400">
            <X className="h-4 w-4" />
          </button>
        </div>

        {error && (
          <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2 shrink-0">
            {error}
          </div>
        )}

        <div className="flex-1 min-h-0 overflow-y-auto space-y-3 pr-0.5">
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-zinc-400">Title (optional)</label>
            <input
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="Auto-generated if empty"
              className="w-full rounded-xl bg-white/5 border border-white/10 px-3 py-2 text-sm focus:outline-none focus:border-sky-500/60"
            />
          </div>

          {/* Source tabs */}
          <div className="grid grid-cols-3 gap-1 p-1 rounded-xl bg-black/30 border border-white/10 text-xs">
            {(
              [
                ['local', 'Local'],
                ['github', 'GitHub'],
                ['manual', 'URL / Folder'],
              ] as const
            ).map(([id, label]) => (
              <button
                key={id}
                type="button"
                onClick={() => setTab(id)}
                className={`py-1.5 rounded-lg font-medium transition ${
                  tab === id ? 'bg-sky-500/20 text-sky-300 border border-sky-500/30' : 'text-zinc-400 hover:text-zinc-200'
                }`}
              >
                {label}
              </button>
            ))}
          </div>

          {tab === 'local' && (
            <div className="space-y-1 max-h-48 overflow-y-auto">
              <button
                type="button"
                onClick={() => {
                  setSelectedRepo(null);
                  setSelectedCwd(root);
                  setSelectedIsGit(false);
                }}
                className={`w-full flex items-center gap-2 px-3 py-2 rounded-xl text-left text-sm border ${
                  !selectedRepo && selectedCwd === root
                    ? 'bg-sky-500/15 border-sky-500/40 text-white'
                    : 'bg-white/[0.03] border-white/5 text-zinc-300'
                }`}
              >
                <FolderPlus className="h-4 w-4 text-zinc-400" />
                <span className="truncate">/ (root workspace)</span>
              </button>
              {workspaces.map((ws) => (
                <button
                  key={ws.path}
                  type="button"
                  onClick={() => {
                    setSelectedRepo(null);
                    setSelectedCwd(ws.path);
                    setSelectedIsGit(ws.isGit);
                  }}
                  className={`w-full flex items-center gap-2 px-3 py-2 rounded-xl text-left text-sm border ${
                    !selectedRepo && selectedCwd === ws.path
                      ? 'bg-sky-500/15 border-sky-500/40 text-white'
                      : 'bg-white/[0.03] border-white/5 text-zinc-300'
                  }`}
                >
                  <FolderGit2 className="h-4 w-4 text-sky-400 shrink-0" />
                  <span className="truncate flex-1">{ws.name}</span>
                  {ws.branch && (
                    <span className="flex items-center gap-1 text-[11px] text-zinc-400 shrink-0">
                      <GitBranch className="h-3 w-3" />
                      {ws.branch}
                      {ws.dirtyCount > 0 && <span className="text-amber-400">*{ws.dirtyCount}</span>}
                    </span>
                  )}
                </button>
              ))}
            </div>
          )}

          {tab === 'github' && (
            <div className="space-y-2">
              {!gitStatus?.signedIn ? (
                <div className="rounded-xl border border-white/10 bg-white/[0.02] p-3 space-y-2">
                  <div className="flex items-center gap-2 text-xs font-medium text-zinc-200">
                    <GitBranch className="h-4 w-4 text-sky-400" />
                    Connect GitHub to browse &amp; clone private repos
                  </div>
                  <div className="flex gap-2">
                    <input
                      type="password"
                      value={tokenInput}
                      onChange={(e) => setTokenInput(e.target.value)}
                      placeholder="ghp_... or github_pat_..."
                      className="flex-1 rounded-lg bg-black/30 border border-white/10 px-3 py-1.5 text-xs font-mono focus:outline-none focus:border-sky-500"
                    />
                    <button
                      type="button"
                      disabled={busy || !tokenInput.trim()}
                      onClick={() => void handleConnectInline()}
                      className="px-3 py-1.5 rounded-lg bg-sky-500 hover:bg-sky-400 disabled:opacity-40 text-white text-xs font-semibold"
                    >
                      Connect
                    </button>
                  </div>
                </div>
              ) : (
                <>
                  <div className="flex gap-2">
                    <div className="relative flex-1">
                      <Search className="h-3.5 w-3.5 text-zinc-500 absolute left-3 top-1/2 -translate-y-1/2" />
                      <input
                        value={ghQuery}
                        onChange={(e) => setGhQuery(e.target.value)}
                        placeholder={`Search ${gitStatus.login ? `@${gitStatus.login}` : 'GitHub'} repos…`}
                        className="w-full rounded-xl bg-black/30 border border-white/10 pl-8 pr-3 py-1.5 text-xs focus:outline-none focus:border-sky-500"
                      />
                    </div>
                    <button
                      type="button"
                      onClick={() => void loadGitHub(true)}
                      className="p-2 rounded-xl bg-white/5 hover:bg-white/10 border border-white/10 text-zinc-300"
                      title="Refresh repos"
                    >
                      <RefreshCw className={`h-3.5 w-3.5 ${ghLoading ? 'animate-spin' : ''}`} />
                    </button>
                  </div>
                  <div className="space-y-1 max-h-48 overflow-y-auto">
                    {ghLoading && ghRepos.length === 0 ? (
                      <div className="flex justify-center py-6">
                        <Loader2 className="h-4 w-4 animate-spin text-zinc-400" />
                      </div>
                    ) : ghRepos.length === 0 ? (
                      <div className="text-center text-xs text-zinc-500 py-5">No repositories found.</div>
                    ) : (
                      ghRepos.map((repo) => {
                        const isSelected = selectedRepo?.nameWithOwner === repo.nameWithOwner;
                        return (
                          <button
                            key={repo.nameWithOwner}
                            type="button"
                            onClick={() => setSelectedRepo(repo)}
                            className={`w-full text-left px-3 py-2 rounded-xl border transition ${
                              isSelected
                                ? 'bg-sky-500/15 border-sky-500/40 text-white'
                                : 'bg-white/[0.03] border-white/5 text-zinc-200 hover:bg-white/5'
                            }`}
                          >
                            <div className="flex items-center gap-1.5 text-xs font-medium">
                              {repo.isPrivate && <Lock className="h-3 w-3 text-amber-400 shrink-0" />}
                              <span className="truncate flex-1">{repo.nameWithOwner}</span>
                              {repo.localPath && (
                                <span className="text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-300 shrink-0">
                                  Cloned
                                </span>
                              )}
                            </div>
                            {repo.description && (
                              <div className="text-[11px] text-zinc-500 truncate mt-0.5">{repo.description}</div>
                            )}
                          </button>
                        );
                      })
                    )}
                  </div>
                </>
              )}
            </div>
          )}

          {tab === 'manual' && (
            <div className="rounded-xl border border-white/10 bg-white/[0.02] p-3 space-y-2">
              <div className="text-xs font-medium text-zinc-300">Clone git URL or create empty folder</div>
              <input
                value={gitUrl}
                onChange={(e) => setGitUrl(e.target.value)}
                placeholder="https://github.com/user/repo.git (optional)"
                className="w-full rounded-lg bg-black/30 border border-white/10 px-3 py-1.5 text-xs focus:outline-none focus:border-sky-500/60"
              />
              <div className="flex gap-2">
                <input
                  value={newName}
                  onChange={(e) => setNewName(e.target.value)}
                  placeholder="Folder name (optional for clone)"
                  className="flex-1 rounded-lg bg-black/30 border border-white/10 px-3 py-1.5 text-xs focus:outline-none focus:border-sky-500/60"
                />
                <button
                  type="button"
                  disabled={busy || (!newName.trim() && !gitUrl.trim())}
                  onClick={() => void handleManualAdd()}
                  className="px-3 py-1.5 rounded-lg bg-white/10 hover:bg-white/20 disabled:opacity-40 text-xs font-medium"
                >
                  Add
                </button>
              </div>
            </div>
          )}

          {/* Git branch & worktree options */}
          {showGitOptions && (
            <div className="rounded-xl border border-white/10 bg-white/[0.02] p-3 space-y-2.5">
              <div className="flex items-center gap-1.5 text-xs font-semibold text-zinc-300">
                <GitBranch className="h-3.5 w-3.5 text-sky-400" />
                Git Options
                {selectedRepo && !selectedRepo.localPath && (
                  <span className="ml-auto text-[10px] font-normal text-zinc-400">Will clone on start</span>
                )}
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <div className="space-y-1">
                  <label className="text-[11px] text-zinc-400">Base branch</label>
                  <select
                    value={baseBranch}
                    onChange={(e) => setBaseBranch(e.target.value)}
                    className="w-full rounded-lg bg-black/40 border border-white/10 px-2.5 py-1.5 text-xs text-zinc-200 focus:outline-none focus:border-sky-500"
                  >
                    <option value="">Keep current</option>
                    {branches.map((b) => (
                      <option key={b} value={b}>
                        {b}
                      </option>
                    ))}
                  </select>
                </div>
                <div className="space-y-1">
                  <label className="text-[11px] text-zinc-400">New branch (optional)</label>
                  <input
                    value={newBranch}
                    onChange={(e) => setNewBranch(e.target.value)}
                    placeholder="feat/my-task"
                    className="w-full rounded-lg bg-black/40 border border-white/10 px-2.5 py-1.5 text-xs font-mono focus:outline-none focus:border-sky-500"
                  />
                </div>
              </div>

              <div className="flex flex-wrap gap-x-4 gap-y-2 pt-0.5 text-xs text-zinc-300">
                <label className="flex items-center gap-1.5 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={pullFirst}
                    onChange={(e) => setPullFirst(e.target.checked)}
                    className="rounded accent-sky-500"
                  />
                  Pull latest first
                </label>
                <label className="flex items-center gap-1.5 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={useWorktree}
                    onChange={(e) => setUseWorktree(e.target.checked)}
                    className="rounded accent-sky-500"
                  />
                  Create isolated Git Worktree
                </label>
              </div>
              {useWorktree && !newBranch.trim() && !baseBranch.trim() && (
                <div className="text-[11px] text-amber-300">
                  Pick a base branch or enter a new branch name to create a worktree.
                </div>
              )}
            </div>
          )}
        </div>

        <button
          type="button"
          disabled={busy || (useWorktree && !newBranch.trim() && !baseBranch.trim())}
          onClick={() => void handleStart()}
          className="w-full flex items-center justify-center gap-2 py-2.5 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-white font-medium text-sm shrink-0"
        >
          {busy && <Loader2 className="h-4 w-4 animate-spin" />}
          {selectedRepo && !selectedRepo.localPath ? 'Clone & Start Chat' : 'Start Chat'}
        </button>
      </div>
    </div>
  );
}
