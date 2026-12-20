import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  ArrowUp,
  ImagePlus,
  Sparkles,
  Square,
  X,
  Zap,
  Shield,
} from 'lucide-react';
import { api } from '../api';
import type { ConfigOption, PromptPart, Session } from '../types';

interface Props {
  session: Session | null;
  onSend: (parts: PromptPart[]) => void;
  onCancel: () => void;
  onSetConfig: (configId: string, value: string) => void;
}

export function Composer({ session, onSend, onCancel, onSetConfig }: Props) {
  const [text, setText] = useState('');
  const [images, setImages] = useState<{ data: string; mimeType: string; name: string }[]>([]);
  const [picker, setPicker] = useState<ConfigOption | null>(null);
  const [fileMatches, setFileMatches] = useState<string[]>([]);
  const [fileToken, setFileToken] = useState<string | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  const running = session?.status === 'running' || session?.status === 'waiting_permission';

  // Detect "/" slash commands
  const slashQuery =
    text.startsWith('/') && !text.includes(' ') && !text.includes('\n') ? text.slice(1).toLowerCase() : null;
  const matchedCommands =
    slashQuery !== null && session?.availableCommands
      ? session.availableCommands.filter((c) => c.name.toLowerCase().includes(slashQuery)).slice(0, 8)
      : [];

  // Detect "@file" mention token
  useEffect(() => {
    if (!session?.cwd) {
      setFileMatches([]);
      setFileToken(null);
      return;
    }
    const m = text.match(/@([^\s@]*)$/);
    if (!m) {
      setFileMatches([]);
      setFileToken(null);
      return;
    }
    const q = m[1] ?? '';
    setFileToken(q);
    const t = window.setTimeout(async () => {
      try {
        const res = await api.searchFiles(session.cwd, q);
        setFileMatches(res.files.slice(0, 8));
      } catch {
        setFileMatches([]);
      }
    }, 150);
    return () => window.clearTimeout(t);
  }, [text, session?.cwd]);

  // Auto-resize textarea
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [text]);

  const handleFiles = async (files: FileList | null) => {
    if (!files) return;
    for (const file of Array.from(files)) {
      if (!file.type.startsWith('image/')) continue;
      const dataUrl = await new Promise<string>((resolve) => {
        const reader = new FileReader();
        reader.onload = () => resolve(String(reader.result ?? ''));
        reader.readAsDataURL(file);
      });
      const base64 = dataUrl.split(',')[1] ?? '';
      if (base64) {
        setImages((prev) => [...prev, { data: base64, mimeType: file.type, name: file.name }]);
      }
    }
  };

  const submit = () => {
    if (!session) return;
    const trimmed = text.trim();
    if (!trimmed && images.length === 0) return;
    const parts: PromptPart[] = [];
    for (const img of images) {
      parts.push({ type: 'image', data: img.data, mimeType: img.mimeType });
    }
    if (trimmed) {
      parts.push({ type: 'text', text: trimmed });
    }
    onSend(parts);
    setText('');
    setImages([]);
  };

  const modelOpt = session?.configOptions?.find((o) => o.id === 'model');
  const thoughtOpt = session?.configOptions?.find((o) => o.id === 'thought_level');
  const modeOpt = session?.configOptions?.find((o) => o.id === 'mode');

  const labelFor = (opt?: ConfigOption) => {
    if (!opt) return '';
    return opt.options.find((c) => c.value === opt.currentValue)?.name || opt.currentValue;
  };

  return (
    <div className="border-t border-white/10 bg-[#0b0d12]/95 backdrop-blur-md px-3 pt-2 pb-2 safe-bottom shrink-0 relative">
      {/* Slash command popup */}
      {matchedCommands.length > 0 && (
        <div className="absolute bottom-full left-3 right-3 mb-2 max-w-3xl mx-auto rounded-2xl border border-white/10 bg-[#151924] shadow-2xl overflow-hidden max-h-60 overflow-y-auto z-20">
          {matchedCommands.map((cmd) => (
            <button
              key={cmd.name}
              type="button"
              onClick={() => setText(`/${cmd.name} `)}
              className="w-full px-3 py-2.5 text-left hover:bg-white/10 border-b border-white/5 last:border-0"
            >
              <div className="text-xs font-semibold text-sky-400">/{cmd.name}</div>
              <div className="text-[11px] text-zinc-400 truncate">{cmd.description}</div>
            </button>
          ))}
        </div>
      )}

      {/* @file mention popup */}
      {fileToken !== null && fileMatches.length > 0 && (
        <div className="absolute bottom-full left-3 right-3 mb-2 max-w-3xl mx-auto rounded-2xl border border-white/10 bg-[#151924] shadow-2xl overflow-hidden max-h-56 overflow-y-auto z-20">
          {fileMatches.map((fp) => (
            <button
              key={fp}
              type="button"
              onClick={() => {
                setText((prev) => prev.replace(/@([^\s@]*)$/, `@${fp} `));
                setFileMatches([]);
              }}
              className="w-full px-3 py-2 text-left text-xs font-mono text-zinc-200 hover:bg-white/10 border-b border-white/5 last:border-0 truncate"
            >
              {fp}
            </button>
          ))}
        </div>
      )}

      <div className="max-w-3xl mx-auto space-y-2">
        {/* Quick config pills */}
        {session && (
          <div className="flex items-center gap-1.5 overflow-x-auto no-scrollbar pb-0.5">
            {modelOpt && (
              <button
                type="button"
                onClick={() => setPicker(modelOpt)}
                className="flex items-center gap-1 px-2.5 py-1 rounded-full bg-white/5 hover:bg-white/10 border border-white/10 text-[11px] text-zinc-200 shrink-0"
              >
                <Sparkles className="h-3 w-3 text-sky-400" />
                {labelFor(modelOpt)}
              </button>
            )}
            {thoughtOpt && (
              <button
                type="button"
                onClick={() => setPicker(thoughtOpt)}
                className="flex items-center gap-1 px-2.5 py-1 rounded-full bg-white/5 hover:bg-white/10 border border-white/10 text-[11px] text-zinc-200 shrink-0"
              >
                <Zap className="h-3 w-3 text-violet-400" />
                {labelFor(thoughtOpt)}
              </button>
            )}
            {modeOpt && (
              <button
                type="button"
                onClick={() => setPicker(modeOpt)}
                className="flex items-center gap-1 px-2.5 py-1 rounded-full bg-white/5 hover:bg-white/10 border border-white/10 text-[11px] text-zinc-200 shrink-0"
              >
                <Shield className="h-3 w-3 text-emerald-400" />
                {labelFor(modeOpt)}
              </button>
            )}
          </div>
        )}

        {/* Attached image thumbnails */}
        {images.length > 0 && (
          <div className="flex items-center gap-2 overflow-x-auto">
            {images.map((img, i) => (
              <div key={i} className="relative shrink-0">
                <img
                  src={`data:${img.mimeType};base64,${img.data}`}
                  alt={img.name}
                  className="h-14 w-14 rounded-lg object-cover border border-white/15"
                />
                <button
                  type="button"
                  onClick={() => setImages((prev) => prev.filter((_, idx) => idx !== i))}
                  className="absolute -top-1.5 -right-1.5 h-5 w-5 rounded-full bg-zinc-900 border border-white/20 flex items-center justify-center text-zinc-300"
                >
                  <X className="h-3 w-3" />
                </button>
              </div>
            ))}
          </div>
        )}

        {/* Input box */}
        <div className="flex items-end gap-2 rounded-2xl border border-white/15 bg-[#131722] px-2.5 py-2 focus-within:border-sky-500/60 transition">
          <input
            ref={fileInputRef}
            type="file"
            accept="image/*"
            multiple
            className="hidden"
            onChange={(e) => {
              void handleFiles(e.target.files);
              e.target.value = '';
            }}
          />
          <button
            type="button"
            disabled={!session}
            onClick={() => fileInputRef.current?.click()}
            className="p-2 rounded-xl text-zinc-400 hover:text-zinc-100 hover:bg-white/10 disabled:opacity-40 shrink-0"
            aria-label="Attach image"
          >
            <ImagePlus className="h-5 w-5" />
          </button>

          <textarea
            ref={textareaRef}
            rows={1}
            disabled={!session}
            value={text}
            onChange={(e) => setText(e.target.value)}
            onPaste={(e) => {
              if (e.clipboardData.files.length > 0) {
                void handleFiles(e.clipboardData.files);
              }
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing && window.innerWidth >= 768) {
                e.preventDefault();
                submit();
              }
            }}
            placeholder={session ? 'Message Antigravity… (/ commands, @ files)' : 'Select or create a chat'}
            className="flex-1 bg-transparent resize-none text-[15px] leading-snug text-zinc-100 placeholder:text-zinc-500 focus:outline-none max-h-40 py-1.5"
          />

          {running ? (
            <button
              type="button"
              onClick={onCancel}
              className="h-9 w-9 rounded-xl bg-rose-500 hover:bg-rose-400 text-white flex items-center justify-center shrink-0 transition"
              aria-label="Stop"
            >
              <Square className="h-4 w-4 fill-current" />
            </button>
          ) : (
            <button
              type="button"
              disabled={!session || (!text.trim() && images.length === 0)}
              onClick={submit}
              className="h-9 w-9 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:bg-zinc-700 disabled:text-zinc-400 text-white flex items-center justify-center shrink-0 transition"
              aria-label="Send"
            >
              <ArrowUp className="h-5 w-5" />
            </button>
          )}
        </div>
      </div>

      {/* Bottom sheet picker rendered via portal so backdrop-blur on Composer cannot clip fixed positioning */}
      {picker &&
        createPortal(
          <div
            className="fixed inset-0 z-50 bg-black/60 backdrop-blur-xs flex items-end sm:items-center justify-center p-0 sm:p-4"
            onClick={() => setPicker(null)}
          >
            <div
              className="w-full sm:max-w-md rounded-t-3xl sm:rounded-2xl bg-[#131722] border border-white/10 p-4 safe-bottom max-h-[80dvh] flex flex-col"
              onClick={(e) => e.stopPropagation()}
            >
              <div className="flex items-center justify-between pb-3 border-b border-white/10 shrink-0">
                <span className="font-semibold text-sm">{picker.name}</span>
                <button
                  type="button"
                  onClick={() => setPicker(null)}
                  className="p-1 rounded-lg hover:bg-white/10 text-zinc-400"
                >
                  <X className="h-4 w-4" />
                </button>
              </div>
              <div className="mt-2 flex-1 min-h-0 overflow-y-auto space-y-1">
                {picker.options.map((choice) => {
                  const selected = choice.value === picker.currentValue;
                  return (
                    <button
                      key={choice.value}
                      type="button"
                      onClick={() => {
                        onSetConfig(picker.id, choice.value);
                        setPicker(null);
                      }}
                      className={`w-full text-left px-3 py-2.5 rounded-xl transition ${
                        selected
                          ? 'bg-sky-500/20 border border-sky-500/40 text-white'
                          : 'hover:bg-white/5 border border-transparent text-zinc-200'
                      }`}
                    >
                      <div className="text-sm font-medium">{choice.name}</div>
                      {choice.description && (
                        <div className="text-xs text-zinc-400 mt-0.5">{choice.description}</div>
                      )}
                    </button>
                  );
                })}
              </div>
            </div>
          </div>,
          document.body
        )}
    </div>
  );
}
