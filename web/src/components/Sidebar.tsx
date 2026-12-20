import { useEffect, useState } from 'react';
import {
  BarChart3,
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
  onTogglePin: (ses: Session) => void;
  onDelete: (ses: Session) => void;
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

function basename(p: string) {
  if (!p) return '';
  const parts = p.split('/').filter(Boolean);
  return parts[parts.length - 1] ?? p;
}

export function Sidebar({
  open,
  onClose,
  sessions,
  activeId,
  onSelect,
  onNewChat,
  onTogglePin,
  onDelete,
  onOpenTools,
  onOpenUsage,
  onOpenSettings,
  connected,
}: Props) {
  const [query, setQuery] = useState('');
  const [searchResults, setSearchResults] = useState<SearchResult[] | null>(null);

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
  const rest = items.filter((i) => !i.ses.pinned);

  const renderItem = ({ ses, snippet }: { ses: Session; snippet?: string }) => {
    const active = ses.id === activeId;
    return (
      <div
        key={ses.id}
        className={`group flex items-start gap-2.5 rounded-xl px-3 py-2.5 cursor-pointer transition ${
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
            {ses.cwd && (
              <span className="px-1.5 py-0.5 rounded bg-white/5 text-zinc-400 truncate max-w-[120px]">
                {basename(ses.cwd)}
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

        <div className="flex-1 overflow-y-auto px-2 pb-3 space-y-4">
          {pinned.length > 0 && (
            <div className="space-y-1">
              <div className="px-2 text-[10px] font-semibold uppercase tracking-wider text-zinc-500">
                Pinned
              </div>
              {pinned.map(renderItem)}
            </div>
          )}
          <div className="space-y-1">
            {pinned.length > 0 && (
              <div className="px-2 text-[10px] font-semibold uppercase tracking-wider text-zinc-500">
                Conversations
              </div>
            )}
            {rest.map(renderItem)}
            {items.length === 0 && (
              <div className="px-3 py-8 text-center text-xs text-zinc-500">
                {searchResults ? 'No matching conversations' : 'No chats yet. Start one above!'}
              </div>
            )}
          </div>
        </div>

        <div className="grid grid-cols-3 gap-1 p-2 border-t border-white/10 bg-[#0b0d12]/60">
          <button
            type="button"
            onClick={() => {
              onOpenTools();
              onClose();
            }}
            className="flex flex-col items-center gap-1 py-2 rounded-xl text-[11px] text-zinc-300 hover:bg-white/10 transition"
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
            className="flex flex-col items-center gap-1 py-2 rounded-xl text-[11px] text-zinc-300 hover:bg-white/10 transition"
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
            className="flex flex-col items-center gap-1 py-2 rounded-xl text-[11px] text-zinc-300 hover:bg-white/10 transition"
          >
            <Settings className="h-4 w-4 text-zinc-400" />
            Settings
          </button>
        </div>
      </aside>
    </>
  );
}
