import { useEffect, useState } from 'react';
import { Loader2, RefreshCw, X } from 'lucide-react';
import { api } from '../api';
import type { UsageResponse } from '../types';

interface Props {
  open: boolean;
  onClose: () => void;
}

function formatReset(iso?: string) {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const diffMs = d.getTime() - Date.now();
  if (diffMs <= 0) return 'now';
  const mins = Math.round(diffMs / 60000);
  if (mins < 60) return `in ${mins}m`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 48) return `in ${hrs}h ${mins % 60}m`;
  return `in ${Math.floor(hrs / 24)}d ${hrs % 24}h`;
}

export function UsageModal({ open, onClose }: Props) {
  const [data, setData] = useState<UsageResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const load = async (refresh = false) => {
    setLoading(true);
    setError('');
    try {
      const res = await api.usage(refresh);
      setData(res);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (open) void load(false);
  }, [open]);

  if (!open) return null;

  const groups = data?.command?.data?.groups ?? [];

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 backdrop-blur-xs flex items-end sm:items-center justify-center sm:p-4"
      onClick={onClose}
    >
      <div
        className="w-full sm:max-w-lg rounded-t-3xl sm:rounded-2xl bg-[#131722] border border-white/10 p-4 safe-bottom max-h-[85vh] overflow-y-auto space-y-4"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between">
          <h3 className="font-semibold text-base">Quota Usage</h3>
          <div className="flex items-center gap-1">
            <button type="button" onClick={() => void load(true)} className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400">
              <RefreshCw className={`h-4 w-4 ${loading ? 'animate-spin' : ''}`} />
            </button>
            <button type="button" onClick={onClose} className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400">
              <X className="h-4 w-4" />
            </button>
          </div>
        </div>

        {loading && !data ? (
          <div className="flex justify-center py-8">
            <Loader2 className="h-5 w-5 animate-spin text-zinc-400" />
          </div>
        ) : error ? (
          <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2">
            {error}
          </div>
        ) : (
          <div className="space-y-4">
            {groups.map((g) => (
              <div key={g.name} className="rounded-2xl border border-white/10 bg-white/[0.03] p-3.5 space-y-3">
                <div>
                  <div className="text-sm font-semibold text-zinc-100">{g.name}</div>
                  {g.description && <div className="text-[11px] text-zinc-400 mt-0.5">{g.description}</div>}
                </div>
                <div className="space-y-2.5">
                  {g.buckets.map((b) => {
                    const pct = Math.max(0, Math.min(100, Math.round(b.remaining_fraction * 100)));
                    const barColor =
                      pct > 40 ? 'bg-emerald-400' : pct > 15 ? 'bg-amber-400' : 'bg-rose-500';
                    return (
                      <div key={b.id} className="space-y-1">
                        <div className="flex items-center justify-between text-xs">
                          <span className="text-zinc-300">{b.name}</span>
                          <span className="font-mono text-zinc-200">
                            {pct}% {b.reset_time ? <span className="text-zinc-500">· {formatReset(b.reset_time)}</span> : null}
                          </span>
                        </div>
                        <div className="h-2 rounded-full bg-white/10 overflow-hidden">
                          <div className={`h-full rounded-full transition-all ${barColor}`} style={{ width: `${pct}%` }} />
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
