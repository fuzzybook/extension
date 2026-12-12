const $ = (id) => document.getElementById(id);

async function load() {
  const { captures = [] } = await chrome.storage.local.get('captures');
  $('count').textContent = captures.length;
  $('empty').hidden = captures.length > 0;
  $('export').disabled = $('clear').disabled = $('send').disabled = captures.length === 0;
  const list = $('list');
  list.textContent = '';
  captures.forEach((c, i) => {
    const li = document.createElement('li');
    const img = document.createElement('img');
    if (c.image?.dataUrl) img.src = c.image.dataUrl;
    const info = document.createElement('div');
    info.className = 'info';
    const title = document.createElement('div');
    title.className = 'title';
    title.textContent = `${i + 1}. ${c.page.title || c.page.url}`;
    title.title = c.page.url;
    const comment = document.createElement('div');
    comment.className = 'comment';
    const kind = document.createElement('span');
    kind.className = 'kind';
    kind.textContent = c.captureMode === 'video' ? `🎬 ${c.kind}` : c.kind;
    comment.append(kind, document.createTextNode(c.comment || '(nessun commento)'));
    info.append(title, comment);
    const del = document.createElement('button');
    del.textContent = '✕';
    del.title = 'Elimina';
    del.addEventListener('click', async () => {
      const { captures: cur = [] } = await chrome.storage.local.get('captures');
      await chrome.storage.local.set({ captures: cur.filter((x) => x.id !== c.id) });
      if (c.video?.id) await acVideoDelete(c.video.id).catch(() => {});
      load();
    });
    li.append(img, info, del);
    list.appendChild(li);
  });
}

async function startCapture(mode) {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  if (!tab?.id) return;
  const res = await chrome.runtime.sendMessage({ type: 'AC_START_FROM_POPUP', tabId: tab.id, mode });
  if (res?.ok) window.close();
  else $('status').textContent = 'Impossibile avviare su questa pagina (es. pagine chrome:// o Chrome Web Store). ' + (res?.error || '');
}
$('select').addEventListener('click', () => startCapture('area'));

// ---------- Registrazione video ----------
async function refreshRecButton() {
  const res = await chrome.runtime.sendMessage({ type: 'AC_REC_STATE' }).catch(() => null);
  const on = !!res?.recording;
  $('record').classList.toggle('on', on);
  $('record').textContent = on ? '■ Ferma registrazione' : '● Registra video';
  return on;
}

$('record').addEventListener('click', async () => {
  $('record').disabled = true;
  if (await refreshRecButton()) {
    $('status').textContent = 'Salvataggio della registrazione…';
    const res = await chrome.runtime.sendMessage({ type: 'AC_REC_STOP', reason: 'stop' });
    if (res?.ok) window.close();
    else $('status').textContent = 'Errore: ' + (res?.error || 'sconosciuto');
    $('record').disabled = false;
    return;
  }
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  try {
    // Va chiesto qui: l'apertura del popup è il gesto dell'utente che autorizza la cattura della scheda
    const streamId = await chrome.tabCapture.getMediaStreamId({ targetTabId: tab.id });
    const res = await chrome.runtime.sendMessage({ type: 'AC_REC_START', tabId: tab.id, streamId });
    if (res?.ok) window.close();
    else $('status').textContent = 'Impossibile registrare: ' + (res?.error || 'sconosciuto');
  } catch (e) {
    $('status').textContent = 'Impossibile registrare questa pagina (es. chrome:// o Web Store). ' + (e?.message || e);
  }
  $('record').disabled = false;
});
refreshRecButton();
$('selectElement').addEventListener('click', () => startCapture('element'));

$('export').addEventListener('click', async () => {
  $('status').textContent = 'Esportazione in corso…';
  const mode = document.querySelector('input[name=mode]:checked').value;
  const res = await chrome.runtime.sendMessage({ type: 'AC_EXPORT', mode, note: $('note').value });
  $('status').textContent = res?.ok
    ? `Esportato in Download/${res.file}`
    : 'Errore: ' + (res?.error || 'sconosciuto');
});

$('clear').addEventListener('click', async () => {
  if (!confirm('Eliminare tutte le catture salvate?')) return;
  await chrome.storage.local.set({ captures: [] });
  // Elimina anche i video registrati
  for (const k of await acVideoKeys().catch(() => [])) await acVideoDelete(k).catch(() => {});
  load();
});

// Impostazioni ricordate tra un'apertura e l'altra
$('note').addEventListener('input', () => chrome.storage.local.set({ note: $('note').value }));

function bindRadio(name, key, fallback) {
  document.querySelectorAll(`input[name=${name}]`).forEach((r) =>
    r.addEventListener('change', () => chrome.storage.local.set({ [key]: r.value })));
  chrome.storage.local.get(key).then((v) => {
    const r = document.querySelector(`input[name=${name}][value=${v[key] || fallback}]`);
    if (r) r.checked = true;
  });
}
bindRadio('fmt', 'imageFormat', 'png');
bindRadio('mode', 'exportMode', 'zip');
chrome.storage.local.get('note').then(({ note }) => { if (note) $('note').value = note; });

// ---------- Invio a Claude Code (server Area Capture via Tailscale) ----------

function normalizeUrl(u) {
  u = (u || '').trim().replace(/\/+$/, '').replace(/\/mcp$/, '');
  if (u && !/^https?:\/\//.test(u)) u = 'http://' + u;
  return u;
}

// Legge il JSON {"url": "...", "token": "..."} (accetta anche le chiavi serverUrl/server e serverToken)
function parseServerConfig(text) {
  text = (text || '').trim();
  if (!text) throw new Error('Incolla il JSON con url e token.');
  let cfg;
  try { cfg = JSON.parse(text); } catch {
    throw new Error('JSON non valido. Formato atteso: {"url": "http://pc-fabio:7777", "token": "…"}');
  }
  if (!cfg || typeof cfg !== 'object' || Array.isArray(cfg)) throw new Error('Il JSON deve essere un oggetto con url e token.');
  const url = normalizeUrl(String(cfg.url ?? cfg.serverUrl ?? cfg.server ?? ''));
  const token = String(cfg.token ?? cfg.serverToken ?? '').trim();
  if (!url) throw new Error('Manca "url" nel JSON.');
  if (!token) throw new Error('Manca "token" nel JSON.');
  try { new URL(url); } catch { throw new Error(`Indirizzo non valido: ${url}`); }
  return { url, token };
}

const configText = (url, token) => JSON.stringify({ url, token }, null, 1).replace(/\n\s*/g, ' ');

function setServerState(kind, text) {
  const el = $('server-state');
  el.className = 'pill ' + kind;
  el.textContent = text;
}

async function loadServer() {
  const { serverUrl = '', serverToken = '', sender = '', clearAfterSend = true } =
    await chrome.storage.local.get(['serverUrl', 'serverToken', 'sender', 'clearAfterSend']);
  $('serverConfig').value = serverUrl || serverToken ? configText(serverUrl, serverToken) : '';
  $('sender').value = sender;
  $('clearAfterSend').checked = clearAfterSend;
  if (!serverUrl || !serverToken) {
    setServerState('off', 'non configurato');
    $('server-box').open = true;
  } else {
    setServerState('off', new URL(serverUrl).host);
  }
}

$('clearAfterSend').addEventListener('change', () =>
  chrome.storage.local.set({ clearAfterSend: $('clearAfterSend').checked }));

$('saveServer').addEventListener('click', async () => {
  let url, token;
  try { ({ url, token } = parseServerConfig($('serverConfig').value)); } catch (e) {
    setServerState('err', 'errore');
    $('server-status').textContent = e.message;
    return;
  }
  $('serverConfig').value = configText(url, token);
  const origin = new URL(url).origin;
  // Permesso di contattare solo quel server (richiesto una volta, serve un clic dell'utente)
  // Salva prima di chiedere il permesso: su alcuni sistemi la richiesta chiude il popup
  await chrome.storage.local.set({ serverUrl: url, serverToken: token, sender: $('sender').value.trim() });
  const granted = await chrome.permissions.request({ origins: [origin + '/*'] });
  if (!granted) { $('server-status').textContent = 'Permesso negato: senza permesso l\'estensione non può contattare il server.'; return; }
  $('server-status').textContent = 'Verifica in corso…';
  const res = await chrome.runtime.sendMessage({ type: 'AC_PING' });
  if (res?.ok) {
    setServerState('ok', 'collegato');
    $('server-status').textContent = `Collegato a ${res.host} (server ${res.version}). Segnalazioni aperte: ${res.open}.`;
  } else {
    setServerState('err', 'errore');
    $('server-status').textContent = 'Errore: ' + (res?.error || 'sconosciuto');
  }
});

$('send').addEventListener('click', async () => {
  const { serverUrl, serverToken } = await chrome.storage.local.get(['serverUrl', 'serverToken']);
  if (!serverUrl || !serverToken) {
    $('server-box').open = true;
    $('status').textContent = 'Configura prima il collegamento qui sotto.';
    return;
  }
  $('send').disabled = true;
  $('status').textContent = 'Invio in corso…';
  const res = await chrome.runtime.sendMessage({
    type: 'AC_SEND', note: $('note').value, clear: $('clearAfterSend').checked
  });
  if (res?.ok) {
    setServerState('ok', 'collegato');
    $('status').textContent = `Inviate ${res.count} segnalazioni (report ${res.id}). In Claude Code: /area-capture:correggi-segnalazioni`;
    load();
  } else {
    $('send').disabled = false;
    setServerState('err', 'errore');
    $('status').textContent = 'Invio non riuscito: ' + (res?.error || 'sconosciuto');
  }
});

loadServer();
load();
