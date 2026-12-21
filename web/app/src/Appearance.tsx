import { useEffect, useRef, useState, type ChangeEvent } from 'react';
import {
  ACCENT_PRESETS, BUILTIN_WALLPAPERS, DEFAULTS, apply, builtinThumb, builtinUrl, load, onExternalChange, save,
  type Appearance as Settings, type Mode, type WallpaperChoice,
} from './theme';
import { MAX_CUSTOM, addCustom, getCustomImage, listCustom, removeCustom, type CustomWallpaper } from './wallpapers';

const MODES: [Mode, string][] = [['system', 'System'], ['light', 'Light'], ['dark', 'Dark']];

const same = (a: WallpaperChoice, b: WallpaperChoice) =>
  a.kind === b.kind && (a.kind === 'none' || (b.kind !== 'none' && a.id === b.id));

/**
 * Floating button in the bottom-right corner that opens the appearance panel, plus the wallpaper
 * layer itself. Mounted once at the top of the app so it is available on every page, signed in or not.
 */
export function Appearance() {
  const [s, setS] = useState<Settings>(load);
  const [open, setOpen] = useState(false);
  const [custom, setCustom] = useState<CustomWallpaper[]>([]);
  const [customImage, setCustomImage] = useState<{ id: string; data: string } | null>(null);
  const [msg, setMsg] = useState<{ text: string; error: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const panel = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const file = useRef<HTMLInputElement>(null);

  const update = (patch: Partial<Settings>) => setS((cur) => ({ ...cur, ...patch }));

  // Apply and remember every change.
  useEffect(() => { apply(s); save(s); }, [s]);
  useEffect(() => onExternalChange(setS), []);

  // The list of the user's own wallpapers (thumbnails only).
  useEffect(() => {
    let live = true;
    listCustom().then((l) => { if (live) setCustom(l); }, () => { /* storage unavailable: built-ins still work */ });
    return () => { live = false; };
  }, []);

  // The full image of the selected custom wallpaper.
  const customId = s.wallpaper.kind === 'custom' ? s.wallpaper.id : null;
  useEffect(() => {
    if (!customId) return;
    let live = true;
    getCustomImage(customId).then(
      (data) => {
        if (!live) return;
        if (data) setCustomImage({ id: customId, data });
        else setS((cur) => (cur.wallpaper.kind === 'custom' && cur.wallpaper.id === customId ? { ...cur, wallpaper: { kind: 'none' } } : cur));
      },
      () => { /* keep the page usable without the wallpaper */ },
    );
    return () => { live = false; };
  }, [customId]);

  // Close on Escape or a click outside the panel.
  useEffect(() => {
    if (!open) return;
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { setOpen(false); button.current?.focus(); }
    };
    const down = (e: PointerEvent) => {
      const t = e.target as Node;
      if (!panel.current?.contains(t) && !button.current?.contains(t)) setOpen(false);
    };
    document.addEventListener('keydown', key);
    document.addEventListener('pointerdown', down);
    return () => { document.removeEventListener('keydown', key); document.removeEventListener('pointerdown', down); };
  }, [open]);

  useEffect(() => { if (open) panel.current?.focus(); }, [open]);

  const onFiles = async (e: ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(e.target.files ?? []);
    e.target.value = ''; // allow picking the same file again
    if (files.length === 0) return;
    setBusy(true);
    setMsg(null);
    const errors: string[] = [];
    let last: CustomWallpaper | null = null;
    for (const f of files) {
      try {
        last = await addCustom(f);
      } catch (err) {
        errors.push(err instanceof Error ? err.message : String(err));
      }
    }
    try { setCustom(await listCustom()); } catch { /* ignore */ }
    if (last) update({ wallpaper: { kind: 'custom', id: last.id } });
    setBusy(false);
    setMsg(errors.length ? { text: errors.join(' '), error: true } : { text: 'Wallpaper added.', error: false });
  };

  const remove = async (w: CustomWallpaper) => {
    try {
      await removeCustom(w.id);
      setCustom((l) => l.filter((x) => x.id !== w.id));
      setS((cur) => (cur.wallpaper.kind === 'custom' && cur.wallpaper.id === w.id ? { ...cur, wallpaper: { kind: 'none' } } : cur));
      setMsg(null);
    } catch (err) {
      setMsg({ text: err instanceof Error ? err.message : String(err), error: true });
    }
  };

  const wallUrl =
    s.wallpaper.kind === 'builtin' ? builtinUrl(s.wallpaper.id)
      : s.wallpaper.kind === 'custom' && customImage?.id === s.wallpaper.id ? customImage.data
        : null;

  const accent = s.accent;
  const isPreset = ACCENT_PRESETS.some((p) => p.value === accent);

  return (
    <>
      <div className="wallpaper" aria-hidden="true" style={wallUrl ? { backgroundImage: `url("${wallUrl}")` } : undefined} />

      <button ref={button} type="button" className="fab" aria-label="Appearance" aria-expanded={open}
        aria-controls="appearance-panel" title="Colors and wallpaper" onClick={() => setOpen((o) => !o)}>
        <svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" strokeWidth="1.8"
          strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M12 3a9 9 0 1 0 0 18c1.1 0 1.8-.8 1.8-1.7 0-.5-.2-.9-.5-1.3-.3-.4-.5-.8-.5-1.3 0-1 .8-1.7 1.8-1.7H16a5 5 0 0 0 5-5c0-3.9-4-7-9-7Z" />
          <circle cx="7.5" cy="11" r="1" fill="currentColor" stroke="none" />
          <circle cx="10.5" cy="7" r="1" fill="currentColor" stroke="none" />
          <circle cx="15" cy="7.5" r="1" fill="currentColor" stroke="none" />
        </svg>
      </button>

      {open && (
        <div ref={panel} id="appearance-panel" className="appearance" role="dialog" aria-label="Appearance" tabIndex={-1}>
          <div className="row">
            <h2>Appearance</h2>
            <button type="button" className="ghost small" onClick={() => { setS(DEFAULTS); setMsg(null); }}
              disabled={JSON.stringify(s) === JSON.stringify(DEFAULTS)}>Reset</button>
          </div>

          <fieldset>
            <legend>Mode</legend>
            <div className="seg">
              {MODES.map(([m, label]) => (
                <button key={m} type="button" aria-pressed={s.mode === m} onClick={() => update({ mode: m })}>{label}</button>
              ))}
            </div>
          </fieldset>

          <fieldset>
            <legend>Accent color</legend>
            <div className="swatches">
              <button type="button" className="swatch default" aria-label="Default" title="Default" aria-pressed={accent === null}
                onClick={() => update({ accent: null })} />
              {ACCENT_PRESETS.map((p) => (
                <button key={p.value} type="button" className="swatch" aria-label={p.name} title={p.name}
                  aria-pressed={accent === p.value} style={{ background: p.value }} onClick={() => update({ accent: p.value })} />
              ))}
              <label className="swatch custom" title="Pick any color" data-active={accent !== null && !isPreset}
                style={accent !== null && !isPreset ? { background: accent } : undefined}>
                <input type="color" aria-label="Custom accent color" value={accent ?? '#2f6fe4'}
                  onChange={(e) => update({ accent: e.target.value.toLowerCase() })} />
              </label>
            </div>
          </fieldset>

          <fieldset>
            <legend>Wallpaper</legend>
            <div className="wp-grid">
              <button type="button" className="wp-tile none" aria-pressed={same(s.wallpaper, { kind: 'none' })}
                onClick={() => update({ wallpaper: { kind: 'none' } })}>None</button>
              {BUILTIN_WALLPAPERS.map((w) => (
                <button key={w.id} type="button" className="wp-tile" title={w.name} aria-label={w.name}
                  aria-pressed={same(s.wallpaper, { kind: 'builtin', id: w.id })}
                  onClick={() => update({ wallpaper: { kind: 'builtin', id: w.id } })}>
                  <img src={builtinThumb(w.id)} alt="" loading="lazy" width="160" height="90" />
                </button>
              ))}
              {custom.map((w) => (
                <div key={w.id} className="wp-wrap">
                  <button type="button" className="wp-tile" title={w.name} aria-label={`${w.name} (yours)`}
                    aria-pressed={same(s.wallpaper, { kind: 'custom', id: w.id })}
                    onClick={() => update({ wallpaper: { kind: 'custom', id: w.id } })}>
                    <img src={w.thumb} alt="" width="160" height="90" />
                  </button>
                  <button type="button" className="wp-remove" aria-label={`Remove ${w.name}`} title="Remove"
                    onClick={() => void remove(w)}>×</button>
                </div>
              ))}
            </div>
            <div className="actions wrap">
              <button type="button" className="ghost" disabled={busy || custom.length >= MAX_CUSTOM}
                onClick={() => file.current?.click()}>{busy ? 'Adding…' : 'Add your own image'}</button>
              <input ref={file} type="file" accept="image/*" multiple hidden onChange={(e) => void onFiles(e)} />
            </div>
            <p className="muted small">Your images stay in this browser. They are not uploaded to the Station.</p>
            {msg && <p className={`small ${msg.error ? 'error' : 'ok'}`} role={msg.error ? 'alert' : 'status'}>{msg.text}</p>}
          </fieldset>

          {s.wallpaper.kind !== 'none' && (
            <fieldset>
              <legend>Readability</legend>
              <label className="slider">
                <span>Fade</span>
                <input type="range" min={0} max={90} step={5} value={s.fade} onChange={(e) => update({ fade: Number(e.target.value) })} />
                <output>{s.fade}%</output>
              </label>
              <label className="slider">
                <span>Blur</span>
                <input type="range" min={0} max={20} step={1} value={s.blur} onChange={(e) => update({ blur: Number(e.target.value) })} />
                <output>{s.blur}px</output>
              </label>
            </fieldset>
          )}
        </div>
      )}
    </>
  );
}
