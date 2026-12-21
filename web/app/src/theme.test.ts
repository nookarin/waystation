import { describe, expect, it } from 'vitest';
import { BUILTIN_WALLPAPERS, DEFAULTS, fitWithin, readableOn, sanitize } from './theme';

describe('sanitize', () => {
  it('returns the defaults for junk', () => {
    for (const raw of [null, undefined, 'x', 42, [], {}]) expect(sanitize(raw)).toEqual(DEFAULTS);
  });

  it('keeps valid settings', () => {
    const a = { mode: 'dark', accent: '#AA00FF', wallpaper: { kind: 'builtin', id: 'wp03' }, fade: 60, blur: 8 };
    expect(sanitize(a)).toEqual({ ...a, accent: '#aa00ff' });
  });

  it('rejects unknown modes, bad colors and unknown built-in wallpapers', () => {
    const a = sanitize({ mode: 'neon', accent: 'url(javascript:alert(1))', wallpaper: { kind: 'builtin', id: '../../etc/passwd' } });
    expect(a.mode).toBe('system');
    expect(a.accent).toBeNull();
    expect(a.wallpaper).toEqual({ kind: 'none' });
  });

  it('only accepts plain ids for custom wallpapers', () => {
    expect(sanitize({ wallpaper: { kind: 'custom', id: 'k3x9a2b' } }).wallpaper).toEqual({ kind: 'custom', id: 'k3x9a2b' });
    expect(sanitize({ wallpaper: { kind: 'custom', id: 'a"); evil(' } }).wallpaper).toEqual({ kind: 'none' });
  });

  it('clamps the sliders', () => {
    expect(sanitize({ fade: 500, blur: -3 })).toMatchObject({ fade: 90, blur: 0 });
    expect(sanitize({ fade: 'a', blur: NaN })).toMatchObject({ fade: DEFAULTS.fade, blur: DEFAULTS.blur });
  });
});

describe('readableOn', () => {
  it('uses dark text on light colors and white on dark ones', () => {
    expect(readableOn('#ffffff')).not.toBe('#ffffff');
    expect(readableOn('#f0e442')).not.toBe('#ffffff');
    expect(readableOn('#000000')).toBe('#ffffff');
    expect(readableOn('#1b5fd1')).toBe('#ffffff');
  });
});

describe('fitWithin', () => {
  it('scales down by the longest side and keeps the aspect ratio', () => {
    expect(fitWithin(5120, 2880, 2560)).toEqual({ w: 2560, h: 1440 });
    expect(fitWithin(1000, 4000, 2000)).toEqual({ w: 500, h: 2000 });
  });
  it('never scales up', () => {
    expect(fitWithin(800, 600, 2560)).toEqual({ w: 800, h: 600 });
  });
});

describe('built-in wallpapers', () => {
  it('have unique ids and names', () => {
    expect(new Set(BUILTIN_WALLPAPERS.map((w) => w.id)).size).toBe(BUILTIN_WALLPAPERS.length);
    expect(new Set(BUILTIN_WALLPAPERS.map((w) => w.name)).size).toBe(BUILTIN_WALLPAPERS.length);
  });
});
