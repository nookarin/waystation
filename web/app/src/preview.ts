// "Guest mode": a look-around of the dashboard that runs entirely in the browser.
// It shows made-up sample data and never talks to the Station, so it creates no
// session and cannot reach any real feature. Every action is switched off.
//
// api.ts routes calls here while the preview is on. Nothing here may call fetch.

import type { AIKey, AIProvider, AIStatus, Device, Listing, State, User } from './api';

export const PREVIEW_REFUSAL = 'Guest mode is view-only. Sign in to use this.';

export type PreviewResult = { ok: true; data: unknown } | { ok: false; status: number; message: string };

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
const ahead = (ms: number) => new Date(Date.now() + ms).toISOString();
const MIN = 60_000, HOUR = 3_600_000, DAY = 86_400_000;

const me: User = { id: 'preview-me', username: 'guest', role: 'admin', disabled: false, created_at: ago(30 * DAY) };

export const previewState: State = {
  setup_required: false,
  registration_mode: 'invite-only',
  user: me,
  csrf: '',
  whistle: { available: true },
  lockers: true,
  ai: true,
  key_expiry: true,
  preview: true,
};

const users: User[] = [
  me,
  { id: 'preview-u2', username: 'sam', role: 'user', disabled: false, created_at: ago(12 * DAY) },
  { id: 'preview-u3', username: 'alex', role: 'user', disabled: true, created_at: ago(40 * DAY) },
];

const devices: Device[] = [
  { id: 'd1', name: 'Laptop', owner: 'guest', mesh_ip: '10.44.0.2', online: true, connection: 'direct', last_seen: ago(MIN), created_at: ago(30 * DAY), key_expires_at: ahead(200 * DAY) },
  { id: 'd2', name: 'Gaming PC', owner: 'guest', mesh_ip: '10.44.0.3', mac: 'aa:bb:cc:dd:ee:ff', online: false, connection: 'offline', last_seen: ago(5 * HOUR), created_at: ago(20 * DAY), key_expires_at: ahead(9 * DAY) },
  { id: 'd3', name: 'Phone', owner: 'guest', mesh_ip: '10.44.0.4', online: true, connection: 'relayed', last_seen: ago(2 * MIN), created_at: ago(8 * DAY), key_expires_at: null },
];

const providers: AIProvider[] = [
  { id: 'p1', name: 'Gaming PC', url: 'http://192.168.1.50:11434', mac: 'aa:bb:cc:dd:ee:ff', created_at: ago(10 * DAY) },
];
const aiStatus: AIStatus = { online: true, models: ['llama3.2:3b', 'qwen2.5:7b'] };
const aiKeys: AIKey[] = [
  { id: 'k1', name: 'notes app', provider_id: 'p1', prefix: 'wsk_a1b2c3', created_at: ago(6 * DAY), last_used_at: ago(2 * HOUR), expires_at: ahead(24 * DAY) },
];

function listing(path: string): Listing {
  const file = (name: string, size: number, age: number) =>
    ({ name, path: (path === '/' ? '' : path) + '/' + name, is_dir: false, size, mod_time: ago(age) });
  const dir = (name: string, age: number) =>
    ({ name, path: (path === '/' ? '' : path) + '/' + name, is_dir: true, size: 0, mod_time: ago(age) });
  const entries = path === '/'
    ? [dir('Documents', 3 * DAY), dir('Photos', 9 * DAY), file('shopping-list.txt', 412, HOUR), file('trip-plan.pdf', 2_400_000, DAY)]
    : [file('example.txt', 1_200, 2 * DAY), file('report.pdf', 860_000, 5 * DAY)];
  return { path, entries, usage: { bytes: 3_262_000, files: 8, folders: 2, scanned_at: ago(5 * MIN) } };
}

/** Answers a read-only call with sample data. Any other call is refused. */
export function previewApi(method: string, path: string): PreviewResult {
  if (method !== 'GET') return { ok: false, status: 403, message: PREVIEW_REFUSAL };
  const [route, query = ''] = path.split('?');
  const ok = (data: unknown): PreviewResult => ({ ok: true, data });
  if (route === 'state') return ok(previewState);
  if (route === 'devices') return ok(devices);
  if (route === 'users') return ok(users);
  if (route === 'lockers/files') return ok(listing(new URLSearchParams(query).get('path') || '/'));
  if (route === 'ai/providers') return ok(providers);
  if (/^ai\/providers\/[^/]+\/status$/.test(route)) return ok(aiStatus);
  if (route === 'ai/keys') return ok(aiKeys);
  return { ok: false, status: 404, message: 'Not available in guest mode.' };
}

/** A made-up chat reply, so the AI page can be seen working. It makes no request. */
export const PREVIEW_CHAT_REPLY =
  'This is a sample reply from guest mode. Sign in and add your Ollama server to chat with a real model.';
