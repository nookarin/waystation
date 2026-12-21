import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError, setCsrf, type State } from './api';
import { AuthPage, SetupPage } from './Auth';
import { DevicesPage } from './Devices';
import { LockersPage } from './Lockers';
import { RoutesPage, SettingsPage, UsersPage } from './Admin';
import { AIPage } from './AI';

type Tab = 'devices' | 'lockers' | 'ai' | 'routes' | 'users' | 'settings';

function useHashTab(): [Tab, (t: Tab) => void] {
  const read = (): Tab => {
    const h = window.location.hash.replace(/^#\/?/, '');
    return (['devices', 'lockers', 'ai', 'routes', 'users', 'settings'] as const).find((t) => t === h) ?? 'devices';
  };
  const [tab, setTab] = useState<Tab>(read);
  useEffect(() => {
    const on = () => setTab(read());
    window.addEventListener('hashchange', on);
    return () => window.removeEventListener('hashchange', on);
  }, []);
  return [tab, (t) => { window.location.hash = '/' + t; }];
}

export function App() {
  const state = useQuery({ queryKey: ['state'], queryFn: () => api<State>('GET', 'state') });
  setCsrf(state.data?.csrf);

  if (state.isPending) return <p className="center muted">Loading the Departures Board…</p>;
  if (state.isError) return <p className="center error" role="alert">Cannot reach the Station: {state.error.message}</p>;
  const s = state.data;
  if (s.setup_required) return <SetupPage />;
  if (!s.user) return <AuthPage mode={s.registration_mode} demo={s.demo} />;
  return <Shell state={s} />;
}

function Shell({ state }: { state: State }) {
  const [tab, go] = useHashTab();
  const qc = useQueryClient();
  const user = state.user!;
  const admin = user.role === 'admin';
  const guest = !!user.guest;
  const preview = !!state.preview;
  const signedOut = () => {
    setCsrf(undefined);
    // Drop everything except the state query, which the page is still watching, then reload it.
    // (Clearing the state query too would leave the page showing the old session until a refresh.)
    qc.removeQueries({ predicate: (q) => q.queryKey[0] !== 'state' });
    void qc.invalidateQueries({ queryKey: ['state'] });
  };
  const logout = useMutation({
    mutationFn: () => api('POST', 'logout'),
    onSuccess: signedOut,
    // 401: the session had already ended (expired, revoked, or a demo guest that was cleaned up),
    // so the user is signed out anyway. Anything else is shown next to the button.
    onError: (err) => { if (err instanceof ApiError && err.status === 401) signedOut(); },
  });
  const tabs: [Tab, string, boolean][] = [
    ['devices', 'Devices', !guest],
    ['lockers', 'Lockers', state.lockers],
    ['ai', 'AI', !!state.ai],
    ['routes', 'Routes', admin],
    ['users', 'Users', admin],
    ['settings', 'Settings', admin],
  ];
  const active = tabs.find(([t, , show]) => t === tab && show)?.[0] ?? tabs.find(([, , show]) => show)?.[0] ?? 'devices';
  return (
    <>
      <header className="bar">
        <h1>Waystation</h1>
        <nav aria-label="Pages">
          {tabs.filter(([, , show]) => show).map(([t, label]) => (
            <a key={t} href={`#/${t}`} aria-current={active === t ? 'page' : undefined}
              onClick={(e) => { e.preventDefault(); go(t); }}>{label}</a>
          ))}
        </nav>
        <span className="who">{preview ? 'Guest mode' : guest ? 'Demo guest' : user.username}{admin && !preview ? ' (admin)' : ''}</span>
        <button className="ghost" disabled={logout.isPending} onClick={() => logout.mutate()}>{preview ? 'Exit guest mode' : 'Sign out'}</button>
        {logout.isError && !(logout.error instanceof ApiError && logout.error.status === 401) &&
          <span className="error small" role="alert">Could not sign out: {logout.error.message}</span>}
      </header>
      <main>
        {preview && (
          <p className="warn" role="status">
            Guest mode: you are looking at sample data. Buttons that change anything are switched off.
          </p>
        )}
        {guest && (
          <p className="warn" role="status">
            You are in the demo. Files here are limited in size and are deleted after a couple of hours.
          </p>
        )}
        {active === 'devices' && <DevicesPage state={state} />}
        {active === 'lockers' && <LockersPage guest={guest} />}
        {active === 'ai' && <AIPage />}
        {active === 'routes' && <RoutesPage />}
        {active === 'users' && <UsersPage />}
        {active === 'settings' && <SettingsPage state={state} />}
      </main>
    </>
  );
}
