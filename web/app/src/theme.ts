// Appearance settings: colour mode, accent colour and page wallpaper.
//
// Everything here is per browser (localStorage), not per account, so it also works on the
// sign-in page and in guest mode. Custom wallpaper images live in IndexedDB (see wallpapers.ts);
// only a reference to them is kept in these settings.

export type Mode = 'system' | 'light' | 'dark';

export type WallpaperChoice =
  | { kind: 'none' }
  | { kind: 'builtin'; id: string }
  | { kind: 'custom'; id: string };

export interface Appearance {
  mode: Mode;
  /** "#rrggbb", or null for the built-in blue. */
  accent: string | null;
  wallpaper: WallpaperChoice;
  /** How strongly the page colour is laid over the wallpaper, 0-90 (%). */
  fade: number;
  /** Wallpaper blur in px, 0-20. */
  blur: number;
}

export const DEFAULTS: Appearance = { mode: 'system', accent: null, wallpaper: { kind: 'none' }, fade: 35, blur: 0 };

/** Wallpapers shipped in public/wallpapers (full size) and public/wallpapers/thumbs. */
export const BUILTIN_WALLPAPERS: readonly { id: string; name: string }[] = [
  { id: 'wp01', name: 'Misty lake' },
  { id: 'wp02', name: 'Ember flats' },
  { id: 'wp03', name: 'Violet dusk' },
  { id: 'wp04', name: 'Harbor town' },
  { id: 'wp05', name: 'City from above' },
  { id: 'wp06', name: 'Pink fog' },
  { id: 'wp07', name: 'Lakeside jetty' },
  { id: 'wp08', name: 'Skyline at night' },
  { id: 'wp09', name: 'Blue dunes' },
  { id: 'wp10', name: 'Silk' },
  { id: 'wp11', name: 'Red streaks' },
  { id: 'wp12', name: 'Violet streaks' },
  { id: 'wp13', name: 'Ribbon' },
  { id: 'wp14', name: 'Fjord sunset' },
  { id: 'wp15', name: 'Neon skyline' },
];

export const ACCENT_PRESETS: readonly { name: string; value: string }[] = [
  { name: 'Blue', value: '#2f6fe4' },
  { name: 'Violet', value: '#7c4dff' },
  { name: 'Pink', value: '#d6409f' },
  { name: 'Red', value: '#e5484d' },
  { name: 'Orange', value: '#f08a24' },
  { name: 'Green', value: '#2ea66a' },
  { name: 'Teal', value: '#12a4a4' },
];

const KEY = 'waystation.appearance.v1';
const HEX = /^#[0-9a-f]{6}$/i;
const ID = /^[a-z0-9]{1,40}$/;

const clampInt = (v: unknown, min: number, max: number, fallback: number) =>
  typeof v === 'number' && Number.isFinite(v) ? Math.min(max, Math.max(min, Math.round(v))) : fallback;

/** Turns whatever was stored (possibly stale, edited by hand or from another version) into valid settings. */
export function sanitize(raw: unknown): Appearance {
  const r = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const w = (r.wallpaper && typeof r.wallpaper === 'object' ? r.wallpaper : {}) as Record<string, unknown>;
  let wallpaper: WallpaperChoice = DEFAULTS.wallpaper;
  if (w.kind === 'builtin' && typeof w.id === 'string' && BUILTIN_WALLPAPERS.some((b) => b.id === w.id)) {
    wallpaper = { kind: 'builtin', id: w.id };
  } else if (w.kind === 'custom' && typeof w.id === 'string' && ID.test(w.id)) {
    wallpaper = { kind: 'custom', id: w.id };
  }
  return {
    mode: r.mode === 'light' || r.mode === 'dark' ? r.mode : 'system',
    accent: typeof r.accent === 'string' && HEX.test(r.accent) ? r.accent.toLowerCase() : null,
    wallpaper,
    fade: clampInt(r.fade, 0, 90, DEFAULTS.fade),
    blur: clampInt(r.blur, 0, 20, DEFAULTS.blur),
  };
}

export function load(): Appearance {
  try {
    const s = window.localStorage.getItem(KEY);
    return sanitize(s ? JSON.parse(s) : null);
  } catch {
    return DEFAULTS;
  }
}

export function save(a: Appearance): void {
  try {
    window.localStorage.setItem(KEY, JSON.stringify(a));
  } catch {
    /* storage full or blocked: the settings still apply until the page is closed */
  }
}

/** Subscribes to changes made in another tab. Returns the unsubscribe function. */
export function onExternalChange(cb: (a: Appearance) => void): () => void {
  const h = (e: StorageEvent) => { if (e.key === KEY || e.key === null) cb(load()); };
  window.addEventListener('storage', h);
  return () => window.removeEventListener('storage', h);
}

function channel(v: number): number {
  const c = v / 255;
  return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
}

function luminance(hex: string): number {
  const n = parseInt(hex.slice(1), 16);
  return 0.2126 * channel((n >> 16) & 255) + 0.7152 * channel((n >> 8) & 255) + 0.0722 * channel(n & 255);
}

/** The text colour (white or near black) that reads best on top of the given background. */
export function readableOn(hex: string): string {
  const l = luminance(hex);
  const white = 1.05 / (l + 0.05);
  const black = (l + 0.05) / 0.06;
  return white >= black ? '#ffffff' : '#10131a';
}

/** Scales (w, h) down so the longest side is at most max; never scales up. */
export function fitWithin(w: number, h: number, max: number): { w: number; h: number } {
  const k = Math.min(1, max / Math.max(w, h));
  return { w: Math.max(1, Math.round(w * k)), h: Math.max(1, Math.round(h * k)) };
}

const base = () => import.meta.env.BASE_URL;
export const builtinUrl = (id: string) => `${base()}wallpapers/${id}.jpg`;
export const builtinThumb = (id: string) => `${base()}wallpapers/thumbs/${id}.jpg`;

/** Writes the settings onto <html>; the stylesheet does the rest. */
export function apply(a: Appearance): void {
  const root = document.documentElement;
  if (a.mode === 'system') root.removeAttribute('data-theme');
  else root.setAttribute('data-theme', a.mode);
  if (a.wallpaper.kind === 'none') root.removeAttribute('data-wallpaper');
  else root.setAttribute('data-wallpaper', '');
  if (a.accent) {
    root.style.setProperty('--accent', a.accent);
    root.style.setProperty('--accent-text', readableOn(a.accent));
  } else {
    root.style.removeProperty('--accent');
    root.style.removeProperty('--accent-text');
  }
  root.style.setProperty('--wp-fade', String(a.fade));
  root.style.setProperty('--wp-blur', `${a.blur}px`);
}
