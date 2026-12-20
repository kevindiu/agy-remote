import { useEffect, useState } from 'react';
import { FolderGit2, FolderPlus, GitBranch, Loader2, X } from 'lucide-react';
import { api } from '../api';
import type { WorkspaceInfo } from '../types';

interface Props {
  open: boolean;
  onClose: () => void;
  onCreate: (cwd: string, title?: string) => Promise<void>;
}

export function NewChatModal({ open, onClose, onCreate }: Props) {
  const [workspaces, setWorkspaces] = useState<WorkspaceInfo[]>([]);
  const [root, setRoot] = useState('/workspaces');
  const [selected, setSelected] = useState('');
  const [title, setTitle] = useState('');
  const [newName, setNewName] = useState('');
  const [gitUrl, setGitUrl] = useState('');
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
        if (res.workspaces.length > 0 && !selected) {
          setSelected(res.workspaces[0].path);
        } else if (!selected) {
          setSelected(res.root);
        }
      })
      .catch((e) => setError(String(e)));
  }, [open]);

  if (!open) return null;

  const handleClone = async () => {
    if (!newName.trim() && !gitUrl.trim()) return;
    setBusy(true);
    setError('');
    try {
      const ws = await api.createWorkspace(newName.trim(), gitUrl.trim());
      setWorkspaces((prev) => [...prev.filter((w) => w.path !== ws.path), ws]);
      setSelected(ws.path);
      setNewName('');
      setGitUrl('');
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
      await onCreate(selected || root, title.trim() || undefined);
      setTitle('');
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
        className="w-full sm:max-w-lg rounded-t-3xl sm:rounded-2xl bg-[#131722] border border-white/10 p-4 safe-bottom max-h-[88vh] overflow-y-auto space-y-4"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between">
          <h3 className="font-semibold text-base">New Conversation</h3>
          <button type="button" onClick={onClose} className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400">
            <X className="h-4 w-4" />
          </button>
        </div>

        {error && (
          <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2">
            {error}
          </div>
        )}

        <div className="space-y-2">
          <label className="text-xs font-medium text-zinc-400">Title (optional)</label>
          <input
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="Auto-generated if empty"
            className="w-full rounded-xl bg-white/5 border border-white/10 px-3 py-2 text-sm focus:outline-none focus:border-sky-500/60"
          />
        </div>

        <div className="space-y-2">
          <div className="text-xs font-medium text-zinc-400">Workspace ({root})</div>
          <div className="space-y-1 max-h-48 overflow-y-auto">
            <button
              type="button"
              onClick={() => setSelected(root)}
              className={`w-full flex items-center gap-2 px-3 py-2 rounded-xl text-left text-sm border ${
                selected === root ? 'bg-sky-500/15 border-sky-500/40 text-white' : 'bg-white/[0.03] border-white/5 text-zinc-300'
              }`}
            >
              <FolderPlus className="h-4 w-4 text-zinc-400" />
              <span className="truncate">/ (root workspace)</span>
            </button>
            {workspaces.map((ws) => (
              <button
                key={ws.path}
                type="button"
                onClick={() => setSelected(ws.path)}
                className={`w-full flex items-center gap-2 px-3 py-2 rounded-xl text-left text-sm border ${
                  selected === ws.path ? 'bg-sky-500/15 border-sky-500/40 text-white' : 'bg-white/[0.03] border-white/5 text-zinc-300'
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

        <div className="rounded-xl border border-white/10 bg-white/[0.02] p-3 space-y-2">
          <div className="text-xs font-medium text-zinc-300">Clone repo or create folder</div>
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
              onClick={handleClone}
              className="px-3 py-1.5 rounded-lg bg-white/10 hover:bg-white/20 disabled:opacity-40 text-xs font-medium"
            >
              Add
            </button>
          </div>
        </div>

        <button
          type="button"
          disabled={busy}
          onClick={handleStart}
          className="w-full flex items-center justify-center gap-2 py-2.5 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-white font-medium text-sm"
        >
          {busy && <Loader2 className="h-4 w-4 animate-spin" />}
          Start Chat
        </button>
      </div>
    </div>
  );
}
