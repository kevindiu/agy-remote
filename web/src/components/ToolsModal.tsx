import { useEffect, useState } from 'react';
import {
  ArrowUpCircle,
  CheckCircle2,
  Loader2,
  Plus,
  RefreshCw,
  Search,
  Sparkles,
  Trash2,
  X,
  XCircle,
} from 'lucide-react';
import { api } from '../api';
import type { InstalledTool, OutdatedTool, RegistryTool, ToolJob } from '../types';

interface Props {
  open: boolean;
  onClose: () => void;
  jobs: ToolJob[];
  onJobStarted: (job: ToolJob) => void;
}

const POPULAR_TOOLS: { name: string; defaultVersion: string; label: string }[] = [
  { name: 'go', defaultVersion: 'latest', label: 'Go' },
  { name: 'java', defaultVersion: 'temurin-21', label: 'Java 21' },
  { name: 'node', defaultVersion: 'lts', label: 'Node LTS' },
  { name: 'python', defaultVersion: 'latest', label: 'Python' },
  { name: 'uv', defaultVersion: 'latest', label: 'uv' },
  { name: 'rust', defaultVersion: 'latest', label: 'Rust' },
  { name: 'maven', defaultVersion: 'latest', label: 'Maven' },
  { name: 'gradle', defaultVersion: 'latest', label: 'Gradle' },
  { name: 'pnpm', defaultVersion: 'latest', label: 'pnpm' },
  { name: 'bun', defaultVersion: 'latest', label: 'Bun' },
  { name: 'kubectl', defaultVersion: 'latest', label: 'kubectl' },
  { name: 'helm', defaultVersion: 'latest', label: 'Helm' },
];

export function ToolsModal({ open, onClose, jobs, onJobStarted }: Props) {
  const [available, setAvailable] = useState(true);
  const [tools, setTools] = useState<InstalledTool[]>([]);
  const [outdated, setOutdated] = useState<OutdatedTool[]>([]);
  const [bumpMode, setBumpMode] = useState(true);
  const [loading, setLoading] = useState(false);
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState('');

  // Add tool state
  const [toolInput, setToolInput] = useState('');
  const [versionInput, setVersionInput] = useState('latest');
  const [regResults, setRegResults] = useState<RegistryTool[]>([]);
  const [remoteVersions, setRemoteVersions] = useState<string[]>([]);
  const [loadingVersions, setLoadingVersions] = useState(false);

  const loadTools = async () => {
    setLoading(true);
    setError('');
    try {
      const res = await api.listTools();
      setAvailable(res.available);
      setTools(res.tools);
      if (res.error) setError(res.error);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (open) void loadTools();
  }, [open]);

  // Refresh tool list automatically when a mutating job completes.
  const latestFinishedId = jobs.find((j) => j.status === 'succeeded' || j.status === 'failed')?.id;
  useEffect(() => {
    if (open && latestFinishedId) {
      void loadTools();
    }
  }, [latestFinishedId]);

  useEffect(() => {
    if (!open) return;
    const q = toolInput.trim();
    if (!q) {
      setRegResults([]);
      return;
    }
    const t = window.setTimeout(async () => {
      try {
        const res = await api.searchRegistry(q);
        setRegResults(res.results.slice(0, 8));
      } catch {
        setRegResults([]);
      }
    }, 200);
    return () => window.clearTimeout(t);
  }, [toolInput, open]);

  if (!open) return null;

  const outdatedMap = new Map(outdated.map((o) => [o.name, o]));
  const hasRunning = jobs.some((j) => j.status === 'running');
  const latestJob = jobs[0];

  const handleCheckUpdates = async () => {
    setChecking(true);
    setError('');
    try {
      const res = await api.checkOutdatedTools(bumpMode);
      setOutdated(res.outdated);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setChecking(false);
    }
  };

  const handleInstall = async (name: string, version: string) => {
    setError('');
    try {
      const res = await api.installTool(name.trim(), version.trim() || 'latest');
      onJobStarted(res.job);
      setToolInput('');
      setVersionInput('latest');
      setRegResults([]);
      setRemoteVersions([]);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  const handleRemove = async (name: string) => {
    if (!window.confirm(`Remove global tool "${name}"?`)) return;
    setError('');
    try {
      const res = await api.removeTool(name);
      onJobStarted(res.job);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  const handleUpgrade = async (name?: string) => {
    setError('');
    try {
      const res = await api.upgradeTools(name, bumpMode);
      onJobStarted(res.job);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  const handlePrune = async () => {
    setError('');
    try {
      const res = await api.pruneTools();
      onJobStarted(res.job);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  const handleLoadVersions = async () => {
    const t = toolInput.trim();
    if (!t) return;
    setLoadingVersions(true);
    try {
      const res = await api.listToolVersions(t);
      setRemoteVersions(res.versions);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoadingVersions(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 backdrop-blur-xs flex items-end sm:items-center justify-center sm:p-4"
      onClick={onClose}
    >
      <div
        className="w-full sm:max-w-2xl h-[88vh] rounded-t-3xl sm:rounded-2xl bg-[#11151f] border border-white/10 flex flex-col overflow-hidden safe-bottom"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div className="flex items-center justify-between px-4 py-3 border-b border-white/10 shrink-0">
          <div>
            <h3 className="font-semibold text-base">Global Tools (mise)</h3>
            <p className="text-[11px] text-zinc-400">Stored in persistent volume · available immediately to agy</p>
          </div>
          <button type="button" onClick={onClose} className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="flex-1 overflow-y-auto p-4 space-y-4">
          {!available && (
            <div className="text-xs rounded-xl bg-amber-500/10 border border-amber-500/30 text-amber-200 px-3 py-2.5">
              <code>mise</code> binary was not found in this environment. Inside the Docker image it is preinstalled automatically.
            </div>
          )}

          {error && (
            <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2">
              {error}
            </div>
          )}

          {/* Action bar */}
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={!available || checking}
              onClick={() => void handleCheckUpdates()}
              className="flex items-center gap-1.5 px-3 py-2 rounded-xl bg-white/10 hover:bg-white/15 disabled:opacity-40 text-xs font-medium"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${checking ? 'animate-spin' : ''}`} />
              Check Updates
            </button>
            <button
              type="button"
              disabled={!available || hasRunning}
              onClick={() => void handleUpgrade(undefined)}
              className="flex items-center gap-1.5 px-3 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-40 text-white text-xs font-medium"
            >
              <ArrowUpCircle className="h-3.5 w-3.5" />
              Upgrade All
            </button>
            <button
              type="button"
              disabled={!available || hasRunning}
              onClick={() => void handlePrune()}
              className="px-3 py-2 rounded-xl bg-white/5 hover:bg-white/10 border border-white/10 disabled:opacity-40 text-xs"
            >
              Prune Old
            </button>
            <label className="ml-auto flex items-center gap-1.5 text-[11px] text-zinc-400 cursor-pointer">
              <input
                type="checkbox"
                checked={bumpMode}
                onChange={(e) => setBumpMode(e.target.checked)}
                className="rounded accent-sky-500"
              />
              Bump major/minor
            </label>
          </div>

          {/* Installed tools */}
          <div className="space-y-2">
            <div className="text-xs font-semibold uppercase tracking-wider text-zinc-500">
              Installed ({tools.length})
            </div>
            {loading && tools.length === 0 ? (
              <div className="flex justify-center py-6">
                <Loader2 className="h-5 w-5 animate-spin text-zinc-400" />
              </div>
            ) : tools.length === 0 ? (
              <div className="rounded-xl border border-dashed border-white/10 px-4 py-6 text-center text-xs text-zinc-500">
                No global tools installed yet. Pick a preset or search below.
              </div>
            ) : (
              <div className="space-y-1.5">
                {tools.map((t) => {
                  const upd = outdatedMap.get(t.name);
                  const nextVer = upd ? (bumpMode && upd.bump ? upd.bump : upd.latest) : '';
                  const hasUpdate = Boolean(nextVer && nextVer !== t.version);
                  return (
                    <div
                      key={`${t.name}@${t.version}`}
                      className="flex items-center gap-2 rounded-xl border border-white/10 bg-white/[0.03] px-3 py-2.5"
                    >
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2 flex-wrap">
                          <span className="font-semibold text-sm text-zinc-100">{t.name}</span>
                          <span className="font-mono text-xs text-sky-300">{t.version}</span>
                          {hasUpdate && (
                            <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-300 border border-emerald-500/30">
                              → {nextVer}
                            </span>
                          )}
                        </div>
                        {t.requestedVersion && t.requestedVersion !== t.version && (
                          <div className="text-[11px] text-zinc-500">requested: {t.requestedVersion}</div>
                        )}
                      </div>
                      {hasUpdate && (
                        <button
                          type="button"
                          disabled={hasRunning}
                          onClick={() => void handleUpgrade(t.name)}
                          className="px-2.5 py-1.5 rounded-lg bg-emerald-500/20 hover:bg-emerald-500/30 text-emerald-300 text-xs font-medium disabled:opacity-40"
                        >
                          Update
                        </button>
                      )}
                      <button
                        type="button"
                        disabled={hasRunning}
                        onClick={() => void handleRemove(t.name)}
                        className="p-1.5 rounded-lg hover:bg-rose-500/20 text-zinc-500 hover:text-rose-400 disabled:opacity-40"
                        title="Remove tool"
                      >
                        <Trash2 className="h-4 w-4" />
                      </button>
                    </div>
                  );
                })}
              </div>
            )}
          </div>

          {/* Add tool */}
          <div className="rounded-2xl border border-white/10 bg-white/[0.02] p-3.5 space-y-3">
            <div className="text-xs font-semibold uppercase tracking-wider text-zinc-400 flex items-center gap-1.5">
              <Sparkles className="h-3.5 w-3.5 text-sky-400" />
              Add Tool
            </div>

            <div className="flex flex-wrap gap-1.5">
              {POPULAR_TOOLS.map((p) => (
                <button
                  key={p.name}
                  type="button"
                  disabled={!available || hasRunning}
                  onClick={() => {
                    setToolInput(p.name);
                    setVersionInput(p.defaultVersion);
                    setRemoteVersions([]);
                  }}
                  className="px-2.5 py-1 rounded-full bg-white/5 hover:bg-sky-500/20 border border-white/10 text-[11px] text-zinc-200 disabled:opacity-40"
                >
                  {p.label}
                </button>
              ))}
            </div>

            <div className="space-y-2 relative">
              <div className="flex gap-2">
                <div className="relative flex-1">
                  <Search className="h-3.5 w-3.5 text-zinc-500 absolute left-3 top-1/2 -translate-y-1/2" />
                  <input
                    value={toolInput}
                    onChange={(e) => setToolInput(e.target.value)}
                    placeholder="Tool name (e.g. go, java, uv)"
                    className="w-full rounded-xl bg-black/30 border border-white/10 pl-8 pr-3 py-2 text-xs focus:outline-none focus:border-sky-500/60"
                  />
                </div>
                <input
                  value={versionInput}
                  onChange={(e) => setVersionInput(e.target.value)}
                  placeholder="latest"
                  className="w-28 rounded-xl bg-black/30 border border-white/10 px-3 py-2 text-xs font-mono focus:outline-none focus:border-sky-500/60"
                />
              </div>

              {regResults.length > 0 && (
                <div className="flex flex-wrap gap-1">
                  {regResults.map((r) => (
                    <button
                      key={r.name}
                      type="button"
                      onClick={() => {
                        setToolInput(r.name);
                        setRegResults([]);
                      }}
                      className="text-[11px] font-mono px-2 py-0.5 rounded bg-sky-500/15 text-sky-300 hover:bg-sky-500/25"
                    >
                      {r.name}
                    </button>
                  ))}
                </div>
              )}

              {remoteVersions.length > 0 && (
                <div className="flex flex-wrap gap-1 max-h-24 overflow-y-auto pt-1">
                  {remoteVersions.map((v) => (
                    <button
                      key={v}
                      type="button"
                      onClick={() => setVersionInput(v)}
                      className={`text-[10px] font-mono px-2 py-0.5 rounded border ${
                        versionInput === v
                          ? 'bg-sky-500/30 border-sky-400 text-white'
                          : 'bg-white/5 border-white/10 text-zinc-300 hover:bg-white/10'
                      }`}
                    >
                      {v}
                    </button>
                  ))}
                </div>
              )}

              <div className="flex gap-2">
                <button
                  type="button"
                  disabled={!available || !toolInput.trim() || loadingVersions}
                  onClick={() => void handleLoadVersions()}
                  className="px-3 py-2 rounded-xl bg-white/10 hover:bg-white/15 disabled:opacity-40 text-xs"
                >
                  {loadingVersions ? 'Loading…' : 'Browse versions'}
                </button>
                <button
                  type="button"
                  disabled={!available || !toolInput.trim() || hasRunning}
                  onClick={() => void handleInstall(toolInput, versionInput)}
                  className="flex-1 flex items-center justify-center gap-1.5 px-3 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-40 text-white text-xs font-semibold"
                >
                  <Plus className="h-3.5 w-3.5" />
                  Install Globally
                </button>
              </div>
            </div>
          </div>

          {/* Live Job Output */}
          {latestJob && (
            <div className="rounded-2xl border border-white/10 bg-[#0b0d12] overflow-hidden">
              <div className="flex items-center gap-2 px-3 py-2 border-b border-white/10 text-xs">
                {latestJob.status === 'running' ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin text-sky-400" />
                ) : latestJob.status === 'succeeded' ? (
                  <CheckCircle2 className="h-3.5 w-3.5 text-emerald-400" />
                ) : (
                  <XCircle className="h-3.5 w-3.5 text-rose-400" />
                )}
                <span className="font-medium capitalize">{latestJob.action}</span>
                <span className="font-mono text-zinc-400 truncate">{latestJob.target}</span>
                <span className="ml-auto text-[10px] uppercase tracking-wider text-zinc-500">
                  {latestJob.status}
                </span>
              </div>
              <pre className="p-3 text-[11px] font-mono text-zinc-300 whitespace-pre-wrap max-h-48 overflow-y-auto">
                {latestJob.log || 'Starting…'}
              </pre>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
