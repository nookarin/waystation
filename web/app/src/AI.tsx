import { useRef, useState, type FormEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { PREVIEW_CHAT_REPLY } from './preview';
import { api, getCsrf, isPreview, timeAgo, type AIKey, type AIProvider, type AIStatus } from './api';

type Msg = { role: 'user' | 'assistant'; content: string };

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** Returns the models once the provider answers, waking its machine first if needed. */
async function ensureOnline(p: AIProvider, phase: (s: string) => void): Promise<string[]> {
  let st = await api<AIStatus>('GET', `ai/providers/${p.id}/status`);
  if (st.online) return st.models;
  if (!p.mac) throw new Error('The AI server is offline and this provider has no MAC address, so it cannot be woken.');
  phase('Waking your PC…');
  await api('POST', `ai/providers/${p.id}/wake`);
  // Wake in short steps (a tunnel drops long requests): check every 3 s for up to 3 minutes.
  for (let i = 0; i < 60; i++) {
    await sleep(3000);
    st = await api<AIStatus>('GET', `ai/providers/${p.id}/status`);
    if (st.online) return st.models;
    phase(`Waiting for Ollama to start… ${(i + 1) * 3}s`);
  }
  throw new Error('The PC did not come up within 3 minutes. Check that Wake-on-LAN is on and Ollama is running.');
}

/** Reads Ollama's streamed lines and calls onToken for each piece of the reply. */
async function streamChat(id: string, model: string, messages: Msg[], onToken: (t: string) => void, signal: AbortSignal) {
  if (isPreview()) { // guest mode: a made-up reply, no request
    for (const w of PREVIEW_CHAT_REPLY.split(/(?<= )/)) { if (signal.aborted) return; onToken(w); await sleep(40); }
    return;
  }
  const res = await fetch(`api/ai/providers/${id}/chat`, {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': getCsrf() },
    body: JSON.stringify({ model, messages }),
  });
  if (!res.ok || !res.body) {
    const msg = ((await res.json().catch(() => null)) as { error?: string } | null)?.error ?? res.statusText;
    throw new Error(msg);
  }
  const reader = res.body.getReader();
  const dec = new TextDecoder();
  let buf = '';
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    buf += dec.decode(value, { stream: true });
    let nl: number;
    while ((nl = buf.indexOf('\n')) >= 0) {
      const line = buf.slice(0, nl).trim();
      buf = buf.slice(nl + 1);
      if (!line) continue;
      try {
        const j = JSON.parse(line) as { message?: { content?: string }; error?: string };
        if (j.error) throw new Error(j.error);
        if (j.message?.content) onToken(j.message.content);
      } catch (e) {
        if (e instanceof SyntaxError) continue;
        throw e;
      }
    }
  }
}

function Chat({ p }: { p: AIProvider }) {
  const [models, setModels] = useState<string[]>([]);
  const [model, setModel] = useState('');
  const [msgs, setMsgs] = useState<Msg[]>([]);
  const [input, setInput] = useState('');
  const [phase, setPhase] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const abort = useRef<AbortController | null>(null);

  const send = async (e: FormEvent) => {
    e.preventDefault();
    const text = input.trim();
    if (!text || busy) return;
    setError(''); setInput(''); setBusy(true);
    const history: Msg[] = [...msgs, { role: 'user', content: text }];
    setMsgs([...history, { role: 'assistant', content: '' }]);
    abort.current = new AbortController();
    try {
      let list = models;
      if (list.length === 0 || !model) {
        list = await ensureOnline(p, setPhase);
        setModels(list);
      }
      const use = model || list[0];
      if (!use) throw new Error('No models are installed on that Ollama server.');
      setModel(use);
      setPhase('');
      await streamChat(p.id, use, history, (t) => setMsgs((cur) => {
        const next = cur.slice();
        const last = next[next.length - 1]!;
        next[next.length - 1] = { ...last, content: last.content + t };
        return next;
      }), abort.current.signal);
    } catch (err) {
      if ((err as Error).name !== 'AbortError') setError((err as Error).message);
    } finally {
      setBusy(false); setPhase('');
    }
  };

  return (
    <div className="chat">
      <div className="row">
        <strong>{p.name}</strong>
        {models.length > 0 && (
          <select aria-label="Model" value={model} onChange={(e) => setModel(e.target.value)}>
            {models.map((m) => <option key={m} value={m}>{m}</option>)}
          </select>
        )}
        <button className="ghost" onClick={() => { abort.current?.abort(); setMsgs([]); setError(''); }}>New chat</button>
      </div>
      <div className="messages" aria-live="polite">
        {msgs.map((m, i) => (
          <p key={i} className={m.role === 'user' ? 'msg user' : 'msg'}><span className="muted small">{m.role === 'user' ? 'You' : 'AI'}</span><br />{m.content}</p>
        ))}
      </div>
      {phase && <p className="muted" role="status">{phase}</p>}
      {error && <p className="error" role="alert">{error}</p>}
      <form onSubmit={send} className="actions">
        <input aria-label="Message" className="grow" value={input} onChange={(e) => setInput(e.target.value)}
          placeholder="Ask your local AI…" disabled={busy} />
        <button type="submit" disabled={busy || !input.trim()}>Send</button>
        {busy && <button type="button" className="ghost" onClick={() => abort.current?.abort()}>Stop</button>}
      </form>
    </div>
  );
}

function KeysSection({ providers }: { providers: AIProvider[] }) {
  const qc = useQueryClient();
  const keys = useQuery({ queryKey: ['ai-keys'], queryFn: () => api<AIKey[]>('GET', 'ai/keys') });
  const [name, setName] = useState('');
  const [providerId, setProviderId] = useState('');
  const [days, setDays] = useState(0);
  const [fresh, setFresh] = useState<{ name: string; secret: string } | null>(null);
  const [copied, setCopied] = useState(false);
  const refresh = () => qc.invalidateQueries({ queryKey: ['ai-keys'] });
  const create = useMutation({
    mutationFn: () => api<{ key: AIKey; secret: string }>('POST', 'ai/keys',
      { name, provider_id: providerId || providers[0]?.id, expires_days: days }),
    onSuccess: (r) => { setFresh({ name: r.key.name, secret: r.secret }); setCopied(false); setName(''); void refresh(); },
  });
  const revoke = useMutation({ mutationFn: (id: string) => api('DELETE', `ai/keys/${id}`), onSuccess: () => void refresh() });
  const baseUrl = new URL('v1', document.baseURI).href;
  const submit = (e: FormEvent) => { e.preventDefault(); create.mutate(); };
  const nameOf = (id: string) => providers.find((p) => p.id === id)?.name ?? 'removed';

  return (
    <>
      <h3>API keys for other apps</h3>
      <p className="muted small">
        Apps that speak the OpenAI format (Open WebUI, Continue, phone chat apps, scripts) can use your local AI with a key.
        Set the app's base URL to <code>{baseUrl}</code>. A key can only chat with one AI server. If the PC is asleep it is woken
        and the app gets a "retry in 15 seconds" answer, so retry once.
      </p>
      {fresh && (
        <div className="warn" role="status">
          <strong>Key for “{fresh.name}”. Copy it now, it is not shown again.</strong>
          <div className="actions wrap">
            <code data-testid="new-key" style={{ wordBreak: 'break-all' }}>{fresh.secret}</code>
            <button type="button" onClick={() => { void navigator.clipboard?.writeText(fresh.secret); setCopied(true); }}>
              {copied ? 'Copied' : 'Copy'}
            </button>
            <button type="button" className="ghost" onClick={() => setFresh(null)}>Done</button>
          </div>
        </div>
      )}
      <ul className="list">
        {(keys.data ?? []).map((k) => (
          <li key={k.id} className="item">
            <div className="grow">
              <strong>{k.name}</strong> <code>{k.prefix}…</code>
              <div className="meta">
                {nameOf(k.provider_id)} · {k.last_used_at ? `used ${timeAgo(k.last_used_at)}` : 'never used'}
                {k.expires_at ? ` · expires ${new Date(k.expires_at).toLocaleDateString()}` : ' · no expiry'}
              </div>
            </div>
            <button className="danger" onClick={() => { if (window.confirm(`Revoke ${k.name}? Apps using it stop working.`)) revoke.mutate(k.id); }}>Revoke</button>
          </li>
        ))}
      </ul>
      {keys.data?.length === 0 && <p className="muted">No keys yet.</p>}
      {providers.length > 0 && (
        <form onSubmit={submit}>
          <label className="field"><span>Key name</span>
            <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={40} placeholder="phone app" /></label>
          <label className="field"><span>AI server</span>
            <select value={providerId || providers[0]!.id} onChange={(e) => setProviderId(e.target.value)}>
              {providers.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select></label>
          <label className="field"><span>Expires</span>
            <select value={days} onChange={(e) => setDays(Number(e.target.value))}>
              <option value={0}>Never</option><option value={30}>In 30 days</option><option value={90}>In 90 days</option><option value={365}>In a year</option>
            </select></label>
          <button type="submit" disabled={create.isPending}>Create API key</button>
          {create.isError && <p className="error" role="alert">{create.error.message}</p>}
        </form>
      )}
    </>
  );
}

export function AIPage() {
  const qc = useQueryClient();
  const list = useQuery({ queryKey: ['ai-providers'], queryFn: () => api<AIProvider[]>('GET', 'ai/providers') });
  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [mac, setMac] = useState('');
  const [open, setOpen] = useState<string | null>(null);
  const add = useMutation({
    mutationFn: () => api('POST', 'ai/providers', { name, url, mac }),
    onSuccess: () => { setName(''); setUrl(''); setMac(''); void qc.invalidateQueries({ queryKey: ['ai-providers'] }); },
  });
  const del = useMutation({
    mutationFn: (id: string) => api('DELETE', `ai/providers/${id}`),
    onSuccess: () => { setOpen(null); void qc.invalidateQueries({ queryKey: ['ai-providers']}); },
  });
  const submit = (e: FormEvent) => { e.preventDefault(); add.mutate(); };
  const providers = list.data ?? [];
  const current = providers.find((p) => p.id === open);

  return (
    <section className="card">
      <h2>Local AI</h2>
      <p className="muted">Chat with Ollama running on a PC at home. If the PC is asleep, the Station wakes it first (Wake-on-LAN).</p>
      {list.isError && <p className="error" role="alert">{list.error.message}</p>}
      {providers.length === 0 && !list.isPending && <p className="muted">No AI server added yet.</p>}
      <ul className="list">
        {providers.map((p) => (
          <li key={p.id} className="item">
            <div className="grow">
              <strong>{p.name}</strong>
              <div className="meta">{p.url}{p.mac ? ` · can be woken (${p.mac})` : ' · no MAC, cannot be woken'}</div>
            </div>
            <div className="actions">
              <button onClick={() => setOpen(open === p.id ? null : p.id)}>{open === p.id ? 'Close chat' : 'Chat'}</button>
              <button className="danger" onClick={() => { if (window.confirm(`Remove ${p.name}?`)) del.mutate(p.id); }}>Remove</button>
            </div>
          </li>
        ))}
      </ul>
      {current && <Chat key={current.id} p={current} />}

      <h3>Add an AI server</h3>
      <form onSubmit={submit}>
        <label className="field"><span>Name</span>
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={40} placeholder="Gaming PC" /></label>
        <label className="field"><span>Address</span>
          <input value={url} onChange={(e) => setUrl(e.target.value)} required placeholder="http://192.168.1.50:11434" />
          <small className="muted">The PC's LAN address. Ollama must listen on the network (OLLAMA_HOST=0.0.0.0).</small></label>
        <label className="field"><span>MAC address (to wake it)</span>
          <input value={mac} onChange={(e) => setMac(e.target.value)} placeholder="aa:bb:cc:dd:ee:ff" />
          <small className="muted">Optional. Needs Wake-on-LAN enabled in the PC's BIOS and network card.</small></label>
        <button type="submit" disabled={add.isPending}>Add AI server</button>
        {add.isError && <p className="error" role="alert">{add.error.message}</p>}
      </form>
      <KeysSection providers={providers} />
    </section>
  );
}
