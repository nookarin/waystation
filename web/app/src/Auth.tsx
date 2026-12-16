import { useState, type FormEvent } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, setPreview, type RegistrationMode } from './api';

function Field(props: { label: string; value: string; onChange: (v: string) => void; type?: string; autoComplete?: string; hint?: string }) {
  return (
    <label className="field">
      <span>{props.label}</span>
      <input value={props.value} type={props.type ?? 'text'} autoComplete={props.autoComplete}
        onChange={(e) => props.onChange(e.target.value)} required />
      {props.hint && <small className="muted">{props.hint}</small>}
    </label>
  );
}

function useAuthMutation(path: string, body: () => unknown) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api('POST', path, body()),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['state'] }),
  });
}

export function SetupPage() {
  const [code, setCode] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const m = useAuthMutation('setup', () => ({ setup_code: code, username, password }));
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate(); };
  return (
    <section className="card narrow">
      <h1>Set up Waystation</h1>
      <p>Create the admin account. The one-time setup code is printed in the Station's log
        (<code>docker logs waystation</code>).</p>
      <form onSubmit={submit}>
        <Field label="Setup code" value={code} onChange={setCode} autoComplete="off" />
        <Field label="Admin username" value={username} onChange={setUsername} autoComplete="username" />
        <Field label="Password" value={password} onChange={setPassword} type="password" autoComplete="new-password"
          hint="At least 12 characters. A passphrase works well." />
        <button type="submit" disabled={m.isPending}>Create admin account</button>
        {m.isError && <p className="error" role="alert">{m.error.message}</p>}
      </form>
    </section>
  );
}

export function AuthPage({ mode, demo = false }: { mode: RegistrationMode; demo?: boolean }) {
  const [tab, setTab] = useState<'login' | 'register'>('login');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [invite, setInvite] = useState('');
  const login = useAuthMutation('login', () => ({ username, password }));
  const register = useAuthMutation('register', () => ({ username, password, invite_code: invite }));
  const tryDemo = useAuthMutation('demo', () => undefined);
  const qc = useQueryClient();
  // Guest mode is only in the browser: no request is made and no session is created.
  const guestMode = () => { setPreview(true); void qc.invalidateQueries({ queryKey: ['state'] }); };
  const canRegister = mode !== 'closed';
  const m = tab === 'login' ? login : register;
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate(); };
  return (
    <section className="card narrow">
      <h1>Waystation</h1>
      {canRegister && (
        <div className="tabs" role="tablist">
          <button role="tab" aria-selected={tab === 'login'} onClick={() => setTab('login')}>Sign in</button>
          <button role="tab" aria-selected={tab === 'register'} onClick={() => setTab('register')}>Create account</button>
        </div>
      )}
      <form onSubmit={submit}>
        <Field label="Username" value={username} onChange={setUsername} autoComplete="username" />
        <Field label="Password" value={password} onChange={setPassword} type="password"
          autoComplete={tab === 'login' ? 'current-password' : 'new-password'} />
        {tab === 'register' && mode === 'invite-only' &&
          <Field label="Invite code" value={invite} onChange={setInvite} autoComplete="off" />}
        <button type="submit" disabled={m.isPending}>{tab === 'login' ? 'Sign in' : 'Create account'}</button>
        {m.isError && <p className="error" role="alert">{m.error.message}</p>}
      </form>
      <div className="demo">
        <p className="muted small">Just looking? See the dashboard with sample data. Nothing works, it is only a preview.</p>
        <button type="button" className="ghost" onClick={guestMode}>Guest mode</button>
      </div>
      {demo && (
        <div className="demo">
          <p className="muted small">Want to try the real thing for a couple of hours? No account needed.</p>
          <button type="button" className="ghost" disabled={tryDemo.isPending} onClick={() => tryDemo.mutate()}>
            Try the demo
          </button>
          {tryDemo.isError && <p className="error" role="alert">{tryDemo.error.message}</p>}
        </div>
      )}
    </section>
  );
}
