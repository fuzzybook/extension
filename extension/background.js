// Service worker: avvia la selezione, cattura e ritaglia lo screenshot, salva le catture.

importScripts('markdown.js', 'zip.js', 'videodb.js');

const STORAGE_KEY = 'captures';

// mode: 'area' (trascina un rettangolo) oppure 'element' (clic su un elemento)
async function startSelection(tabId, mode = 'area') {
  await chrome.scripting.executeScript({ target: { tabId }, files: ['content.js'] });
  await chrome.tabs.sendMessage(tabId, { type: 'AC_START', mode });
}

const COMMAND_MODES = { 'start-selection': 'area', 'start-element': 'element' };

chrome.commands.onCommand.addListener(async (command, tab) => {
  const t = tab || (await chrome.tabs.query({ active: true, currentWindow: true }))[0];
  if (!t?.id) return;
  if (command === 'toggle-recording') {
    const { recording } = await chrome.storage.session.get('recording');
    const p = recording ? stopRecording('scorciatoia') : startRecording(t.id);
    p.then((r) => { if (!r?.ok) console.warn('Area Capture:', r?.error); });
    return;
  }
  const mode = COMMAND_MODES[command];
  if (mode) startSelection(t.id, mode).catch((e) => console.warn('Area Capture:', e));
});

// ---------- Registrazione video ----------
// Il documento offscreen registra e tiene il log; qui si coordina avvio/stop e il content script.

async function ensureOffscreen() {
  const ctx = await chrome.runtime.getContexts({ contextTypes: ['OFFSCREEN_DOCUMENT'] });
  if (ctx.length) return;
  await chrome.offscreen.createDocument({
    url: 'offscreen.html',
    reasons: ['USER_MEDIA'],
    justification: 'Registrazione video della scheda richiesta dall\'utente'
  });
}

async function closeOffscreen() {
  const ctx = await chrome.runtime.getContexts({ contextTypes: ['OFFSCREEN_DOCUMENT'] });
  if (ctx.length) await chrome.offscreen.closeDocument().catch(() => {});
}

function setRecBadge(on) {
  if (on) {
    chrome.action.setBadgeBackgroundColor({ color: '#dc2626' });
    chrome.action.setBadgeText({ text: 'REC' });
  } else refreshBadge();
}

async function startRecording(tabId, streamId) {
  const { recording } = await chrome.storage.session.get('recording');
  if (recording) return { ok: false, error: 'c\'è già una registrazione in corso' };
  // L'id dello stream si può chiedere solo dopo un gesto dell'utente (popup o scorciatoia)
  if (!streamId) streamId = await chrome.tabCapture.getMediaStreamId({ targetTabId: tabId });
  await chrome.scripting.executeScript({ target: { tabId }, files: ['content.js'] });
  await ensureOffscreen();
  const { imageFormat = 'png' } = await chrome.storage.local.get('imageFormat');
  const tab = await chrome.tabs.get(tabId);
  const res = await chrome.runtime.sendMessage({
    target: 'offscreen', type: 'REC_START', streamId, format: imageFormat, width: tab.width, height: tab.height
  });
  if (!res?.ok) { await closeOffscreen(); return res || { ok: false, error: 'avvio non riuscito' }; }
  await chrome.storage.session.set({ recording: { tabId, startedAt: res.startedAt } });
  setRecBadge(true);
  await chrome.tabs.sendMessage(tabId, { type: 'AC_START', mode: 'record', startedAt: res.startedAt }).catch(() => {});
  return { ok: true };
}

async function stopRecording(reason) {
  const { recording } = await chrome.storage.session.get('recording');
  if (!recording) return { ok: false, error: 'nessuna registrazione in corso' };
  await chrome.storage.session.remove('recording');
  const res = await chrome.runtime.sendMessage({ target: 'offscreen', type: 'REC_STOP' }).catch((e) => ({ ok: false, error: String(e) }));
  await closeOffscreen();
  setRecBadge(false);
  if (!res?.ok) return res;
  const result = { video: res.video, frames: res.frames, events: res.events, reason };
  // Finestra del commento nella pagina; se la pagina non è raggiungibile salviamo senza commento
  const tabId = recording.tabId;
  let shown = false;
  try {
    await chrome.scripting.executeScript({ target: { tabId }, files: ['content.js'] });
    const r = await chrome.tabs.sendMessage(tabId, { type: 'AC_REC_DONE', result });
    shown = !!r?.ok;
  } catch { /* scheda chiusa o pagina non accessibile */ }
  if (!shown) await saveCapture(videoCaptureWithoutComment(result));
  return { ok: true, shown };
}

function videoCaptureWithoutComment(result) {
  const nav = [...result.events].reverse().find((e) => e.url);
  const first = result.frames[0];
  return {
    createdAt: new Date().toISOString(),
    kind: 'Bug',
    comment: '',
    captureMode: 'video',
    page: { url: nav?.url || '', title: nav?.title || '', viewport: { width: 0, height: 0 }, scroll: { x: 0, y: 0 }, devicePixelRatio: 1, userAgent: navigator.userAgent },
    selection: { viewport: { x: 0, y: 0, width: 0, height: 0 }, document: { x: 0, y: 0, width: 0, height: 0 } },
    element: null,
    image: first ? { dataUrl: first.dataUrl, mime: first.mime, ext: first.ext, width: first.width, height: first.height } : null,
    video: result.video,
    frames: result.frames,
    events: result.events
  };
}

async function saveCapture(capture) {
  const list = await getCaptures();
  list.push({ id: crypto.randomUUID(), ...capture });
  await chrome.storage.local.set({ [STORAGE_KEY]: list });
  return list.length;
}

// Navigazione durante la registrazione: reinietta il content script per continuare il log
chrome.tabs.onUpdated.addListener(async (tabId, info) => {
  if (info.status !== 'complete') return;
  const { recording } = await chrome.storage.session.get('recording');
  if (!recording || recording.tabId !== tabId) return;
  try {
    await chrome.scripting.executeScript({ target: { tabId }, files: ['content.js'] });
    await chrome.tabs.sendMessage(tabId, { type: 'AC_START', mode: 'record', startedAt: recording.startedAt, resumed: true });
  } catch {
    // Pagina non accessibile (es. altro dominio senza permesso): il video continua, il log no
  }
});

chrome.tabs.onRemoved.addListener(async (tabId) => {
  const { recording } = await chrome.storage.session.get('recording');
  if (recording?.tabId === tabId) stopRecording('scheda chiusa');
});

function arrayBufferToBase64(buf) {
  const bytes = new Uint8Array(buf);
  let bin = '';
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode.apply(null, bytes.subarray(i, i + chunk));
  }
  return btoa(bin);
}

// rect in pixel CSS rispetto al viewport; dpr = devicePixelRatio della pagina
async function captureAndCrop(windowId, rect, dpr, viewportWidth) {
  const full = await chrome.tabs.captureVisibleTab(windowId, { format: 'png' });
  const blob = await (await fetch(full)).blob();
  const bmp = await createImageBitmap(blob);
  // La scala reale (zoom, schermi HiDPI) si ricava dal rapporto immagine/viewport
  const scale = viewportWidth ? bmp.width / viewportWidth : dpr || 1;
  const sx = Math.max(0, Math.round(rect.x * scale));
  const sy = Math.max(0, Math.round(rect.y * scale));
  const sw = Math.min(bmp.width - sx, Math.round(rect.width * scale));
  const sh = Math.min(bmp.height - sy, Math.round(rect.height * scale));
  // Canvas grande quanto la selezione: copiamo solo quella porzione dello screenshot
  // Limite 1568 px sul lato lungo: oltre, i modelli ridimensionano comunque e si sprecano token
  const MAX_SIDE = 1568;
  const k = Math.min(1, MAX_SIDE / Math.max(sw, sh));
  const canvas = new OffscreenCanvas(Math.max(1, Math.round(sw * k)), Math.max(1, Math.round(sh * k)));
  const ctx = canvas.getContext('2d');
  ctx.imageSmoothingQuality = 'high';
  const { imageFormat = 'png' } = await chrome.storage.local.get('imageFormat');
  const jpg = imageFormat === 'jpg';
  if (jpg) { ctx.fillStyle = '#fff'; ctx.fillRect(0, 0, canvas.width, canvas.height); }
  ctx.drawImage(bmp, sx, sy, sw, sh, 0, 0, canvas.width, canvas.height);
  const mime = jpg ? 'image/jpeg' : 'image/png';
  const out = await canvas.convertToBlob(jpg ? { type: mime, quality: 0.9 } : { type: mime });
  return {
    dataUrl: `data:${mime};base64,` + arrayBufferToBase64(await out.arrayBuffer()),
    mime,
    ext: jpg ? 'jpg' : 'png',
    width: canvas.width,
    height: canvas.height
  };
}

async function getCaptures() {
  const r = await chrome.storage.local.get(STORAGE_KEY);
  return r[STORAGE_KEY] || [];
}

chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  if (msg?.target === 'offscreen') return false; // messaggi per il registratore
  (async () => {
    switch (msg.type) {
      case 'AC_START_FROM_POPUP':
        await startSelection(msg.tabId, msg.mode);
        return { ok: true };
      case 'AC_CAPTURE': {
        const img = await captureAndCrop(sender.tab.windowId, msg.rect, msg.dpr, msg.viewportWidth);
        return { ok: true, ...img };
      }
      case 'AC_SAVE': {
        const count = await saveCapture(msg.capture);
        return { ok: true, count };
      }
      case 'AC_REC_START':
        return await startRecording(msg.tabId, msg.streamId);
      case 'AC_REC_STOP':
        return await stopRecording(msg.reason || 'stop');
      case 'AC_REC_STATE': {
        const { recording } = await chrome.storage.session.get('recording');
        return { ok: true, recording: recording || null };
      }
      case 'AC_VIDEO_DELETE':
        if (msg.videoId) await acVideoDelete(msg.videoId).catch(() => {});
        return { ok: true };
      case 'AC_EXPORT':
        return await exportReport(msg.mode, msg.note);
      case 'AC_ACTIVATE':
        return await activate(msg.base, msg.code);
      case 'AC_PING':
        return await serverFetch('/api/ping', { method: 'GET' });
      case 'AC_SEND':
        return await sendToServer(msg.note, msg.clear);
      default:
        return { ok: false, error: 'messaggio sconosciuto' };
    }
  })()
    .then(sendResponse)
    .catch((e) => sendResponse({ ok: false, error: String(e?.message || e) }));
  return true;
});

function textToDataUrl(text, mime) {
  return `data:${mime};base64,` + arrayBufferToBase64(new TextEncoder().encode(text).buffer);
}

function dataUrlToBytes(dataUrl) {
  const bin = atob(dataUrl.split(',')[1]);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return bytes;
}

// mode: 'zip' (predefinito: .md + img/ in un unico .zip) oppure 'embed' (un .md con immagini base64)
async function exportReport(mode, note) {
  const captures = await getCaptures();
  if (!captures.length) return { ok: false, error: 'nessuna cattura' };
  const name = `segnalazioni_${acStamp()}`;
  const imageName = (i) => `img/cattura-${String(i + 1).padStart(2, '0')}.${captures[i].image.ext || 'png'}`;
  const embed = mode === 'embed';
  const md = buildMarkdown(captures, { embed, note, imageName });
  if (embed) {
    await chrome.downloads.download({
      url: textToDataUrl(md, 'text/markdown;charset=utf-8'),
      filename: `area-capture/${name}.md`,
      conflictAction: 'uniquify',
      saveAs: false
    });
    return { ok: true, file: `area-capture/${name}.md` };
  }
  const files = [{ name: 'segnalazioni.md', data: new TextEncoder().encode(md) }];
  for (let i = 0; i < captures.length; i++) {
    const c = captures[i];
    if (c.captureMode === 'video') {
      (c.frames || []).forEach((f, k) => files.push({ name: acFrameName(i, k, f), data: dataUrlToBytes(f.dataUrl) }));
      const blob = c.video?.id ? await acVideoGet(c.video.id).catch(() => null) : null;
      if (blob) files.push({ name: acVideoName(i), data: new Uint8Array(await blob.arrayBuffer()) });
    } else {
      files.push({ name: imageName(i), data: dataUrlToBytes(c.image.dataUrl) });
    }
  }
  const zip = acMakeZip(files);
  await chrome.downloads.download({
    url: 'data:application/zip;base64,' + arrayBufferToBase64(zip.buffer),
    filename: `area-capture/${name}.zip`,
    conflictAction: 'uniquify',
    saveAs: false
  });
  return { ok: true, file: `area-capture/${name}.zip` };
}

// ---------- Invio al server Area Capture (Claude Code via Tailscale) ----------

async function serverFetch(pathname, init = {}) {
  const { serverUrl, serverToken } = await chrome.storage.local.get(['serverUrl', 'serverToken']);
  if (!serverUrl || !serverToken) return { ok: false, error: 'server non configurato' };
  let res;
  try {
    res = await fetch(serverUrl.replace(/\/+$/, '') + pathname, {
      ...init,
      headers: { ...(init.headers || {}), Authorization: `Bearer ${serverToken}` },
      signal: AbortSignal.timeout(init.timeout || 15000)
    });
  } catch (e) {
    const why = e?.name === 'TimeoutError' ? 'tempo scaduto' : 'server non raggiungibile';
    return { ok: false, error: `${why} (${serverUrl}). Il server è avviato e Tailscale è connesso?` };
  }
  let body = {};
  try { body = await res.json(); } catch { /* risposta non JSON */ }
  if (res.status === 401) {
    return {
      ok: false, auth: true,
      error: 'accesso non valido: il token è scaduto, revocato o sbagliato. Chiedi all\'amministratore un nuovo link di attivazione.'
    };
  }
  if (res.status === 403) return { ok: false, auth: true, error: body.error || 'accesso negato per il tuo ruolo' };
  if (!res.ok) return { ok: false, error: body.error || `HTTP ${res.status}` };
  return { ok: true, ...body };
}

// Scambia il codice del link di attivazione con il token personale (POST <server>/activate)
async function activate(base, code) {
  let res;
  try {
    res = await fetch(base.replace(/\/+$/, '') + '/activate', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code }),
      signal: AbortSignal.timeout(15000)
    });
  } catch (e) {
    const why = e?.name === 'TimeoutError' ? 'tempo scaduto' : 'server non raggiungibile';
    return { ok: false, error: `${why} (${base}). Il server è avviato e Tailscale è connesso?` };
  }
  let body = {};
  try { body = await res.json(); } catch { /* risposta non JSON */ }
  if (res.status === 400) return { ok: false, error: 'Link non valido, già usato o scaduto (vale una volta sola, per 24 ore). Chiedi un nuovo link all\'amministratore.' };
  if (res.status === 429) return { ok: false, error: 'Troppi tentativi falliti: riprova tra 15 minuti.' };
  if (!res.ok || !body.token) return { ok: false, error: body.error || `HTTP ${res.status}` };
  await chrome.storage.local.set({
    serverUrl: base.replace(/\/+$/, ''),
    serverToken: body.token,
    serverUser: { username: body.username, role: body.role, expiresAt: body.expiresAt }
  });
  return { ok: true, username: body.username, role: body.role, expiresAt: body.expiresAt };
}

async function sendToServer(note, clear) {
  const captures = await getCaptures();
  if (!captures.length) return { ok: false, error: 'nessuna cattura' };
  // L'autore lo ricava il server dal token personale
  const payload = {
    note: note || '',
    captures: await Promise.all(captures.map(async ({ id, ...c }) => {
      if (c.captureMode !== 'video' || !c.video?.id) return c;
      const blob = await acVideoGet(c.video.id).catch(() => null);
      if (!blob) return c;
      const dataUrl = `data:${blob.type || 'video/webm'};base64,` + arrayBufferToBase64(await blob.arrayBuffer());
      return { ...c, video: { ...c.video, dataUrl } };
    }))
  };
  const res = await serverFetch('/api/reports', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
    timeout: 180000
  });
  if (res.ok && clear) {
    // Rimuove solo le catture inviate (non quelle aggiunte nel frattempo)
    const sent = new Set(captures.map((c) => c.id));
    const now = await getCaptures();
    await chrome.storage.local.set({ [STORAGE_KEY]: now.filter((c) => !sent.has(c.id)) });
    for (const c of captures) if (c.video?.id) await acVideoDelete(c.video.id).catch(() => {});
  }
  return res;
}

async function refreshBadge() {
  const { recording } = await chrome.storage.session.get('recording');
  if (recording) return setRecBadge(true);
  const n = (await getCaptures()).length;
  chrome.action.setBadgeBackgroundColor({ color: '#2563eb' });
  chrome.action.setBadgeText({ text: n ? String(n) : '' });
}
chrome.runtime.onStartup.addListener(refreshBadge);
chrome.runtime.onInstalled.addListener(refreshBadge);
chrome.storage.onChanged.addListener((c) => { if (c[STORAGE_KEY]) refreshBadge(); });
