// Custom wallpapers added by the user, kept in this browser's IndexedDB.
//
// Images are downscaled before they are stored and are kept as data: URLs, because the Station's
// Content-Security-Policy allows images from 'self' and data: only (no blob:). Nothing is uploaded.
import { fitWithin } from './theme';

export interface CustomWallpaper {
  id: string;
  name: string;
  /** Small data: URL for the picker. */
  thumb: string;
}

export const MAX_CUSTOM = 12;
export const MAX_FILE_BYTES = 40 * 1024 * 1024;
const FULL_SIDE = 2560;
const THUMB = { w: 320, h: 180 };

const DB = 'waystation-appearance';
const META = 'meta';
const IMAGES = 'images';

function open(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    if (typeof indexedDB === 'undefined') return reject(new Error('This browser cannot store wallpapers (IndexedDB is unavailable).'));
    const req = indexedDB.open(DB, 1);
    req.onupgradeneeded = () => {
      const db = req.result;
      db.createObjectStore(META, { keyPath: 'id' });
      db.createObjectStore(IMAGES);
    };
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(new Error('Could not open the wallpaper storage in this browser.'));
    req.onblocked = () => reject(new Error('The wallpaper storage is busy. Close other Waystation tabs and try again.'));
  });
}

function done<T>(tx: IDBTransaction, value: () => T): Promise<T> {
  return new Promise((resolve, reject) => {
    tx.oncomplete = () => resolve(value());
    tx.onabort = tx.onerror = () => reject(tx.error ?? new Error('The browser refused to store the wallpaper (storage may be full).'));
  });
}

function request<T>(r: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
}

export async function listCustom(): Promise<CustomWallpaper[]> {
  const db = await open();
  try {
    const rows = await request(db.transaction(META).objectStore(META).getAll() as IDBRequest<(CustomWallpaper & { added: number })[]>);
    return rows.sort((a, b) => a.added - b.added).map(({ id, name, thumb }) => ({ id, name, thumb }));
  } finally {
    db.close();
  }
}

export async function getCustomImage(id: string): Promise<string | null> {
  const db = await open();
  try {
    return (await request(db.transaction(IMAGES).objectStore(IMAGES).get(id) as IDBRequest<string | undefined>)) ?? null;
  } finally {
    db.close();
  }
}

export async function removeCustom(id: string): Promise<void> {
  const db = await open();
  try {
    const tx = db.transaction([META, IMAGES], 'readwrite');
    tx.objectStore(META).delete(id);
    tx.objectStore(IMAGES).delete(id);
    await done(tx, () => undefined);
  } finally {
    db.close();
  }
}

// crypto.randomUUID needs a secure context, and the Station is often opened over plain http on the LAN.
const newId = () => Date.now().toString(36) + Math.random().toString(36).slice(2, 8);

function draw(bmp: ImageBitmap, w: number, h: number, cover: boolean): string {
  const c = document.createElement('canvas');
  c.width = w;
  c.height = h;
  const ctx = c.getContext('2d');
  if (!ctx) throw new Error('Could not process the image in this browser.');
  ctx.fillStyle = '#111111'; // transparent PNGs would otherwise turn black anyway; make it deliberate
  ctx.fillRect(0, 0, w, h);
  ctx.imageSmoothingQuality = 'high';
  if (cover) {
    const k = Math.max(w / bmp.width, h / bmp.height);
    const dw = bmp.width * k;
    const dh = bmp.height * k;
    ctx.drawImage(bmp, (w - dw) / 2, (h - dh) / 2, dw, dh);
  } else {
    ctx.drawImage(bmp, 0, 0, w, h);
  }
  return c.toDataURL('image/jpeg', cover ? 0.75 : 0.85);
}

/** Validates, downscales and stores an image file. Returns the new wallpaper. */
export async function addCustom(file: File): Promise<CustomWallpaper> {
  if (!file.type.startsWith('image/')) throw new Error(`${file.name} is not an image.`);
  if (file.size > MAX_FILE_BYTES) throw new Error(`${file.name} is larger than ${MAX_FILE_BYTES / 1024 / 1024} MB.`);
  if ((await listCustom()).length >= MAX_CUSTOM) throw new Error(`You can keep up to ${MAX_CUSTOM} of your own wallpapers. Remove one first.`);

  let bmp: ImageBitmap;
  try {
    bmp = await createImageBitmap(file);
  } catch {
    throw new Error(`${file.name} could not be read as an image. Try a JPEG, PNG or WebP file.`);
  }
  let data: string;
  let thumb: string;
  try {
    const full = fitWithin(bmp.width, bmp.height, FULL_SIDE);
    data = draw(bmp, full.w, full.h, false);
    thumb = draw(bmp, THUMB.w, THUMB.h, true);
  } finally {
    bmp.close();
  }

  const item: CustomWallpaper = { id: newId(), name: file.name.replace(/\.[^.]+$/, '').slice(0, 60) || 'My wallpaper', thumb };
  const db = await open();
  try {
    const tx = db.transaction([META, IMAGES], 'readwrite');
    tx.objectStore(META).put({ ...item, added: Date.now() });
    tx.objectStore(IMAGES).put(data, item.id);
    await done(tx, () => undefined);
  } finally {
    db.close();
  }
  return item;
}
