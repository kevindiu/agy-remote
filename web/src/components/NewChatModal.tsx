import { useEffect, useState } from 'react';
import { FolderGit2, FolderPlus, GitBranch, Loader2, Settings2, X } from 'lucide-react';
import { api } from '../api';
import type { CreateSessionOptions, WorkspaceInfo } from '../types';

interface Props {
  open: boolean;
  initialCwd?: string;
  onClose: () => void;
  onManageRepos: () => void;
  onCreate: (opts: CreateSessionOptions) => Promise<void>;
}

export function NewChatModal({ open, initialCwd, onClose, onManageRepos, onCreate }: Props) {
  const [workspaces, setWorkspaces] = useState<WorkspaceInfo[]>([]);
  const [root, setRoot] = useState('/workspaces');
  const [selectedCwd, setSelectedCwd] = useState('');
  const [selectedIsGit, setSelectedIsGit] = useState(false);

  const [title, setTitle] = useState('');
  const [branches, setBranches] = useState<string[]>([]);
  const [baseBranch, setBaseBranch] = useState('');
  const [newBranch, setNewBranch] = useState('');
  const [pullFirst, setPullFirst] = useState(false);
  const [useWorktree, setUseWorktree] = useState(false);

  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    setError('');
    api
      .listWorkspaces()
      .then((res) => {
        setRoot(res.root);
        setWorkspaces(res.workspaces);
        if (initialCwd) {
          const match = res.workspaces.find((w) => w.path === initialCwd);
          setSelectedCwd(initialCwd);
          setSelectedIsGit(match ? match.isGit : initialCwd !== res.root);
        } else if (res.workspaces.length > 0) {
          setSelectedCwd(res.workspaces[0].path);
          setSelectedIsGit(res.workspaces[0].isGit);
        } else {
          setSelectedCwd(res.root);
          setSelectedIsGit(false);
        }
      })
      .catch((e) => setError(String(e)));
  }, [open, initialCwd]);

  useEffect(() => {
    if (!open || !selectedIsGit || !selectedCwd) {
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
  }, [open, selectedCwd, selectedIsGit]);

  if (!open) return null;

  const handleStart = async () => {
    setBusy(true);
    setError('');
    try {
      const opts: CreateSessionOptions = {
        cwd: selectedCwd || root,
        title: title.trim() || undefined,
      };
      if (selectedIsGit) {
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
        className="w-full sm:max-w-lg rounded-t-3xl sm:rounded-2xl bg-[#131722] border border-white/10 p-4 safe-bottom max-h-[88dvh] flex flex-col gap-3"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between shrink-0">
          <h3 className="font-semibold text-base">New Conversation</h3>
          <button type="button" onClick={onClose} className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400">
            <X className="h-4 w-4" />
          </button>
        </div>

        {error && (
          <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2 shrink-0 break-words">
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

          <div className="space-y-1.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-medium text-zinc-400">Workspace</span>
              <button
                type="button"
                onClick={onManageRepos}
                className="flex items-center gap-1 text-[11px] font-medium text-sky-400 hover:text-sky-300"
              >
                <Settings2 className="h-3 w-3" />
                Manage GitHub / Repos
              </button>
            </div>

            <div className="space-y-1 max-h-48 overflow-y-auto">
              <button
                type="button"
                onClick={() => {
                  setSelectedCwd(root);
                  setSelectedIsGit(false);
                }}
                className={`w-full flex items-center gap-2 px-3 py-2 rounded-xl text-left text-sm border ${
                  selectedCwd === root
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
                    setSelectedCwd(ws.path);
                    setSelectedIsGit(ws.isGit);
                  }}
                  className={`w-full flex items-center gap-2 px-3 py-2 rounded-xl text-left text-sm border ${
                    selectedCwd === ws.path
                      ? 'bg-sky-500/15 border-sky-500/40 text-white'
                      : 'bg-white/[0.03] border-white/5 text-zinc-300 hover:bg-white/5'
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
          </div>

          {selectedIsGit && (
            <div className="rounded-xl border border-white/10 bg-white/[0.02] p-3 space-y-2.5">
              <div className="flex items-center gap-1.5 text-xs font-semibold text-zinc-300">
                <GitBranch className="h-3.5 w-3.5 text-sky-400" />
                Git Options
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
          Start Chat
        </button>
      </div>
    </div>
  );
}
