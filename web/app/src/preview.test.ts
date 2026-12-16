import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, ApiError, setPreview } from './api';
import { PREVIEW_REFUSAL, previewApi } from './preview';

afterEach(() => { setPreview(false); vi.unstubAllGlobals(); });

describe('guest mode', () => {
  it('answers reads with sample data and never calls fetch', async () => {
    const fetchSpy = vi.fn(() => { throw new Error('guest mode must not call fetch'); });
    vi.stubGlobal('fetch', fetchSpy);
    setPreview(true);
    const state = await api<{ preview: boolean; user: { username: string } }>('GET', 'state');
    expect(state.preview).toBe(true);
    expect(state.user.username).toBe('guest');
    for (const p of ['devices', 'devices?all=1', 'users', 'lockers/files?path=%2F', 'ai/providers', 'ai/providers/p1/status', 'ai/keys']) {
      await expect(api('GET', p)).resolves.toBeDefined();
    }
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it('refuses every change, whatever the method or path, without calling fetch', async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal('fetch', fetchSpy);
    setPreview(true);
    const paths = ['login', 'setup', 'register', 'demo', 'tickets', 'invites', 'devices/d1', 'devices/d1/wake',
      'users/u1/password', 'settings/registration', 'lockers/move', 'ai/keys', 'ai/providers/p1/wake', 'ai/providers'];
    for (const method of ['POST', 'PUT', 'PATCH', 'DELETE']) {
      for (const p of paths) {
        const err = await api(method, p, {}).catch((e: unknown) => e);
        expect(err, `${method} ${p}`).toBeInstanceOf(ApiError);
        expect((err as ApiError).status).toBe(403);
        expect((err as ApiError).message).toBe(PREVIEW_REFUSAL);
      }
    }
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it('has no real data: unknown reads are refused', () => {
    expect(previewApi('GET', 'something/else')).toMatchObject({ ok: false, status: 404 });
  });

  it('signing out leaves guest mode and goes back to the real API', async () => {
    setPreview(true);
    await api('POST', 'logout');
    const fetchSpy = vi.fn(async () => new Response(JSON.stringify({ ok: 1 }), { status: 200 }));
    vi.stubGlobal('fetch', fetchSpy);
    await api('GET', 'state');
    expect(fetchSpy).toHaveBeenCalledTimes(1);
  });
});
