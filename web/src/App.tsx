import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Loader2, Lock } from 'lucide-react';
import { api, ApiError, createWSConnection } from './api';
import { useVisualViewport } from './hooks/useVisualViewport';
import { Sidebar } from './components/Sidebar';
import { ChatView } from './components/ChatView';
import { Composer } from './components/Composer';
import { NewChatModal } from './components/NewChatModal';
import { ReposModal } from './components/ReposModal';
import { DiffDrawer } from './components/DiffDrawer';
import { UsageModal } from './components/UsageModal';
import { ToolsModal } from './components/ToolsModal';
import { SettingsModal } from './components/SettingsModal';
import { AgyLoginGate } from './components/AgyLoginGate';
import type {
  MeResponse,
  PendingPermission,
  PromptPart,
  Session,
  SessionEvent,
  ToolJob,
  WSMessage,
} from './types';

function sortSessions(list: Session[]) {
  return [...list].sort((a, b) => {
    if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
    return new Date(b.updatedAt).getTime() - new Date(a.updatedAt).getTime();
  });
}

export function App() {
  const viewportHeight = useVisualViewport();
  const [loading, setLoading] = useState(true);
  const [needsPassword, setNeedsPassword] = useState(false);
  const [authError, setAuthError] = useState('');
  const [pwInput, setPwInput] = useState('');
  const [pwError, setPwError] = useState('');
  const [me, setMe] = useState<MeResponse | null>(null);

  const [sessions, setSessions] = useState<Session[]>([]);
  const [activeId, setActiveId] = useState<string>(() => {
    const params = new URLSearchParams(window.location.search);
    return params.get('session') ?? '';
  });
  const [events, setEvents] = useState<SessionEvent[]>([]);
  const [permissions, setPermissions] = useState<PendingPermission[]>([]);
  const [toolJobs, setToolJobs] = useState<ToolJob[]>([]);
  const [wsConnected, setWsConnected] = useState(false);

  const [sidebarOpen, setSidebarOpen] = useState(false);
  const [newChatOpen, setNewChatOpen] = useState(false);
  const [newChatCwd, setNewChatCwd] = useState<string | undefined>(undefined);
  const [reposOpen, setReposOpen] = useState(false);
  const [diffOpen, setDiffOpen] = useState(false);
  const [usageOpen, setUsageOpen] = useState(false);
  const [toolsOpen, setToolsOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);

  const wsRef = useRef<ReturnType<typeof createWSConnection> | null>(null);
  const activeIdRef = useRef(activeId);
  activeIdRef.current = activeId;

  const bootstrap = useCallback(async () => {
    setLoading(true);
    try {
      const info = await api.me();
      setMe(info);
      setNeedsPassword(false);
      setAuthError('');
      if (info.agySignedIn) {
        const listRes = await api.listSessions(true);
        const sorted = sortSessions(listRes.sessions);
        setSessions(sorted);
        setPermissions(listRes.pendingPermissions);
        if (!activeIdRef.current && sorted.length > 0) {
          setActiveId(sorted[0].id);
        }
      }
      // Preload existing tool jobs if any.
      api
        .listTools()
        .then((res) => setToolJobs(res.jobs))
        .catch(() => {});
    } catch (e) {
      if (e instanceof ApiError && e.status === 401 && e.needsPw) {
        setNeedsPassword(true);
        setAuthError('');
      } else if (e instanceof ApiError && (e.status === 401 || e.status === 403)) {
        setAuthError(e.message || 'Unauthorized');
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void bootstrap();
  }, [bootstrap]);

  // Register Service Worker & handle notification click deep-links.
  useEffect(() => {
    if ('serviceWorker' in navigator) {
      navigator.serviceWorker.register('/sw.js').catch(() => {});
      const onMsg = (ev: MessageEvent) => {
        if (ev.data?.type === 'open_session' && ev.data.sessionId) {
          setActiveId(String(ev.data.sessionId));
        }
      };
      navigator.serviceWorker.addEventListener('message', onMsg);
      return () => navigator.serviceWorker.removeEventListener('message', onMsg);
    }
    return undefined;
  }, []);

  // Multiplexed WebSocket lifecycle.
  useEffect(() => {
    if (!me || !me.agySignedIn || needsPassword) return;
    const conn = createWSConnection((msg: WSMessage) => {
      if (msg.type === 'session_updated' && msg.session) {
        setSessions((prev) => {
          const filtered = prev.filter((s) => s.id !== msg.session!.id);
          return sortSessions([msg.session!, ...filtered]);
        });
      } else if (msg.type === 'catchup' && msg.sessionId === activeIdRef.current) {
        const evs = msg.events ?? [];
        setEvents((prev) => {
          const seen = new Set(prev.map((e) => e.seq));
          const merged = [...prev];
          for (const e of evs) {
            if (!seen.has(e.seq)) merged.push(e);
          }
          merged.sort((a, b) => a.seq - b.seq);
          const last = merged[merged.length - 1];
          if (last) conn.setLastSeq(last.seq);
          return merged;
        });
        if (msg.pendingPermissions) {
          setPermissions((prev) => {
            const others = prev.filter((p) => p.sessionId !== msg.sessionId);
            return [...others, ...msg.pendingPermissions!];
          });
        }
      } else if (msg.type === 'event' && msg.sessionId === activeIdRef.current && msg.seq !== undefined) {
        conn.setLastSeq(msg.seq);
        const ev: SessionEvent = {
          sessionId: msg.sessionId,
          seq: msg.seq,
          eventType: msg.eventType ?? '',
          payload: msg.payload ?? {},
          createdAt: msg.createdAt,
        };
        setEvents((prev) => {
          if (prev.some((x) => x.seq === ev.seq)) return prev;
          return [...prev, ev];
        });
      } else if (msg.type === 'permission_request' && msg.permission) {
        setPermissions((prev) => {
          if (prev.some((p) => p.requestId === msg.permission!.requestId && p.sessionId === msg.permission!.sessionId)) {
            return prev;
          }
          return [...prev, msg.permission!];
        });
      } else if (msg.type === 'permission_resolved' && msg.requestId) {
        setPermissions((prev) =>
          prev.filter((p) => !(p.sessionId === msg.sessionId && p.requestId === msg.requestId))
        );
      } else if (msg.type === 'tools_job_update' && msg.job) {
        setToolJobs((prev) => {
          const next = [msg.job!, ...prev.filter((j) => j.id !== msg.job!.id)];
          return next.slice(0, 20);
        });
      }
    }, setWsConnected);

    wsRef.current = conn;
    return () => {
      conn.close();
      wsRef.current = null;
    };
  }, [me?.agySignedIn, needsPassword]);

  // Switch active session: reset event list and request catch-up.
  useEffect(() => {
    setEvents([]);
    if (!activeId) return;
    const url = new URL(window.location.href);
    url.searchParams.set('session', activeId);
    window.history.replaceState({}, '', url.toString());

    wsRef.current?.subscribeSession(activeId, 0);
    // Also fetch via REST so history renders instantly even before WS finishes reconnecting.
    api
      .listEvents(activeId, 0)
      .then((res) => {
        if (activeIdRef.current !== activeId) return;
        setEvents(res.events);
        const last = res.events[res.events.length - 1];
        if (last) wsRef.current?.setLastSeq(last.seq);
        setPermissions((prev) => {
          const others = prev.filter((p) => p.sessionId !== activeId);
          return [...others, ...res.pendingPermissions];
        });
      })
      .catch(() => {});
  }, [activeId]);

  const activeSession = useMemo(
    () => sessions.find((s) => s.id === activeId) ?? null,
    [sessions, activeId]
  );

  const activePermissions = useMemo(
    () => permissions.filter((p) => p.sessionId === activeId),
    [permissions, activeId]
  );

  const hasAnyApproval = permissions.length > 0;

  const handlePasswordSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setPwError('');
    try {
      await api.login(pwInput);
      setPwInput('');
      await bootstrap();
    } catch (err) {
      setPwError(err instanceof Error ? err.message : 'Login failed');
    }
  };

  if (loading) {
    return (
      <div className="min-h-dvh flex items-center justify-center bg-[#0b0d12]">
        <Loader2 className="h-6 w-6 animate-spin text-sky-400" />
      </div>
    );
  }

  if (needsPassword) {
    return (
      <div className="min-h-dvh flex items-center justify-center bg-[#0b0d12] px-4 safe-top safe-bottom">
        <form
          onSubmit={handlePasswordSubmit}
          className="w-full max-w-sm rounded-3xl border border-white/10 bg-[#131722] p-6 space-y-4 shadow-2xl"
        >
          <div className="flex items-center gap-3">
            <div className="h-10 w-10 rounded-xl bg-sky-500/15 flex items-center justify-center text-sky-400">
              <Lock className="h-5 w-5" />
            </div>
            <div>
              <h1 className="font-semibold text-base">AGY Remote</h1>
              <p className="text-xs text-zinc-400">Enter password to unlock</p>
            </div>
          </div>
          {pwError && (
            <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2">
              {pwError}
            </div>
          )}
          <input
            type="password"
            value={pwInput}
            onChange={(e) => setPwInput(e.target.value)}
            placeholder="Password"
            autoFocus
            className="w-full rounded-xl bg-black/30 border border-white/15 px-3 py-2.5 text-sm focus:outline-none focus:border-sky-500"
          />
          <button
            type="submit"
            className="w-full py-2.5 rounded-xl bg-sky-500 hover:bg-sky-400 text-white font-semibold text-sm"
          >
            Unlock
          </button>
        </form>
      </div>
    );
  }

  if (authError) {
    return (
      <div className="min-h-dvh flex items-center justify-center bg-[#0b0d12] px-4 safe-top safe-bottom">
        <div className="w-full max-w-sm rounded-3xl border border-white/10 bg-[#131722] p-6 space-y-4 shadow-2xl">
          <div className="flex items-center gap-3">
            <div className="h-10 w-10 rounded-xl bg-rose-500/15 flex items-center justify-center text-rose-400">
              <Lock className="h-5 w-5" />
            </div>
            <div>
              <h1 className="font-semibold text-base">Unauthorized</h1>
              <p className="text-xs text-zinc-400">Access denied by server</p>
            </div>
          </div>
          <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2 break-words">
            {authError}
          </div>
          <button
            type="button"
            onClick={() => void bootstrap()}
            className="w-full py-2.5 rounded-xl bg-sky-500 hover:bg-sky-400 text-white font-semibold text-sm"
          >
            Retry
          </button>
        </div>
      </div>
    );
  }

  if (me && !me.agySignedIn) {
    return <AgyLoginGate onSignedIn={() => void bootstrap()} />;
  }

  return (
    <div
      className="flex w-full overflow-hidden bg-[#0b0d12]"
      style={{ height: viewportHeight ? `${viewportHeight}px` : '100dvh' }}
    >
      <Sidebar
        open={sidebarOpen}
        onClose={() => setSidebarOpen(false)}
        sessions={sessions}
        activeId={activeId}
        onSelect={setActiveId}
        onNewChat={() => {
          setNewChatCwd(undefined);
          setNewChatOpen(true);
        }}
        onNewChatInWorkspace={(cwd) => {
          setNewChatCwd(cwd);
          setNewChatOpen(true);
        }}
        onTogglePin={async (ses) => {
          const updated = await api.patchSession(ses.id, { pinned: !ses.pinned });
          setSessions((prev) => sortSessions([updated, ...prev.filter((s) => s.id !== updated.id)]));
        }}
        onDelete={async (ses) => {
          if (!window.confirm(`Delete "${ses.title || 'New Conversation'}"?`)) return;
          await api.deleteSession(ses.id);
          setSessions((prev) => prev.filter((s) => s.id !== ses.id));
          if (activeId === ses.id) setActiveId('');
        }}
        onOpenRepos={() => setReposOpen(true)}
        onOpenTools={() => setToolsOpen(true)}
        onOpenUsage={() => setUsageOpen(true)}
        onOpenSettings={() => setSettingsOpen(true)}
        connected={wsConnected}
      />

      <main className="flex flex-col flex-1 min-w-0 min-h-0">
        <ChatView
          session={activeSession}
          events={events}
          pendingPermissions={activePermissions}
          hasAnyApproval={hasAnyApproval}
          onOpenSidebar={() => setSidebarOpen(true)}
          onOpenDiff={() => setDiffOpen(true)}
          onFork={async () => {
            if (!activeSession) return;
            const forked = await api.forkSession(activeSession.id);
            setSessions((prev) => sortSessions([forked, ...prev]));
            setActiveId(forked.id);
          }}
          onRename={async (title) => {
            if (!activeSession) return;
            const updated = await api.patchSession(activeSession.id, { title });
            setSessions((prev) => sortSessions([updated, ...prev.filter((s) => s.id !== updated.id)]));
          }}
          onRespondPermission={async (requestId, optionId, cancelled) => {
            if (!activeSession) return;
            await api.respondPermission(activeSession.id, requestId, optionId, cancelled);
          }}
        />
        <Composer
          session={activeSession}
          onSend={async (parts: PromptPart[]) => {
            if (!activeSession) return;
            await api.sendPrompt(activeSession.id, parts);
          }}
          onCancel={async () => {
            if (!activeSession) return;
            await api.cancel(activeSession.id);
          }}
          onSetConfig={async (configId, value) => {
            if (!activeSession) return;
            const updated = await api.setConfig(activeSession.id, configId, value);
            setSessions((prev) => sortSessions([updated, ...prev.filter((s) => s.id !== updated.id)]));
          }}
        />
      </main>

      <NewChatModal
        open={newChatOpen}
        initialCwd={newChatCwd}
        onClose={() => setNewChatOpen(false)}
        onManageRepos={() => {
          setNewChatOpen(false);
          setReposOpen(true);
        }}
        onCreate={async (opts) => {
          const ses = await api.createSession(opts);
          setSessions((prev) => sortSessions([ses, ...prev]));
          setActiveId(ses.id);
        }}
      />

      <ReposModal
        open={reposOpen}
        onClose={() => setReposOpen(false)}
        onStartChat={(cwd) => {
          setReposOpen(false);
          setNewChatCwd(cwd);
          setNewChatOpen(true);
        }}
      />

      <DiffDrawer open={diffOpen} cwd={activeSession?.cwd ?? ''} onClose={() => setDiffOpen(false)} />
      <UsageModal open={usageOpen} onClose={() => setUsageOpen(false)} />
      <ToolsModal
        open={toolsOpen}
        onClose={() => setToolsOpen(false)}
        jobs={toolJobs}
        onJobStarted={(job) => setToolJobs((prev) => [job, ...prev.filter((j) => j.id !== job.id)])}
      />
      <SettingsModal
        open={settingsOpen}
        me={me}
        onClose={() => setSettingsOpen(false)}
        onLogout={async () => {
          await api.logout();
          setSettingsOpen(false);
          setNeedsPassword(true);
        }}
      />
    </div>
  );
}
