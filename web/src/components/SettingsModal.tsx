import { useEffect, useState } from 'react';
import { Bell, BellOff, GitBranch, LogOut, Send, X } from 'lucide-react';
import { api } from '../api';
import type { GitStatus, MeResponse } from '../types';

interface Props {
  open: boolean;
  me: MeResponse | null;
  onClose: () => void;
  onLogout: () => void;
}

function urlBase64ToUint8Array(base64String: string) {
  const padding = '='.repeat((4 - (base64String.length % 4)) % 4);
  const base64 = (base64String + padding).replace(/-/g, '+').replace(/_/g, '/');
  const raw = window.atob(base64);
  const output = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; ++i) {
    output[i] = raw.charCodeAt(i);
  }
  return output;
}

export function SettingsModal({ open, me, onClose, onLogout }: Props) {
  const [pushEnabled, setPushEnabled] = useState(false);
  const [pushSupported] = useState(() => 'serviceWorker' in navigator && 'PushManager' in window);
  const [statusMsg, setStatusMsg] = useState('');
  const [busy, setBusy] = useState(false);

  const [gitStatus, setGitStatus] = useState<GitStatus | null>(null);
  const [ghToken, setGhToken] = useState('');
  const [gitName, setGitName] = useState('');
  const [gitEmail, setGitEmail] = useState('');
  const [gitMsg, setGitMsg] = useState('');
  const [gitBusy, setGitBusy] = useState(false);

  useEffect(() => {
    if (!open) return;
    api.gitStatus().then(setGitStatus).catch(() => {});
  }, [open]);

  useEffect(() => {
    if (!open || !pushSupported) return;
    navigator.serviceWorker.ready
      .then((reg) => reg.pushManager.getSubscription())
      .then((sub) => setPushEnabled(Boolean(sub)))
      .catch(() => {});
  }, [open, pushSupported]);

  if (!open) return null;

  const enablePush = async () => {
    setBusy(true);
    setStatusMsg('');
    try {
      const perm = await Notification.requestPermission();
      if (perm !== 'granted') {
        setStatusMsg('Notification permission denied.');
        return;
      }
      const { publicKey } = await api.vapidKey();
      const reg = await navigator.serviceWorker.ready;
      const sub = await reg.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: urlBase64ToUint8Array(publicKey),
      });
      await api.subscribePush(sub.toJSON());
      setPushEnabled(true);
      setStatusMsg('Push notifications enabled for this device.');
    } catch (e) {
      setStatusMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const disablePush = async () => {
    setBusy(true);
    setStatusMsg('');
    try {
      const reg = await navigator.serviceWorker.ready;
      const sub = await reg.pushManager.getSubscription();
      if (sub) {
        await api.unsubscribePush(sub.endpoint);
        await sub.unsubscribe();
      }
      setPushEnabled(false);
      setStatusMsg('Push notifications disabled.');
    } catch (e) {
      setStatusMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const sendTest = async () => {
    try {
      await api.testPush();
      setStatusMsg('Test notification dispatched!');
    } catch (e) {
      setStatusMsg(e instanceof Error ? e.message : String(e));
    }
  };

  const connectGitHub = async () => {
    if (!ghToken.trim()) return;
    setGitBusy(true);
    setGitMsg('');
    try {
      const st = await api.gitLogin(ghToken.trim(), gitName.trim(), gitEmail.trim());
      setGitStatus(st);
      setGhToken('');
      setGitMsg('GitHub connected.');
    } catch (e) {
      setGitMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setGitBusy(false);
    }
  };

  const disconnectGitHub = async () => {
    setGitBusy(true);
    setGitMsg('');
    try {
      await api.gitLogout();
      const st = await api.gitStatus();
      setGitStatus(st);
      setGitMsg('Disconnected from GitHub.');
    } catch (e) {
      setGitMsg(e instanceof Error ? e.message : String(e));
    } finally {
      setGitBusy(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/70 backdrop-blur-xs flex items-end sm:items-center justify-center sm:p-4"
      onClick={onClose}
    >
      <div
        className="w-full sm:max-w-md rounded-t-3xl sm:rounded-2xl bg-[#131722] border border-white/10 p-4 safe-bottom space-y-4 max-h-[88dvh] overflow-y-auto"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between">
          <h3 className="font-semibold text-base">Settings</h3>
          <button type="button" onClick={onClose} className="p-1.5 rounded-lg hover:bg-white/10 text-zinc-400">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="rounded-2xl border border-white/10 bg-white/[0.03] p-3.5 space-y-2 text-xs">
          <div className="flex justify-between">
            <span className="text-zinc-400">User</span>
            <span className="font-mono text-zinc-100">{me?.user?.login || '—'}</span>
          </div>
          <div className="flex justify-between">
            <span className="text-zinc-400">Transport</span>
            <span className="font-mono text-zinc-100">{me?.mode || '—'}</span>
          </div>
          <div className="flex justify-between">
            <span className="text-zinc-400">ACP Engine</span>
            <span className={me?.acpRunning ? 'text-emerald-400' : 'text-amber-400'}>
              {me?.acpRunning ? 'Running' : 'Stopped'}
              {me?.agentInfo?.agentInfo?.version ? ` (v${me.agentInfo.agentInfo.version})` : ''}
            </span>
          </div>
        </div>

        <div className="rounded-2xl border border-white/10 bg-white/[0.03] p-3.5 space-y-3">
          <div className="text-sm font-semibold">Push Notifications</div>
          {me && !me.pushConfigured && (
            <div className="text-xs rounded-xl bg-amber-500/10 border border-amber-500/30 text-amber-200 px-3 py-2">
              Set <code className="font-mono">VAPID_SUBJECT</code> (e.g. <code className="font-mono">mailto:you@example.com</code> or an <code className="font-mono">https://</code> URL) in your environment to enable Web Push (required by iOS APNs).
            </div>
          )}
          {!pushSupported ? (
            <p className="text-xs text-zinc-400">
              On iOS, add AGY Remote to your Home Screen via Safari Share → Add to Home Screen to enable Web Push.
            </p>
          ) : (
            <div className="flex gap-2">
              {pushEnabled ? (
                <>
                  <button
                    type="button"
                    disabled={busy || (me ? !me.pushConfigured : false)}
                    onClick={() => void sendTest()}
                    className="flex-1 flex items-center justify-center gap-1.5 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-40 text-white text-xs font-medium"
                  >
                    <Send className="h-3.5 w-3.5" />
                    Test
                  </button>
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => void disablePush()}
                    className="flex-1 flex items-center justify-center gap-1.5 py-2 rounded-xl bg-white/10 hover:bg-white/15 text-xs font-medium"
                  >
                    <BellOff className="h-3.5 w-3.5" />
                    Disable
                  </button>
                </>
              ) : (
                <button
                  type="button"
                  disabled={busy || (me ? !me.pushConfigured : false)}
                  onClick={() => void enablePush()}
                  className="w-full flex items-center justify-center gap-1.5 py-2.5 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-40 text-white text-xs font-semibold"
                >
                  <Bell className="h-4 w-4" />
                  Enable Push Notifications
                </button>
              )}
            </div>
          )}
          {statusMsg && <p className="text-[11px] text-zinc-300">{statusMsg}</p>}
        </div>

        <div className="rounded-2xl border border-white/10 bg-white/[0.03] p-3.5 space-y-3">
          <div className="flex items-center gap-2 text-sm font-semibold">
            <GitBranch className="h-4 w-4 text-sky-400" />
            GitHub &amp; Git
          </div>
          {gitStatus?.signedIn ? (
            <div className="space-y-2 text-xs">
              <div className="flex justify-between">
                <span className="text-zinc-400">Account</span>
                <span className="font-mono text-emerald-400">
                  @{gitStatus.login || 'connected'}{gitStatus.viaEnv ? ' (env)' : ''}
                </span>
              </div>
              {(gitStatus.gitName || gitStatus.gitEmail) && (
                <div className="flex justify-between gap-2">
                  <span className="text-zinc-400">Commit author</span>
                  <span className="font-mono text-zinc-200 truncate">
                    {gitStatus.gitName} {gitStatus.gitEmail ? `<${gitStatus.gitEmail}>` : ''}
                  </span>
                </div>
              )}
              {!gitStatus.viaEnv && (
                <button
                  type="button"
                  disabled={gitBusy}
                  onClick={() => void disconnectGitHub()}
                  className="w-full py-2 rounded-xl bg-white/10 hover:bg-rose-500/20 text-zinc-200 hover:text-rose-200 text-xs font-medium disabled:opacity-40"
                >
                  Disconnect GitHub
                </button>
              )}
            </div>
          ) : (
            <div className="space-y-2">
              <input
                type="password"
                value={ghToken}
                onChange={(e) => setGhToken(e.target.value)}
                placeholder="GitHub token (ghp_... / github_pat_...)"
                className="w-full rounded-xl bg-black/30 border border-white/10 px-3 py-2 text-xs font-mono focus:outline-none focus:border-sky-500"
              />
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
              <button
                type="button"
                disabled={gitBusy || !ghToken.trim()}
                onClick={() => void connectGitHub()}
                className="w-full py-2 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-40 text-white text-xs font-semibold"
              >
                Connect GitHub
              </button>
            </div>
          )}
          {gitMsg && <p className="text-[11px] text-zinc-300">{gitMsg}</p>}
        </div>

        {me?.passwordEnabled && (
          <button
            type="button"
            onClick={onLogout}
            className="w-full flex items-center justify-center gap-2 py-2.5 rounded-xl bg-white/5 hover:bg-rose-500/20 text-zinc-300 hover:text-rose-300 border border-white/10 text-xs font-medium"
          >
            <LogOut className="h-4 w-4" />
            Sign Out
          </button>
        )}
      </div>
    </div>
  );
}
