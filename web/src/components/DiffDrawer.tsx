import { useEffect, useState } from 'react';
import { GitBranch, Loader2, RefreshCw, X } from 'lucide-react';
import { api } from '../api';
import type { DiffResult } from '../types';

interface Props {
  open: boolean;
  cwd: string;
  onClose: () => void;
}

export function DiffDrawer({ open, cwd, onClose }: Props) {
  const [data, setData] = useState<DiffResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const load = async () => {
    if (!cwd) return;
    setLoading(true);
    setError('');
    try {
      const res = await api.gitDiff(cwd);
      setData(res);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (open) void load();
  }, [open, cwd]);

  if (!open) return null;

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 backdrop-blur-xs flex items-end sm:items-center justify-center sm:p-4"
      onClick={onClose}
    >
      <div
        className="w-full sm:max-w-3xl h-[85vh] rounded-t-3xl sm:rounded-2xl bg-[#0f1219] border border-white/10 flex flex-col overflow-hidden safe-bottom"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between px-4 py-3 border-b border-white/10">
          <div className="flex items-center gap-2 min-w-0">
            <span className="font-semibold text-sm">Git Diff</span>
            {data?.branch && (
              <span className="flex items-center gap-1 text-[11px] px-2 py-0.5 rounded-full bg-white/5 text-zinc-300">
                <GitBranch className="h-3 w-3 text-sky-400" />
                {data.branch}
              </span>
            )}
          </div>
          <div className="flex items-center gap-1">
            <button type="button" onClick={() => void load()} className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400">
              <RefreshCw className={`h-4 w-4 ${loading ? 'animate-spin' : ''}`} />
            </button>
            <button type="button" onClick={onClose} className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400">
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>

        <div className="flex-1 overflow-y-auto p-3 space-y-3">
          {loading && !data ? (
            <div className="flex justify-center py-12">
              <Loader2 className="h-5 w-5 animate-spin text-zinc-400" />
            </div>
          ) : error ? (
            <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2">
              {error}
            </div>
          ) : data && data.files.length === 0 ? (
            <div className="text-center text-sm text-zinc-500 py-12">Working tree is clean.</div>
          ) : (
            <>
              <div className="flex flex-wrap gap-1.5">
                {data?.files.map((f) => (
                  <span
                    key={f.path}
                    className="inline-flex items-center gap-1.5 text-[11px] font-mono px-2 py-1 rounded-lg bg-white/5 border border-white/10"
                  >
                    <span
                      className={`font-semibold ${
                        f.status.includes('A') || f.status === '??'
                          ? 'text-emerald-400'
                          : f.status.includes('D')
                            ? 'text-rose-400'
                            : 'text-amber-400'
                      }`}
                    >
                      {f.status}
                    </span>
                    <span className="text-zinc-200">{f.path}</span>
                  </span>
                ))}
              </div>
              {data?.diff && (
                <div className="rounded-xl border border-white/10 bg-[#0b0d12] overflow-x-auto text-[11px] font-mono leading-5">
                  {data.diff.split('\n').map((line, i) => {
                    let cls = 'text-zinc-300';
                    if (line.startsWith('+') && !line.startsWith('+++')) cls = 'bg-emerald-500/15 text-emerald-200';
                    else if (line.startsWith('-') && !line.startsWith('---')) cls = 'bg-rose-500/15 text-rose-200';
                    else if (line.startsWith('@@')) cls = 'bg-sky-500/10 text-sky-300';
                    else if (line.startsWith('diff ') || line.startsWith('index ')) cls = 'text-zinc-500 font-semibold';
                    return (
                      <div key={i} className={`px-3 whitespace-pre ${cls}`}>
                        {line || ' '}
                      </div>
                    );
                  })}
                </div>
              )}
              {data?.truncated && (
                <div className="text-xs text-amber-400 text-center">Diff output truncated (exceeded 256 KB).</div>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  );
}
