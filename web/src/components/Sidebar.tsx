import { useEffect, useMemo, useState } from 'react';
import {
  BarChart3,
  ChevronDown,
  ChevronRight,
  FolderGit2,
  Pin,
  Plus,
  Search,
  Settings,
  Trash2,
  Wrench,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { SearchResult, Session } from '../types';

interface Props {
  open: boolean;
  onClose: () => void;
  sessions: Session[];
  activeId: string;
  onSelect: (id: string) => void;
  onNewChat: () => void;
  onNewChatInWorkspace: (cwd: string) => void;
  onTogglePin: (ses: Session) => void;
  onDelete: (ses: Session) => void;
  onOpenRepos: () => void;
  onOpenTools: () => void;
  onOpenUsage: () => void;
  onOpenSettings: () => void;
  connected: boolean;
}

function statusDot(ses: Session) {
  if (ses.status === 'waiting_permission') {
    return <span className="h-2.5 w-2.5 rounded-full bg-amber-400 animate-pulse shrink-0" title="Waiting approval" />;
  }
  if (ses.status === 'running') {
    return <span className="h-2.5 w-2.5 rounded-full bg-emerald-400 animate-pulse shrink-0" title="Running" />;
  }
  if (ses.status === 'error') {
    return <span className="h-2.5 w-2.5 rounded-full bg-rose-500 shrink-0" title="Error" />;
  }
  if (ses.unreadCount > 0) {
    return <span className="h-2.5 w-2.5 rounded-full bg-sky-400 shrink-0" title="Unread reply" />;
  }
  return <span className="h-2 w-2 rounded-full bg-zinc-600 shrink-0" title="Idle" />;
}

function workspaceLabel(cwd: string) {
  if (!cwd) return 'General';
  const normalized = cwd.replace(/\/+$/, '');
  const wtMarker = '/.worktrees/';
  const wtIdx = normalized.indexOf(wtMarker);
  if (wtIdx >= 0) {
    const wtName = normalized.slice(wtIdx + wtMarker.length).split('/')[0] ?? '';
    return wtName || 'worktree';
  }
  const parts = normalized.split('/').filter(Boolean);
  return parts[parts.length - 1] ?? cwd;
}

interface WorkspaceGroup {
  cwd: string;
  label: string;
  sessions: Session[];
  latestMs: number;
  hasApproval: boolean;
  hasRunning: boolean;
  hasUnread: boolean;
}

export function Sidebar({
  open,
  onClose,
  sessions,
  activeId,
  onSelect,
  onNewChat,
  onNewChatInWorkspace,
  onTogglePin,
  onDelete,
  onOpenRepos,
  onOpenTools,
  onOpenUsage,
  onOpenSettings,
  connected,
}: Props) {
  const [query, setQuery] = useState('');
  const [searchResults, setSearchResults] = useState<SearchResult[] | null>(null);
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});

  useEffect(() => {
    const q = query.trim();
    if (!q) {
      setSearchResults(null);
      return;
    }
    const t = window.setTimeout(async () => {
      try {
        const res = await api.search(q);
        setSearchResults(res.results);
      } catch {
        setSearchResults([]);
      }
    }, 200);
    return () => window.clearTimeout(t);
  }, [query]);

  const items: { ses: Session; snippet?: string }[] = searchResults
    ? searchResults.map((r) => ({ ses: r.session, snippet: r.snippet }))
    : sessions.map((s) => ({ ses: s, snippet: s.lastMessagePreview }));

  const pinned = items.filter((i) => i.ses.pinned);
  const unpinned = items.filter((i) => !i.ses.pinned);

  const groups = useMemo<WorkspaceGroup[]>(() => {
    if (searchResults) return [];
    const map = new Map<string, WorkspaceGroup>();
    for (const { ses } of unpinned) {
      const key = ses.cwd || '__general__';
      let g = map.get(key);
      if (!g) {
        g = {
          cwd: ses.cwd,
          label: workspaceLabel(ses.cwd),
          sessions: [],
          latestMs: 0,
          hasApproval: false,
          hasRunning: false,
          hasUnread: false,
        };
        map.set(key, g);
      }
      g.sessions.push(ses);
      const ms = new Date(ses.updatedAt).getTime();
      if (ms > g.latestMs) g.latestMs = ms;
      if (ses.status === 'waiting_permission') g.hasApproval = true;
      if (ses.status === 'running') g.hasRunning = true;
      if (ses.unreadCount > 0) g.hasUnread = true;
    }
    return Array.from(map.values()).sort((a, b) => b.latestMs - a.latestMs);
  }, [unpinned, searchResults]);

  const renderItem = ({ ses, snippet }: { ses: Session; snippet?: string }, showWorkspaceTag: boolean) => {
    const active = ses.id === activeId;
    return (
      <div
        key={ses.id}
        className={`group flex items-start gap-2.5 rounded-xl px-2.5 py-2 cursor-pointer transition ${
          active
            ? 'bg-sky-500/15 text-white border border-sky-500/30'
            : 'hover:bg-white/5 text-zinc-200 border border-transparent'
        }`}
        onClick={() => {
          onSelect(ses.id);
          onClose();
        }}
      >
        <div className="pt-1.5">{statusDot(ses)}</div>
        <div className="min-w-0 flex-1">
          <div className="flex items-center justify-between gap-1">
            <span className="text-sm font-medium truncate">
              {ses.title || 'New Conversation'}
            </span>
            {ses.unreadCount > 0 && (
              <span className="text-[10px] font-semibold bg-sky-500 text-white rounded-full px-1.5 py-0.5 leading-none shrink-0">
                {ses.unreadCount}
              </span>
            )}
          </div>
          <div className="flex items-center gap-1.5 mt-0.5 text-[11px] text-zinc-400">
            {showWorkspaceTag && ses.cwd && (
              <span className="px-1.5 py-0.5 rounded bg-white/5 text-zinc-400 truncate max-w-[110px] shrink-0">
                {workspaceLabel(ses.cwd)}
              </span>
            )}
            {snippet && <span className="truncate">{snippet}</span>}
          </div>
        </div>
        <div
          className="flex items-center gap-0.5 opacity-70 sm:opacity-0 sm:group-hover:opacity-100 shrink-0"
          onClick={(e) => e.stopPropagation()}
        >
          <button
            type="button"
            onClick={() => onTogglePin(ses)}
            className={`p-1 rounded hover:bg-white/10 ${ses.pinned ? 'text-amber-400' : 'text-zinc-500'}`}
            title={ses.pinned ? 'Unpin' : 'Pin'}
          >
            <Pin className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            onClick={() => onDelete(ses)}
            className="p-1 rounded hover:bg-rose-500/20 text-zinc-500 hover:text-rose-400"
            title="Delete"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>
    );
  };

  return (
    <>
      {open && (
        <div
          className="fixed inset-0 z-30 bg-black/60 backdrop-blur-xs lg:hidden"
          onClick={onClose}
        />
      )}
      <aside
        className={`fixed lg:static inset-y-0 left-0 z-40 w-[300px] max-w-[85vw] flex flex-col bg-[#0f1219] border-r border-white/10 safe-top safe-bottom transition-transform duration-200 ${
          open ? 'translate-x-0' : '-translate-x-full lg:translate-x-0'
        }`}
      >
        <div className="flex items-center justify-between px-4 py-3 border-b border-white/10">
          <div className="flex items-center gap-2">
            <img src="/icon.svg" alt="" className="h-6 w-6 rounded-md" />
            <span className="font-semibold text-sm tracking-wide">AGY Remote</span>
            <span
              className={`h-2 w-2 rounded-full ${connected ? 'bg-emerald-400' : 'bg-amber-400'}`}
              title={connected ? 'Connected' : 'Reconnecting'}
            />
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1.5 rounded-lg hover:bg-white/10 lg:hidden text-zinc-400"
            aria-label="Close sidebar"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="p-3 space-y-2">
          <button
            type="button"
            onClick={() => {
              onNewChat();
              onClose();
            }}
            className="w-full flex items-center justify-center gap-2 rounded-xl bg-sky-500 hover:bg-sky-400 active:scale-[0.99] text-white font-medium text-sm py-2.5 transition"
          >
            <Plus className="h-4 w-4" />
            New Chat
          </button>

          <div className="relative">
            <Search className="h-4 w-4 text-zinc-500 absolute left-3 top-1/2 -translate-y-1/2" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Search chats..."
              className="w-full rounded-xl bg-white/5 border border-white/10 pl-9 pr-3 py-2 text-sm text-zinc-100 placeholder:text-zinc-500 focus:outline-none focus:border-sky-500/60"
            />
          </div>
        </div>

        <div className="flex-1 overflow-y-auto px-2 pb-3 space-y-3">
          {pinned.length > 0 && (
            <div className="space-y-0.5">
              <div className="px-2 pb-0.5 text-[10px] font-semibold uppercase tracking-wider text-zinc-500">
                Pinned
              </div>
              {pinned.map((item) => renderItem(item, true))}
            </div>
          )}

          {searchResults ? (
            <div className="space-y-0.5">
              {unpinned.map((item) => renderItem(item, true))}
              {items.length === 0 && (
                <div className="px-3 py-8 text-center text-xs text-zinc-500">
                  No matching conversations
                </div>
              )}
            </div>
          ) : (
            <div className="space-y-2">
              {groups.map((g) => {
                const key = g.cwd || '__general__';
                const isCollapsed = Boolean(collapsed[key]);
                return (
                  <div key={key} className="space-y-0.5">
                    <div className="flex items-center gap-1 px-1.5 py-1 rounded-lg hover:bg-white/5 group">
                      <button
                        type="button"
                        onClick={() =>
                          setCollapsed((prev) => ({ ...prev, [key]: !prev[key] }))
                        }
                        className="flex items-center gap-1.5 min-w-0 flex-1 text-left"
                      >
                        {isCollapsed ? (
                          <ChevronRight className="h-3.5 w-3.5 text-zinc-500 shrink-0" />
                        ) : (
                          <ChevronDown className="h-3.5 w-3.5 text-zinc-500 shrink-0" />
                        )}
                        <FolderGit2 className="h-3.5 w-3.5 text-sky-400/80 shrink-0" />
                        <span className="text-[11px] font-semibold text-zinc-300 truncate">
                          {g.label}
                        </span>
                        <span className="text-[10px] text-zinc-500 shrink-0">
                          {g.sessions.length}
                        </span>
                        {isCollapsed && (
                          <span className="ml-auto flex items-center gap-1">
                            {g.hasApproval && <span className="h-2 w-2 rounded-full bg-amber-400 animate-pulse" />}
                            {!g.hasApproval && g.hasRunning && <span className="h-2 w-2 rounded-full bg-emerald-400 animate-pulse" />}
                            {!g.hasApproval && !g.hasRunning && g.hasUnread && <span className="h-2 w-2 rounded-full bg-sky-400" />}
                          </span>
                        )}
                      </button>
                      {g.cwd && (
                        <button
                          type="button"
                          onClick={() => {
                            onNewChatInWorkspace(g.cwd);
                            onClose();
                          }}
                          className="p-1 rounded-md hover:bg-white/10 text-zinc-500 hover:text-sky-300 shrink-0"
                          title={`New chat in ${g.label}`}
                        >
                          <Plus className="h-3.5 w-3.5" />
                        </button>
                      )}
                    </div>
                    {!isCollapsed && (
                      <div className="space-y-0.5 pl-2">
                        {g.sessions.map((ses) =>
                          renderItem({ ses, snippet: ses.lastMessagePreview }, false)
                        )}
                      </div>
                    )}
                  </div>
                );
              })}

              {items.length === 0 && (
                <div className="px-3 py-8 text-center text-xs text-zinc-500">
                  No chats yet. Start one above!
                </div>
              )}
            </div>
          )}
        </div>

        <div className="grid grid-cols-4 gap-1 p-2 border-t border-white/10 bg-[#0b0d12]/60">
          <button
            type="button"
            onClick={() => {
              onOpenRepos();
              onClose();
            }}
            className="flex flex-col items-center gap-1 py-2 rounded-xl text-[10px] text-zinc-300 hover:bg-white/10 transition"
          >
            <FolderGit2 className="h-4 w-4 text-amber-400" />
            Repos
          </button>
          <button
            type="button"
            onClick={() => {
              onOpenTools();
              onClose();
            }}
            className="flex flex-col items-center gap-1 py-2 rounded-xl text-[10px] text-zinc-300 hover:bg-white/10 transition"
          >
            <Wrench className="h-4 w-4 text-sky-400" />
            Tools
          </button>
          <button
            type="button"
            onClick={() => {
              onOpenUsage();
              onClose();
            }}
            className="flex flex-col items-center gap-1 py-2 rounded-xl text-[10px] text-zinc-300 hover:bg-white/10 transition"
          >
            <BarChart3 className="h-4 w-4 text-emerald-400" />
            Usage
          </button>
          <button
            type="button"
            onClick={() => {
              onOpenSettings();
              onClose();
            }}
            className="flex flex-col items-center gap-1 py-2 rounded-xl text-[10px] text-zinc-300 hover:bg-white/10 transition"
          >
            <Settings className="h-4 w-4 text-zinc-400" />
            Settings
          </button>
        </div>
      </aside>
    </>
  );
}
