import { useState } from 'react';
import { ExternalLink, Loader2, LogIn } from 'lucide-react';
import { api } from '../api';
import type { AgyLoginState } from '../types';

interface Props {
  onSignedIn: () => void;
}

export function AgyLoginGate({ onSignedIn }: Props) {
  const [state, setState] = useState<AgyLoginState>({ status: 'idle' });
  const [code, setCode] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const start = async () => {
    setBusy(true);
    setError('');
    try {
      const st = await api.agyAuthStart();
      setState(st);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!code.trim()) return;
    setBusy(true);
    setError('');
    try {
      const res = await api.agyAuthCode(code.trim());
      setState(res.login);
      if (res.signedIn) {
        onSignedIn();
      } else if (res.login.message) {
        setError(res.login.message);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="min-h-dvh flex items-center justify-center bg-[#0b0d12] px-4 safe-top safe-bottom">
      <div className="w-full max-w-md rounded-3xl border border-white/10 bg-[#131722] p-6 space-y-5 shadow-2xl">
        <div className="flex items-center gap-3">
          <img src="/icon.svg" alt="" className="h-10 w-10 rounded-xl" />
          <div>
            <h1 className="text-lg font-semibold">Sign in to Antigravity</h1>
            <p className="text-xs text-zinc-400">One-time headless login via official agy CLI</p>
          </div>
        </div>

        {error && (
          <div className="text-xs rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-200 px-3 py-2">
            {error}
          </div>
        )}

        {!state.url ? (
          <button
            type="button"
            disabled={busy}
            onClick={() => void start()}
            className="w-full flex items-center justify-center gap-2 py-3 rounded-xl bg-sky-500 hover:bg-sky-400 text-white font-semibold text-sm disabled:opacity-50"
          >
            {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <LogIn className="h-4 w-4" />}
            Start Google Sign-In
          </button>
        ) : (
          <form onSubmit={submit} className="space-y-4">
            <a
              href={state.url}
              target="_blank"
              rel="noreferrer"
              className="flex items-center justify-center gap-2 w-full py-2.5 rounded-xl bg-white/10 hover:bg-white/15 text-sky-300 text-sm font-medium border border-white/10"
            >
              <ExternalLink className="h-4 w-4" />
              Open Google Sign-In Page
            </a>

            <div className="space-y-1.5">
              <label className="text-xs text-zinc-400">Paste authorization code</label>
              <input
                value={code}
                onChange={(e) => setCode(e.target.value)}
                placeholder="4/0A..."
                className="w-full rounded-xl bg-black/30 border border-white/15 px-3 py-2.5 text-sm font-mono focus:outline-none focus:border-sky-500"
              />
            </div>

            <button
              type="submit"
              disabled={busy || !code.trim()}
              className="w-full flex items-center justify-center gap-2 py-2.5 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-white font-semibold text-sm"
            >
              {busy && <Loader2 className="h-4 w-4 animate-spin" />}
              Complete Sign-In
            </button>
          </form>
        )}
      </div>
    </div>
  );
}
