import { useEffect, useMemo, useRef, useState } from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {
  AlertTriangle,
  Brain,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  FileDiff,
  GitFork,
  Menu,
  ShieldAlert,
  Terminal,
  Wrench,
} from 'lucide-react';
import type { PendingPermission, PromptPart, Session, SessionEvent } from '../types';

interface Props {
  session: Session | null;
  events: SessionEvent[];
  pendingPermissions: PendingPermission[];
  hasAnyApproval: boolean;
  onOpenSidebar: () => void;
  onOpenDiff: () => void;
  onFork: () => void;
  onRename: (title: string) => void;
  onRespondPermission: (requestId: string, optionId: string, cancelled?: boolean) => void;
}

type TimelineItem =
  | { kind: 'user'; key: string; parts: PromptPart[] }
  | { kind: 'thought'; key: string; text: string }
  | { kind: 'assistant'; key: string; text: string }
  | { kind: 'tool'; key: string; toolCallId: string; data: Record<string, unknown> }
  | { kind: 'error'; key: string; text: string };

function buildTimeline(events: SessionEvent[]): TimelineItem[] {
  const items: TimelineItem[] = [];
  const toolIndex = new Map<string, number>();

  for (const ev of events) {
    if (ev.eventType === 'user') {
      const parts = Array.isArray(ev.payload.parts) ? (ev.payload.parts as PromptPart[]) : [];
      items.push({ kind: 'user', key: `u-${ev.seq}`, parts });
    } else if (ev.eventType === 'thought') {
      const text = String(ev.payload.text ?? '');
      const prev = items[items.length - 1];
      if (prev && prev.kind === 'thought') {
        prev.text += text;
      } else if (text) {
        items.push({ kind: 'thought', key: `th-${ev.seq}`, text });
      }
    } else if (ev.eventType === 'assistant') {
      const text = String(ev.payload.text ?? '');
      const prev = items[items.length - 1];
      if (prev && prev.kind === 'assistant') {
        prev.text += text;
      } else if (text) {
        items.push({ kind: 'assistant', key: `a-${ev.seq}`, text });
      }
    } else if (ev.eventType === 'tool_call') {
      const id = String(ev.payload.toolCallId ?? `seq-${ev.seq}`);
      const existingIdx = toolIndex.get(id);
      if (existingIdx !== undefined) {
        const existing = items[existingIdx];
        if (existing && existing.kind === 'tool') {
          existing.data = { ...existing.data, ...ev.payload };
        }
      } else {
        toolIndex.set(id, items.length);
        items.push({ kind: 'tool', key: `tc-${id}`, toolCallId: id, data: ev.payload });
      }
    } else if (ev.eventType === 'error') {
      items.push({ kind: 'error', key: `err-${ev.seq}`, text: String(ev.payload.text ?? 'Error') });
    }
  }
  return items;
}

function CodeBlock({ children }: { children?: React.ReactNode }) {
  const [copied, setCopied] = useState(false);
  const preRef = useRef<HTMLPreElement>(null);

  const handleCopy = async () => {
    const text = preRef.current?.innerText ?? '';
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      // ignore
    }
  };

  return (
    <div className="relative group my-2">
      <button
        type="button"
        onClick={handleCopy}
        className="absolute right-2 top-2 p-1.5 rounded-lg bg-zinc-800/90 hover:bg-zinc-700 text-zinc-300 text-xs transition"
        title="Copy code"
      >
        {copied ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <Copy className="h-3.5 w-3.5" />}
      </button>
      <pre ref={preRef}>{children}</pre>
    </div>
  );
}

function ThoughtCard({ text, active }: { text: string; active: boolean }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="rounded-xl border border-white/10 bg-white/[0.03] overflow-hidden">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="w-full flex items-center gap-2 px-3 py-2 text-xs text-zinc-400 hover:text-zinc-200 transition"
      >
        <Brain className={`h-3.5 w-3.5 text-violet-400 ${active ? 'animate-pulse' : ''}`} />
        <span className="font-medium">{active ? 'Thinking…' : 'Thought process'}</span>
        {open ? <ChevronDown className="h-3.5 w-3.5 ml-auto" /> : <ChevronRight className="h-3.5 w-3.5 ml-auto" />}
      </button>
      {open && (
        <div className="px-3 pb-3 text-xs text-zinc-400 whitespace-pre-wrap leading-relaxed border-t border-white/5 pt-2 max-h-64 overflow-y-auto">
          {text}
        </div>
      )}
    </div>
  );
}

function ToolCallCard({ data }: { data: Record<string, unknown> }) {
  const [open, setOpen] = useState(false);
  const status = String(data.status ?? 'in_progress');
  const title = String(data.title ?? data.name ?? 'Tool call');
  const kind = String(data.kind ?? '');
  const args = data.args ?? data.rawInput;
  const output = data.rawOutput as { output?: string; exit_code?: number } | undefined;

  const badgeColor =
    status === 'completed'
      ? 'text-emerald-400 bg-emerald-500/10'
      : status === 'failed'
        ? 'text-rose-400 bg-rose-500/10'
        : status === 'pending'
          ? 'text-amber-400 bg-amber-500/10'
          : 'text-sky-400 bg-sky-500/10';

  return (
    <div className="rounded-xl border border-white/10 bg-[#121620] overflow-hidden">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="w-full flex items-center gap-2 px-3 py-2 text-left text-xs hover:bg-white/5 transition"
      >
        {kind === 'execute' ? (
          <Terminal className="h-3.5 w-3.5 text-sky-400 shrink-0" />
        ) : (
          <Wrench className="h-3.5 w-3.5 text-zinc-400 shrink-0" />
        )}
        <span className="font-mono text-zinc-200 truncate flex-1">{title}</span>
        <span className={`px-1.5 py-0.5 rounded text-[10px] font-medium shrink-0 ${badgeColor}`}>
          {status}
        </span>
        {open ? <ChevronDown className="h-3.5 w-3.5 text-zinc-500 shrink-0" /> : <ChevronRight className="h-3.5 w-3.5 text-zinc-500 shrink-0" />}
      </button>
      {open && (
        <div className="px-3 pb-3 pt-2 border-t border-white/5 space-y-2 text-[11px] font-mono">
          {args !== undefined && (
            <div>
              <div className="text-zinc-500 mb-1">Input</div>
              <pre className="bg-black/40 rounded-lg p-2 overflow-x-auto text-zinc-300 max-h-40">
                {JSON.stringify(args, null, 2)}
              </pre>
            </div>
          )}
          {output?.output && (
            <div>
              <div className="text-zinc-500 mb-1">
                Output {output.exit_code !== undefined ? `(exit ${output.exit_code})` : ''}
              </div>
              <pre className="bg-black/40 rounded-lg p-2 overflow-x-auto text-zinc-300 max-h-56 whitespace-pre-wrap">
                {output.output}
              </pre>
            </div>
          )}
        </div>
      )}
    </div>
  );
}

export function ChatView({
  session,
  events,
  pendingPermissions,
  hasAnyApproval,
  onOpenSidebar,
  onOpenDiff,
  onFork,
  onRename,
  onRespondPermission,
}: Props) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const [editingTitle, setEditingTitle] = useState(false);
  const [titleDraft, setTitleDraft] = useState('');

  const timeline = useMemo(() => buildTimeline(events), [events]);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 180;
    if (nearBottom) {
      el.scrollTop = el.scrollHeight;
    }
  }, [timeline, pendingPermissions.length]);

  const ctxPct =
    session && session.contextSize > 0
      ? Math.min(100, Math.round((session.contextUsed / session.contextSize) * 100))
      : 0;

  return (
    <div className="flex flex-col flex-1 min-h-0">
      <header className="flex items-center gap-2 px-3 py-2.5 border-b border-white/10 bg-[#0b0d12]/90 backdrop-blur-md safe-top shrink-0">
        <button
          type="button"
          onClick={onOpenSidebar}
          className="relative p-2 rounded-xl hover:bg-white/10 text-zinc-300 lg:hidden"
          aria-label="Open conversations"
        >
          <Menu className="h-5 w-5" />
          {hasAnyApproval && (
            <span className="absolute top-1.5 right-1.5 h-2.5 w-2.5 rounded-full bg-amber-400 ring-2 ring-[#0b0d12]" />
          )}
        </button>

        {session ? (
          <div className="min-w-0 flex-1">
            {editingTitle ? (
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  setEditingTitle(false);
                  if (titleDraft.trim()) onRename(titleDraft.trim());
                }}
              >
                <input
                  autoFocus
                  value={titleDraft}
                  onChange={(e) => setTitleDraft(e.target.value)}
                  onBlur={() => {
                    setEditingTitle(false);
                    if (titleDraft.trim() && titleDraft.trim() !== session.title) {
                      onRename(titleDraft.trim());
                    }
                  }}
                  className="w-full bg-white/10 rounded px-2 py-0.5 text-sm font-semibold focus:outline-none"
                />
              </form>
            ) : (
              <button
                type="button"
                onClick={() => {
                  setTitleDraft(session.title || '');
                  setEditingTitle(true);
                }}
                className="text-left block w-full truncate text-sm font-semibold text-zinc-100 hover:text-sky-300 transition"
              >
                {session.title || 'New Conversation'}
              </button>
            )}
            <div className="flex items-center gap-2 text-[11px] text-zinc-400 mt-0.5">
              <span className="truncate">{session.cwd.split('/').filter(Boolean).pop() || '/workspaces'}</span>
              {session.contextSize > 0 && (
                <div className="flex items-center gap-1.5 shrink-0" title={`${session.contextUsed} / ${session.contextSize} tokens`}>
                  <div className="w-12 h-1.5 rounded-full bg-white/10 overflow-hidden">
                    <div
                      className={`h-full rounded-full ${ctxPct > 80 ? 'bg-amber-400' : 'bg-sky-400'}`}
                      style={{ width: `${ctxPct}%` }}
                    />
                  </div>
                  <span>{ctxPct}%</span>
                </div>
              )}
            </div>
          </div>
        ) : (
          <div className="flex-1 text-sm font-semibold text-zinc-300">AGY Remote</div>
        )}

        {session && (
          <div className="flex items-center gap-1 shrink-0">
            <button
              type="button"
              onClick={onOpenDiff}
              className="p-2 rounded-xl hover:bg-white/10 text-zinc-300"
              title="Git Diff"
            >
              <FileDiff className="h-4 w-4" />
            </button>
            <button
              type="button"
              onClick={onFork}
              className="p-2 rounded-xl hover:bg-white/10 text-zinc-300"
              title="Fork conversation"
            >
              <GitFork className="h-4 w-4" />
            </button>
          </div>
        )}
      </header>

      <div ref={scrollRef} className="flex-1 overflow-y-auto px-3 sm:px-6 py-4 space-y-3">
        {!session ? (
          <div className="h-full flex flex-col items-center justify-center text-center px-6 text-zinc-400">
            <img src="/icon.svg" alt="" className="h-14 w-14 rounded-2xl mb-4 opacity-90" />
            <h2 className="text-lg font-semibold text-zinc-100">Ready when you are</h2>
            <p className="text-sm mt-1 max-w-sm">
              Pick an existing conversation or tap <span className="text-sky-400 font-medium">New Chat</span> to launch an Antigravity session in your container workspace.
            </p>
          </div>
        ) : timeline.length === 0 ? (
          <div className="h-full flex items-center justify-center text-center text-sm text-zinc-500">
            Send a message below to start coding with Antigravity.
          </div>
        ) : (
          <div className="max-w-3xl mx-auto space-y-3">
            {timeline.map((item, idx) => {
              const isLast = idx === timeline.length - 1;
              if (item.kind === 'user') {
                return (
                  <div key={item.key} className="flex justify-end">
                    <div className="max-w-[85%] rounded-2xl rounded-br-sm bg-sky-600/90 text-white px-3.5 py-2.5 text-sm shadow-sm space-y-2">
                      {item.parts.map((p, i) =>
                        p.type === 'image' && p.data ? (
                          <img
                            key={i}
                            src={`data:${p.mimeType || 'image/png'};base64,${p.data}`}
                            alt="Attachment"
                            className="rounded-lg max-h-60 object-contain"
                          />
                        ) : (
                          <div key={i} className="whitespace-pre-wrap break-words">
                            {p.text}
                          </div>
                        )
                      )}
                    </div>
                  </div>
                );
              }
              if (item.kind === 'thought') {
                return (
                  <ThoughtCard
                    key={item.key}
                    text={item.text}
                    active={isLast && session.status === 'running'}
                  />
                );
              }
              if (item.kind === 'tool') {
                return <ToolCallCard key={item.key} data={item.data} />;
              }
              if (item.kind === 'error') {
                return (
                  <div
                    key={item.key}
                    className="flex items-start gap-2 rounded-xl border border-rose-500/30 bg-rose-500/10 px-3 py-2.5 text-xs text-rose-200"
                  >
                    <AlertTriangle className="h-4 w-4 shrink-0 mt-0.5 text-rose-400" />
                    <span className="break-words">{item.text}</span>
                  </div>
                );
              }
              return (
                <div
                  key={item.key}
                  className="prose-agy text-sm leading-relaxed text-zinc-100 break-words px-0.5"
                >
                  <ReactMarkdown
                    remarkPlugins={[remarkGfm]}
                    components={{
                      pre: ({ children }) => <CodeBlock>{children}</CodeBlock>,
                    }}
                  >
                    {item.text}
                  </ReactMarkdown>
                </div>
              );
            })}

            {session.status === 'running' && (
              <div className="flex items-center gap-2 text-xs text-zinc-400 px-1 py-1">
                <span className="h-2 w-2 rounded-full bg-emerald-400 animate-pulse" />
                Working…
              </div>
            )}
          </div>
        )}
      </div>

      {pendingPermissions.length > 0 && (
        <div className="px-3 pb-2 shrink-0 max-w-3xl w-full mx-auto space-y-2">
          {pendingPermissions.map((perm) => (
            <div
              key={perm.requestId}
              className="rounded-2xl border border-amber-500/40 bg-amber-950/50 backdrop-blur-md p-3.5 shadow-lg space-y-2.5"
            >
              <div className="flex items-start gap-2">
                <ShieldAlert className="h-5 w-5 text-amber-400 shrink-0 mt-0.5" />
                <div className="min-w-0 flex-1">
                  <div className="text-xs font-semibold text-amber-200 uppercase tracking-wide">
                    Approval Required
                  </div>
                  <div className="font-mono text-xs text-zinc-100 mt-1 break-words bg-black/40 rounded-lg px-2.5 py-2">
                    {perm.toolCall?.title || perm.toolCall?.name || 'Tool execution'}
                  </div>
                </div>
              </div>
              <div className="flex flex-wrap gap-2">
                {(perm.options ?? []).map((opt) => {
                  const isReject = opt.kind.includes('reject') || opt.optionId.includes('deny');
                  return (
                    <button
                      key={opt.optionId}
                      type="button"
                      onClick={() => onRespondPermission(perm.requestId, opt.optionId, false)}
                      className={`flex-1 min-w-[96px] py-2 px-3 rounded-xl text-xs font-semibold transition active:scale-[0.98] ${
                        isReject
                          ? 'bg-white/10 hover:bg-rose-500/30 text-zinc-100 border border-white/10'
                          : 'bg-amber-500 hover:bg-amber-400 text-zinc-950'
                      }`}
                    >
                      {opt.name}
                    </button>
                  );
                })}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
