import { useEffect, useState } from 'react';
import { Check, ChevronDown, ChevronRight, Copy, ExternalLink, Loader2, LogIn } from 'lucide-react';
import { api } from '../api';
import type { GHDeviceLoginState, GitStatus } from '../types';

interface Props {
  onConnected: (status: GitStatus) => void;
  showAuthorFields?: boolean;
}

export function GitHubConnectBox({ onConnected, showAuthorFields = false }: Props) {
  const [device, setDevice] = useState<GHDeviceLoginState>({ status: 'idle' });
  const [copied, setCopied] = useState(false);
  const [showToken, setShowToken] = useState(false);
  const [token, setToken] = useState('');
  const [gitName, setGitName] = useState('');
  const [gitEmail, setGitEmail] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  // Poll device-flow completion automatically every 2s while waiting on browser authorization.
  useEffect(() => {
    if (device.status !== 'waiting_browser' && device.status !== 'starting') return;
    const timer = window.setInterval(async () => {
      try {
        const res = await api.gitDeviceLoginStatus();
        setDevice(res.state);
        if (res.status.signedIn || res.state.status === 'done') {
          window.clearInterval(timer);
          onConnected(res.status);
        } else if (res.state.status === 'failed') {
          window.clearInterval(timer);
          setError(res.state.message || 'GitHub sign-in failed.');
        }
      } catch {
        // ignore transient poll errors
      }
    }, 2000);
    return () => window.clearInterval(timer);
  }, [device.status, onConnected]);

  const startDeviceFlow = async () => {
    setBusy(true);
    setError('');
    try {
      const st = await api.gitDeviceLoginStart();
      setDevice(st);
      if (st.status === 'failed') {
        setError(st.message || 'Failed to start GitHub device login.');
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const copyCode = async () => {
    if (!device.code) return;
    try {
      await navigator.clipboard.writeText(device.code);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      // ignore
    }
  };

  const connectWithToken = async () => {
    if (!token.trim()) return;
    setBusy(true);
    setError('');
    try {
      const st = await api.gitLogin(token.trim(), gitName.trim(), gitEmail.trim());
      setToken('');
      onConnected(st);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-3">
      {error && (
        <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2 break-words">
          {error}
        </div>
      )}

      {device.status === 'waiting_browser' && device.code ? (
        <div className="rounded-xl border border-sky-500/30 bg-sky-500/10 p-3.5 space-y-3">
          <div className="text-xs text-sky-200">
            Copy this one-time code and enter it on GitHub:
          </div>
          <div className="flex items-center gap-2">
            <div className="flex-1 text-center font-mono text-xl font-bold tracking-[0.2em] bg-black/40 border border-white/10 rounded-xl py-2.5 text-white select-all">
              {device.code}
            </div>
            <button
              type="button"
              onClick={() => void copyCode()}
              className="p-3 rounded-xl bg-white/10 hover:bg-white/20 text-zinc-100 shrink-0"
              title="Copy code"
            >
              {copied ? <Check className="h-4 w-4 text-emerald-400" /> : <Copy className="h-4 w-4" />}
            </button>
          </div>
          <a
            href={device.url || 'https://github.com/login/device'}
            target="_blank"
            rel="noreferrer"
            className="w-full flex items-center justify-center gap-2 py-2.5 rounded-xl bg-sky-500 hover:bg-sky-400 text-white text-xs font-semibold"
          >
            <ExternalLink className="h-3.5 w-3.5" />
            Open GitHub Sign-In
          </a>
          <div className="flex items-center justify-center gap-2 text-[11px] text-zinc-300">
            <Loader2 className="h-3.5 w-3.5 animate-spin text-sky-400" />
            Waiting for authorization…
          </div>
        </div>
      ) : (
        <button
          type="button"
          disabled={busy}
          onClick={() => void startDeviceFlow()}
          className="w-full flex items-center justify-center gap-2 py-2.5 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-white text-xs font-semibold"
        >
          {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <LogIn className="h-4 w-4" />}
          Sign in with GitHub
        </button>
      )}

      <div className="border-t border-white/5 pt-2">
        <button
          type="button"
          onClick={() => setShowToken((v) => !v)}
          className="flex items-center gap-1 text-[11px] text-zinc-400 hover:text-zinc-200"
        >
          {showToken ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
          Or connect with Personal Access Token
        </button>

        {showToken && (
          <div className="mt-2 space-y-2">
            <input
              type="password"
              value={token}
              onChange={(e) => setToken(e.target.value)}
              placeholder="ghp_... or github_pat_..."
              className="w-full rounded-xl bg-black/30 border border-white/10 px-3 py-2 text-xs font-mono focus:outline-none focus:border-sky-500"
            />
            {showAuthorFields && (
              <div className="grid grid-cols-2 gap-2">
                <input
                  value={gitName}
                  onChange={(e) => setGitName(e.target.value)}
                  placeholder="Git name (opt)"
                  className="rounded-xl bg-black/30 border border-white/10 px-3 py-1.5 text-xs focus:outline-none focus:border-sky-500"
                />
                <input
                  value={gitEmail}
                  onChange={(e) => setGitEmail(e.target.value)}
                  placeholder="Git email (opt)"
                  className="rounded-xl bg-black/30 border border-white/10 px-3 py-1.5 text-xs focus:outline-none focus:border-sky-500"
                />
              </div>
            )}
            <button
              type="button"
              disabled={busy || !token.trim()}
              onClick={() => void connectWithToken()}
              className="w-full py-2 rounded-xl bg-white/10 hover:bg-white/15 disabled:opacity-40 text-zinc-100 text-xs font-medium"
            >
              Connect Token
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
