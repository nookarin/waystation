import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, setCsrf, type State } from './api';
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
  const logout = useMutation({
    mutationFn: () => api('POST', 'logout'),
    onSuccess: () => { setCsrf(undefined); qc.clear(); void qc.invalidateQueries({ queryKey: ['state'] }); },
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
        <span className="who">{guest ? 'Demo guest' : user.username}{admin ? ' (admin)' : ''}</span>
        <button className="ghost" onClick={() => logout.mutate()}>Sign out</button>
      </header>
      <main>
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
