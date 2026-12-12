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

// ---------- Collegamento al server: link di attivazione o JSON {url, token} ----------

// Legge i claim di un JWT (senza verificarli: la verifica la fa il server)
function jwtClaims(token) {
  try {
    const part = token.split('.')[1].replace(/-/g, '+').replace(/_/g, '/');
    const json = decodeURIComponent(escape(atob(part + '='.repeat((4 - part.length % 4) % 4))));
    return JSON.parse(json);
  } catch { return null; }
}

// Riconosce il link <server>/activate#code=… ; restituisce { base, code } oppure null
function parseActivationLink(text) {
  let u;
  try { u = new URL(text.trim()); } catch { return null; }
  if (!/^https?:$/.test(u.protocol)) return null;
  const code = new URLSearchParams(u.hash.replace(/^#/, '')).get('code');
  if (!/\/activate\/?$/.test(u.pathname)) return null;
  if (!code) throw new Error('Il link non contiene il codice (manca la parte "#code=…"). Copia il link completo.');
  const base = u.origin + u.pathname.replace(/\/activate\/?$/, '');
  return { base, code };
}

// JSON {"url": "...", "token": "..."} (accetta anche serverUrl/server e serverToken)
function parseServerConfig(text) {
  let cfg;
  try { cfg = JSON.parse(text); } catch {
    throw new Error('Non è un link di attivazione né un JSON valido. Incolla il link completo, es. http://pc-fabio:7777/activate#code=…');
  }
  if (!cfg || typeof cfg !== 'object' || Array.isArray(cfg)) throw new Error('Il JSON deve essere un oggetto con url e token.');
  const url = normalizeUrl(String(cfg.url ?? cfg.serverUrl ?? cfg.server ?? ''));
  const token = String(cfg.token ?? cfg.serverToken ?? '').trim();
  if (!url) throw new Error('Manca "url" nel JSON.');
  if (!token) throw new Error('Manca "token" nel JSON.');
  try { new URL(url); } catch { throw new Error(`Indirizzo non valido: ${url}`); }
  return { url, token };
}

const fmtDay = (d) => new Date(d).toLocaleDateString('it-IT', { day: 'numeric', month: 'long', year: 'numeric' });

function setServerState(kind, text) {
  const el = $('server-state');
  el.className = 'pill ' + kind;
  el.textContent = text;
}

// Mostra chi è collegato e quando scade l'accesso
function showAccount(serverUrl, serverToken, user) {
  const el = $('account');
  if (!serverUrl || !serverToken) { el.hidden = true; $('logout').hidden = true; return null; }
  const c = jwtClaims(serverToken) || {};
  const username = user?.username || c.username || c.email || '?';
  const role = user?.role || c.role || '';
  const exp = user?.expiresAt ? new Date(user.expiresAt) : c.exp ? new Date(c.exp * 1000) : null;
  const days = exp ? Math.floor((exp - Date.now()) / 86400000) : null;
  el.hidden = false;
  $('logout').hidden = false;
  el.className = 'account' + (days != null && days < 0 ? ' bad' : days != null && days < 7 ? ' warn' : '');
  let text = `Collegato come ${username}${role ? ` (${role})` : ''} a ${new URL(serverUrl).host}.`;
  if (days != null && days < 0) text += ` L'accesso è scaduto il ${fmtDay(exp)}: chiedi un nuovo link di attivazione.`;
  else if (exp) text += ` Accesso valido fino al ${fmtDay(exp)}${days < 7 ? ` (mancano ${days} giorni)` : ''}.`;
  el.textContent = text;
  return days != null && days < 0 ? 'expired' : 'ok';
}

async function loadServer() {
  const { serverUrl = '', serverToken = '', serverUser = null, clearAfterSend = true } =
    await chrome.storage.local.get(['serverUrl', 'serverToken', 'serverUser', 'clearAfterSend']);
  $('clearAfterSend').checked = clearAfterSend;
  $('serverConfig').value = '';
  const st = showAccount(serverUrl, serverToken, serverUser);
  if (!st) {
    setServerState('off', 'non configurato');
    $('server-box').open = true;
  } else if (st === 'expired') {
    setServerState('err', 'accesso scaduto');
    $('server-box').open = true;
  } else {
    setServerState('off', new URL(serverUrl).host);
  }
}

$('clearAfterSend').addEventListener('change', () =>
  chrome.storage.local.set({ clearAfterSend: $('clearAfterSend').checked }));

async function askPermission(url) {
  // Permesso di contattare solo quel server (serve un clic dell'utente)
  const granted = await chrome.permissions.request({ origins: [new URL(url).origin + '/*'] });
  if (!granted) throw new Error('Permesso negato: senza permesso l\'estensione non può contattare il server.');
}

$('saveServer').addEventListener('click', async () => {
  const text = $('serverConfig').value.trim();
  const status = $('server-status');
  try {
    if (!text) throw new Error('Incolla il link di attivazione ricevuto dall\'amministratore.');
    const link = parseActivationLink(text);
    if (link) {
      await askPermission(link.base);
      status.textContent = 'Attivazione in corso…';
      const res = await chrome.runtime.sendMessage({ type: 'AC_ACTIVATE', base: link.base, code: link.code });
      if (!res?.ok) throw new Error(res?.error || 'attivazione non riuscita');
    } else {
      const { url, token } = parseServerConfig(text);
      await askPermission(url);
      await chrome.storage.local.set({ serverUrl: url, serverToken: token, serverUser: null });
    }
  } catch (e) {
    setServerState('err', 'errore');
    status.textContent = e.message;
    return;
  }
  $('serverConfig').value = '';
  status.textContent = 'Verifica in corso…';
  const res = await chrome.runtime.sendMessage({ type: 'AC_PING' });
  await loadServer();
  if (res?.ok) {
    setServerState('ok', 'collegato');
    status.textContent = res.role === 'admin'
      ? `Collegato a ${res.host} (server ${res.version}). Segnalazioni aperte: ${res.open}.`
      : `Collegato (server ${res.version}). Ora puoi inviare le catture.`;
  } else {
    setServerState('err', 'errore');
    status.textContent = 'Errore: ' + (res?.error || 'sconosciuto');
  }
});

$('logout').addEventListener('click', async () => {
  if (!confirm('Scollegare l\'estensione dal server? Per ricollegarti servirà un nuovo link di attivazione.')) return;
  await chrome.storage.local.remove(['serverUrl', 'serverToken', 'serverUser']);
  $('server-status').textContent = 'Scollegato.';
  loadServer();
});

$('send').addEventListener('click', async () => {
  const { serverUrl, serverToken } = await chrome.storage.local.get(['serverUrl', 'serverToken']);
  if (!serverUrl || !serverToken) {
    $('server-box').open = true;
    $('status').textContent = 'Collega prima l\'estensione al server qui sotto (link di attivazione).';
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
    setServerState('err', res?.auth ? 'accesso non valido' : 'errore');
    if (res?.auth) $('server-box').open = true;
    $('status').textContent = 'Invio non riuscito: ' + (res?.error || 'sconosciuto');
  }
});

loadServer();
load();
