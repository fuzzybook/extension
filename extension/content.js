// Content script: overlay di selezione, raccolta info pagina/elemento, finestra commento.
(() => {
  if (window.__areaCaptureLoaded) return;
  window.__areaCaptureLoaded = true;

  const Z = 2147483647;
  let host = null;
  let root = null;
  let active = false;

  const STYLES = `
    :host { all: initial; }
    * { box-sizing: border-box; font-family: system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; }
    .overlay { position: fixed; inset: 0; cursor: crosshair; background: rgba(15,23,42,.25); z-index: ${Z}; }
    .hint { position: fixed; top: 12px; left: 50%; transform: translateX(-50%); background: #0f172a; color: #fff;
            padding: 8px 14px; border-radius: 8px; font-size: 13px; pointer-events: none; z-index: ${Z}; }
    .box { position: fixed; border: 2px dashed #2563eb; background: rgba(37,99,235,.08);
           box-shadow: 0 0 0 9999px rgba(15,23,42,.35); pointer-events: none; z-index: ${Z}; }
    .hl { position: fixed; border: 2px solid #f59e0b; background: rgba(245,158,11,.15); pointer-events: none;
          z-index: ${Z}; transition: all 60ms ease-out; }
    .hl-label { position: absolute; left: -2px; top: -24px; background: #f59e0b; color: #111; font: 11px/1.6 ui-monospace, monospace;
                padding: 0 6px; border-radius: 4px 4px 0 0; white-space: nowrap; max-width: 70vw; overflow: hidden; text-overflow: ellipsis; }
    .hl-label.below { top: auto; bottom: -24px; border-radius: 0 0 4px 4px; }
    .rec { position: fixed; left: 16px; bottom: 16px; z-index: ${Z}; pointer-events: auto; display: flex; gap: 10px;
           align-items: center; background: #0f172a; color: #fff; padding: 8px 10px 8px 14px; border-radius: 999px;
           font-size: 13px; box-shadow: 0 8px 24px rgba(0,0,0,.3); }
    .rec .dot { width: 10px; height: 10px; border-radius: 50%; background: #ef4444; animation: blink 1s infinite; }
    .rec button { padding: 4px 12px; font-size: 13px; border-radius: 999px; background: #ef4444; border-color: #ef4444; color: #fff; }
    .rec .n { color: #94a3b8; font-size: 12px; }
    @keyframes blink { 50% { opacity: .3; } }
    .size { position: absolute; right: 0; bottom: -24px; background: #2563eb; color: #fff; font-size: 11px;
            padding: 2px 6px; border-radius: 4px; white-space: nowrap; }
    .backdrop { position: fixed; inset: 0; background: rgba(15,23,42,.45); z-index: ${Z};
                display: flex; align-items: center; justify-content: center; }
    .dialog { background: #fff; color: #0f172a; width: min(560px, 92vw); max-height: 90vh; overflow: auto;
              border-radius: 12px; padding: 18px; box-shadow: 0 20px 50px rgba(0,0,0,.3); }
    .dialog h2 { margin: 0 0 10px; font-size: 16px; }
    .preview { display: block; max-width: 100%; max-height: 260px; margin: 0 auto 12px; border: 1px solid #e2e8f0;
               border-radius: 6px; background: repeating-conic-gradient(#f1f5f9 0 25%, #fff 0 50%) 0 0/16px 16px; }
    .meta { font-size: 12px; color: #475569; margin-bottom: 10px; word-break: break-all; }
    .meta code { background: #f1f5f9; padding: 1px 4px; border-radius: 4px; }
    label { display: block; font-size: 12px; font-weight: 600; margin: 8px 0 4px; }
    select, textarea, input { width: 100%; font-size: 14px; padding: 8px; border: 1px solid #cbd5e1; border-radius: 6px; color: #0f172a; background: #fff; }
    textarea { min-height: 110px; resize: vertical; }
    .row { display: flex; gap: 8px; justify-content: flex-end; margin-top: 14px; }
    button { font-size: 14px; padding: 8px 14px; border-radius: 6px; border: 1px solid #cbd5e1; background: #fff; cursor: pointer; color: #0f172a; }
    button.primary { background: #2563eb; border-color: #2563eb; color: #fff; }
    .toast { position: fixed; bottom: 20px; right: 20px; background: #0f172a; color: #fff; padding: 10px 14px;
             border-radius: 8px; font-size: 13px; z-index: ${Z}; }
  `;

  function ensureHost() {
    if (host && document.documentElement.contains(host)) return;
    host = document.createElement('area-capture-ui');
    host.style.cssText = `position:fixed;inset:0;z-index:${Z};pointer-events:none;`;
    root = host.attachShadow({ mode: 'closed' });
    const style = document.createElement('style');
    style.textContent = STYLES;
    root.appendChild(style);
    document.documentElement.appendChild(host);
  }

  function cleanup() {
    active = false;
    if (recState && host && root) {
      // Registrazione in corso: togli solo la UI di cattura, lascia l'indicatore REC
      [...root.children].forEach((n) => { if (n.localName !== 'style' && n !== recState.badge) n.remove(); });
      host.style.pointerEvents = 'none';
    } else {
      if (host) host.remove();
      host = null;
      root = null;
    }
    document.removeEventListener('keydown', onKey, true);
    if (stopPicker) stopPicker();
  }

  let stopPicker = null;

  function onKey(e) {
    if (e.key === 'Escape') { e.stopPropagation(); e.preventDefault(); cleanup(); }
  }

  const nextFrame = () => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  // ---------- Info su elemento / pagina ----------
  function cssEscape(s) { return window.CSS && CSS.escape ? CSS.escape(s) : s.replace(/[^\w-]/g, '\\$&'); }

  function cssSelector(el) {
    if (!(el instanceof Element)) return '';
    const parts = [];
    let node = el;
    while (node && node.nodeType === 1 && node !== document.documentElement) {
      if (node.id && document.querySelectorAll('#' + cssEscape(node.id)).length === 1) {
        parts.unshift('#' + cssEscape(node.id));
        break;
      }
      let part = node.localName;
      const testId = node.getAttribute('data-testid') || node.getAttribute('data-test') || node.getAttribute('data-cy');
      if (testId) {
        part += `[data-testid="${testId}"]`;
      } else {
        const cls = [...node.classList].filter((c) => /^[a-zA-Z_-][\w-]*$/.test(c) && c.length < 40).slice(0, 2);
        if (cls.length) part += '.' + cls.map(cssEscape).join('.');
        const parent = node.parentElement;
        if (parent) {
          const same = [...parent.children].filter((c) => c.localName === node.localName);
          if (same.length > 1) part += `:nth-of-type(${same.indexOf(node) + 1})`;
        }
      }
      parts.unshift(part);
      node = node.parentElement;
      if (parts.length >= 6) break;
    }
    return parts.join(' > ');
  }

  // Trova l'elemento più piccolo che contiene interamente l'area selezionata
  function elementForRect(r) {
    const pts = [
      [r.x + r.width / 2, r.y + r.height / 2],
      [r.x + 2, r.y + 2],
      [r.x + r.width - 2, r.y + r.height - 2]
    ];
    const candidates = document.elementsFromPoint(pts[0][0], pts[0][1]).filter((e) => e !== host);
    for (const el of candidates) {
      const b = el.getBoundingClientRect();
      if (b.left <= r.x + 1 && b.top <= r.y + 1 && b.right >= r.x + r.width - 1 && b.bottom >= r.y + r.height - 1) {
        return el;
      }
    }
    return candidates[0] || document.body;
  }

  function elementInfo(el) {
    if (!el) return null;
    const b = el.getBoundingClientRect();
    const text = (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim();
    let html = el.outerHTML || '';
    if (html.length > 1500) html = html.slice(0, 1500) + '\n<!-- … troncato … -->';
    return {
      selector: cssSelector(el),
      tag: el.localName,
      id: el.id || null,
      classes: [...el.classList].join(' ') || null,
      text: text.length > 200 ? text.slice(0, 200) + '…' : text,
      box: { x: Math.round(b.left + scrollX), y: Math.round(b.top + scrollY), width: Math.round(b.width), height: Math.round(b.height) },
      html
    };
  }

  function pageInfo() {
    return {
      url: location.href,
      title: document.title,
      lang: document.documentElement.lang || null,
      viewport: { width: innerWidth, height: innerHeight },
      scroll: { x: Math.round(scrollX), y: Math.round(scrollY) },
      devicePixelRatio: devicePixelRatio,
      userAgent: navigator.userAgent
    };
  }

  // ---------- Selezione ----------
  function startSelection() {
    if (active) return;
    active = true;
    ensureHost();
    host.style.pointerEvents = 'auto';
    const overlay = document.createElement('div');
    overlay.className = 'overlay';
    const hint = document.createElement('div');
    hint.className = 'hint';
    hint.textContent = "Trascina per selezionare un'area · Esc per annullare";
    root.append(overlay, hint);
    document.addEventListener('keydown', onKey, true);

    let start = null;
    let box = null;
    let sizeLabel = null;

    overlay.addEventListener('mousedown', (e) => {
      if (e.button !== 0) return;
      e.preventDefault();
      start = { x: e.clientX, y: e.clientY };
      overlay.style.background = 'transparent';
      box = document.createElement('div');
      box.className = 'box';
      sizeLabel = document.createElement('div');
      sizeLabel.className = 'size';
      box.appendChild(sizeLabel);
      root.appendChild(box);
      update(e);
    });

    const rectFrom = (e) => {
      const x = Math.max(0, Math.min(start.x, e.clientX));
      const y = Math.max(0, Math.min(start.y, e.clientY));
      const x2 = Math.min(innerWidth, Math.max(start.x, e.clientX));
      const y2 = Math.min(innerHeight, Math.max(start.y, e.clientY));
      return { x, y, width: x2 - x, height: y2 - y };
    };

    function update(e) {
      if (!start) return;
      const r = rectFrom(e);
      Object.assign(box.style, { left: r.x + 'px', top: r.y + 'px', width: r.width + 'px', height: r.height + 'px' });
      sizeLabel.textContent = `${Math.round(r.width)} × ${Math.round(r.height)}`;
    }

    overlay.addEventListener('mousemove', update);
    overlay.addEventListener('mouseup', async (e) => {
      if (!start) return;
      const r = rectFrom(e);
      start = null;
      if (r.width < 5 || r.height < 5) { cleanup(); return; }
      await captureRect(r);
    });
  }


  // ---------- Cattura elemento ----------
  // Passando il mouse si evidenzia l'elemento sotto il cursore; clic = cattura.
  // Frecce ↑/↓ (o rotella con Alt) per passare all'elemento padre / figlio.
  function startElementPick() {
    if (active) return;
    active = true;
    ensureHost();
    host.style.pointerEvents = 'none'; // il mouse "passa" alla pagina per trovare gli elementi
    const hint = document.createElement('div');
    hint.className = 'hint';
    hint.textContent = 'Clic su un elemento per catturarlo · ↑ padre · ↓ figlio · Esc per annullare';
    const hl = document.createElement('div');
    hl.className = 'hl';
    hl.style.display = 'none';
    const label = document.createElement('div');
    label.className = 'hl-label';
    hl.appendChild(label);
    root.append(hint, hl);

    let current = null;
    const trail = []; // per tornare al figlio dopo ↑

    function describe(el) {
      let d = el.localName;
      if (el.id) d += '#' + el.id;
      const cls = [...el.classList].slice(0, 2);
      if (cls.length) d += '.' + cls.join('.');
      const b = el.getBoundingClientRect();
      return `${d}  ${Math.round(b.width)}×${Math.round(b.height)}`;
    }

    function show(el) {
      current = el;
      if (!el) { hl.style.display = 'none'; return; }
      const b = el.getBoundingClientRect();
      Object.assign(hl.style, {
        display: 'block', left: b.left + 'px', top: b.top + 'px', width: b.width + 'px', height: b.height + 'px'
      });
      label.textContent = describe(el);
      label.classList.toggle('below', b.top < 26);
    }

    const ignore = (el) => !el || el === host || el === document.documentElement;

    function onMove(e) {
      const el = document.elementFromPoint(e.clientX, e.clientY);
      if (ignore(el) || el === current || trail.includes(el)) return;
      trail.length = 0;
      show(el);
    }

    function block(e) {
      e.preventDefault();
      e.stopPropagation();
      e.stopImmediatePropagation();
    }

    async function onClick(e) {
      block(e);
      if (!current) return;
      const el = current;
      stop();
      await captureElement(el);
    }

    function onPickKey(e) {
      if (!current) return;
      if (e.key === 'ArrowUp' && current.parentElement && current.parentElement !== document.documentElement) {
        block(e);
        trail.push(current);
        show(current.parentElement);
      } else if (e.key === 'ArrowDown') {
        block(e);
        const child = trail.pop() || current.firstElementChild;
        if (child) show(child);
      } else if (e.key === 'Enter') {
        onClick(e);
      }
    }

    function onScroll() { if (current) show(current); }

    const blocked = ['mousedown', 'mouseup', 'pointerdown', 'pointerup', 'dblclick', 'contextmenu', 'auxclick'];
    function stop() {
      document.removeEventListener('mousemove', onMove, true);
      document.removeEventListener('click', onClick, true);
      document.removeEventListener('keydown', onPickKey, true);
      window.removeEventListener('scroll', onScroll, true);
      blocked.forEach((t) => document.removeEventListener(t, block, true));
      hint.remove();
      hl.remove();
      stopPicker = null;
    }
    stopPicker = stop;

    document.addEventListener('mousemove', onMove, true);
    document.addEventListener('click', onClick, true);
    document.addEventListener('keydown', onPickKey, true);
    document.addEventListener('keydown', onKey, true);
    window.addEventListener('scroll', onScroll, true);
    blocked.forEach((t) => document.addEventListener(t, block, true));
  }

  async function captureElement(el) {
    let b = el.getBoundingClientRect();
    // Se l'elemento sta nello schermo ma è parzialmente fuori, lo portiamo in vista
    if (b.width <= innerWidth && b.height <= innerHeight &&
        (b.top < 0 || b.left < 0 || b.bottom > innerHeight || b.right > innerWidth)) {
      el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
      await nextFrame();
      b = el.getBoundingClientRect();
    }
    // Ritaglio alla parte visibile (gli elementi più grandi dello schermo vengono tagliati)
    const x = Math.max(0, b.left);
    const y = Math.max(0, b.top);
    const r = { x, y, width: Math.min(innerWidth, b.right) - x, height: Math.min(innerHeight, b.bottom) - y };
    if (r.width < 2 || r.height < 2) { toast('Elemento non visibile'); cleanup(); return; }
    const clipped = Math.round(r.width) < Math.round(b.width) || Math.round(r.height) < Math.round(b.height);
    await captureRect(r, el, clipped);
  }

  async function captureRect(r, pickedEl = null, clipped = false) {
    // Nascondi tutta la UI prima dello screenshot
    host.style.display = 'none';
    await nextFrame();
    await sleep(60);
    const el = pickedEl || elementForRect(r);
    const info = { page: pageInfo(), element: elementInfo(el), captureMode: pickedEl ? 'element' : 'area', clipped };
    let res;
    try {
      res = await chrome.runtime.sendMessage({
        type: 'AC_CAPTURE', rect: r, dpr: devicePixelRatio, viewportWidth: innerWidth
      });
    } catch (err) {
      res = { ok: false, error: String(err) };
    }
    host.style.display = '';
    root.querySelectorAll('.overlay,.hint,.box,.hl').forEach((n) => n.remove());
    if (!res?.ok) { toast('Errore cattura: ' + (res?.error || 'sconosciuto')); cleanup(); return; }

    const selection = {
      viewport: { x: Math.round(r.x), y: Math.round(r.y), width: Math.round(r.width), height: Math.round(r.height) },
      document: { x: Math.round(r.x + scrollX), y: Math.round(r.y + scrollY), width: Math.round(r.width), height: Math.round(r.height) }
    };
    showDialog({ ...info, selection, image: { dataUrl: res.dataUrl, mime: res.mime, ext: res.ext, width: res.width, height: res.height } });
  }


  // ---------- Registrazione video: indicatore REC e log delle interazioni ----------
  let recState = null;

  function sendEvent(ev) {
    if (!recState) return;
    recState.count++;
    if (recState.countEl) recState.countEl.textContent = `${recState.count} azioni`;
    chrome.runtime.sendMessage({ target: 'offscreen', type: 'REC_EVENT', event: { ts: Date.now(), ...ev } }).catch(() => {});
  }

  const fromUs = (e) => host && e.composedPath().includes(host);
  const shortText = (el) => {
    const t = (el.innerText || el.value || el.getAttribute?.('aria-label') || el.title || el.alt || '').replace(/\s+/g, ' ').trim();
    return t.length > 60 ? t.slice(0, 60) + '…' : t;
  };
  const SENSITIVE = /pass|pwd|cvv|cvc|card|carta|iban|pin|otp|secret|token/i;

  function maskedValue(el) {
    const type = (el.type || '').toLowerCase();
    if (type === 'checkbox' || type === 'radio') return el.checked ? 'selezionato' : 'non selezionato';
    if (el.localName === 'select') return [...el.selectedOptions].map((o) => o.text).join(', ');
    if (type === 'password' || SENSITIVE.test(el.name || '') || SENSITIVE.test(el.id || '') ||
        SENSITIVE.test(el.autocomplete || '')) return '•••• (nascosto)';
    const v = String(el.value ?? '');
    return v.length > 80 ? v.slice(0, 80) + '…' : v;
  }

  function startRecordingUi({ startedAt, resumed }) {
    if (recState) return;
    ensureHost();
    host.style.pointerEvents = 'none';
    const badge = document.createElement('div');
    badge.className = 'rec';
    badge.innerHTML = '<span class="dot"></span><span class="time">00:00</span><span class="n">0 azioni</span><button type="button">■ Stop</button>';
    root.appendChild(badge);
    const timeEl = badge.querySelector('.time');
    recState = { startedAt, count: 0, countEl: badge.querySelector('.n'), badge, lastUrl: location.href, scrollTimer: null };
    const tick = () => {
      const s = Math.floor((Date.now() - startedAt) / 1000);
      timeEl.textContent = `${String(Math.floor(s / 60)).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`;
    };
    tick();
    recState.interval = setInterval(() => {
      tick();
      if (location.href !== recState.lastUrl) {
        recState.lastUrl = location.href;
        sendEvent({ type: 'navigazione', url: location.href, title: document.title, selector: '' });
      }
    }, 500);
    badge.querySelector('button').addEventListener('click', (e) => {
      e.stopPropagation();
      badge.querySelector('button').textContent = 'Salvataggio…';
      chrome.runtime.sendMessage({ type: 'AC_REC_STOP', reason: 'stop' }).catch(() => {});
    });

    sendEvent(resumed
      ? { type: 'navigazione', url: location.href, title: document.title, selector: '' }
      : { type: 'inizio', url: location.href, title: document.title, detail: location.href, selector: '' });

    const onClick = (e) => {
      if (fromUs(e) || !(e.target instanceof Element)) return;
      const el = e.target.closest('a,button,input,select,textarea,label,summary,[role=button],[role=link],[role=tab],[role=menuitem],[onclick]') || e.target;
      sendEvent({
        type: 'click', selector: cssSelector(el), tag: el.localName, text: shortText(el),
        href: el.localName === 'a' ? el.href : undefined,
        x: Math.round(e.clientX), y: Math.round(e.clientY), vw: innerWidth, vh: innerHeight
      });
    };
    const onChange = (e) => {
      if (fromUs(e) || !(e.target instanceof Element)) return;
      const el = e.target;
      if (!/^(input|select|textarea)$/.test(el.localName) && !el.isContentEditable) return;
      sendEvent({ type: 'input', selector: cssSelector(el), tag: el.localName, value: el.isContentEditable ? '(testo modificato)' : maskedValue(el) });
    };
    const onKeyLog = (e) => {
      if (fromUs(e) || !['Enter', 'Escape', 'Tab'].includes(e.key)) return;
      const el = e.target instanceof Element ? e.target : document.body;
      sendEvent({ type: 'tasto', key: e.key, selector: cssSelector(el), tag: el.localName });
    };
    const onScroll = (e) => {
      if (fromUs(e)) return;
      clearTimeout(recState.scrollTimer);
      const t = e.target;
      recState.scrollTimer = setTimeout(() => {
        const isDoc = t === document || t === document.documentElement || t === document.body;
        sendEvent({
          type: 'scroll',
          selector: isDoc ? 'document' : cssSelector(t),
          scrollY: Math.round(isDoc ? scrollY : t.scrollTop)
        });
      }, 500);
    };
    const onHide = () => sendEvent({ type: 'uscita', url: location.href, selector: '' });

    document.addEventListener('click', onClick, true);
    document.addEventListener('change', onChange, true);
    document.addEventListener('keydown', onKeyLog, true);
    document.addEventListener('scroll', onScroll, true);
    window.addEventListener('pagehide', onHide);
    recState.stop = () => {
      document.removeEventListener('click', onClick, true);
      document.removeEventListener('change', onChange, true);
      document.removeEventListener('keydown', onKeyLog, true);
      document.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('pagehide', onHide);
      clearInterval(recState.interval);
      clearTimeout(recState.scrollTimer);
      badge.remove();
    };
  }

  function stopRecordingUi() {
    if (!recState) return;
    recState.stop();
    recState = null;
  }

  function showVideoDialog(result) {
    stopRecordingUi();
    if (host) host.remove();
    host = null;
    root = null;
    active = true;
    ensureHost();
    const frames = result.frames || [];
    const first = frames[frames.length - 1] || frames[0];
    showDialog({
      captureMode: 'video',
      page: pageInfo(),
      element: null,
      selection: { viewport: { x: 0, y: 0, width: innerWidth, height: innerHeight }, document: { x: Math.round(scrollX), y: Math.round(scrollY), width: innerWidth, height: innerHeight } },
      image: first ? { dataUrl: first.dataUrl, mime: first.mime, ext: first.ext, width: first.width, height: first.height } : null,
      video: result.video,
      frames,
      events: result.events || []
    });
  }

  // ---------- Commento ----------
  function showDialog(cap) {
    // Il modale deve ricevere mouse e tastiera (in "Cattura elemento" l'host era trasparente ai clic)
    host.style.pointerEvents = 'auto';
    const backdrop = document.createElement('div');
    backdrop.className = 'backdrop';
    const sel = cap.element?.selector ? `<div>Elemento: <code></code></div>` : '';
    backdrop.innerHTML = `
      <div class="dialog" role="dialog" aria-label="Aggiungi commento">
        <h2>Aggiungi un commento</h2>
        <img class="preview" alt="Anteprima selezione">
        <div class="meta">
          ${cap.captureMode === 'video'
            ? `<div>🎬 Video ${Math.round((cap.video?.durationMs || 0) / 1000)} s · ${(cap.events || []).length} azioni registrate · ${(cap.frames || []).length} fotogrammi chiave</div>`
            : `<div>${cap.captureMode === 'element' ? 'Elemento' : 'Area'}: ${cap.selection.document.width}×${cap.selection.document.height} px @ (${cap.selection.document.x}, ${cap.selection.document.y})</div>`}
          ${sel}
          ${cap.clipped ? '<div>⚠ Elemento più grande dello schermo: catturata solo la parte visibile.</div>' : ''}
        </div>
        <label>Tipo</label>
        <select class="kind">
          <option value="Bug">Bug</option>
          <option value="Modifica">Modifica / miglioramento</option>
          <option value="Testo">Testo / contenuti</option>
          <option value="Nota">Nota</option>
        </select>
        <label>Commento (cosa c'è che non va / cosa deve cambiare)</label>
        <textarea class="comment" placeholder="Es. Il pulsante è disallineato rispetto al campo di input; deve avere la stessa altezza."></textarea>
        <div class="row">
          <button class="copy">Copia immagine</button>
          <button class="cancel">Annulla</button>
          <button class="primary save">Salva cattura</button>
        </div>
      </div>`;
    root.appendChild(backdrop);
    if (cap.image) backdrop.querySelector('.preview').src = cap.image.dataUrl;
    else backdrop.querySelector('.preview').remove();
    if (cap.captureMode === 'video') {
      backdrop.querySelector('.copy').remove();
      backdrop.querySelector('h2').textContent = 'Descrivi cosa succede nella registrazione';
      backdrop.querySelector('.comment').placeholder = 'Es. Dopo aver cliccato "Aggiungi al carrello" il contatore non si aggiorna finché non ricarico la pagina.';
    }
    const codeEl = backdrop.querySelector('.meta code');
    if (codeEl) codeEl.textContent = cap.element.selector;
    const ta = backdrop.querySelector('.comment');
    // Evita che la pagina intercetti i tasti mentre si scrive
    ['keydown', 'keyup', 'keypress'].forEach((t) => backdrop.addEventListener(t, (e) => {
      e.stopPropagation();
      if (t === 'keydown' && e.key === 'Enter' && (e.ctrlKey || e.metaKey)) save();
      if (t === 'keydown' && e.key === 'Escape') cancel();
    }));
    setTimeout(() => ta.focus(), 0);

    const cancel = () => {
      if (cap.captureMode === 'video' && cap.video?.id) {
        if (!confirm('Scartare la registrazione?')) return;
        chrome.runtime.sendMessage({ type: 'AC_VIDEO_DELETE', videoId: cap.video.id }).catch(() => {});
      }
      cleanup();
    };
    backdrop.querySelector('.cancel').addEventListener('click', cancel);
    backdrop.querySelector('.copy')?.addEventListener('click', async (ev) => {
      const btn = ev.currentTarget;
      try {
        // Decodifica manuale: fetch(data:) può essere bloccato dalla CSP della pagina
        const [head, b64] = cap.image.dataUrl.split(',');
        const bin = atob(b64);
        const bytes = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
        let blob = new Blob([bytes], { type: head.slice(5, head.indexOf(';')) });
        // Gli appunti accettano solo PNG: se la cattura è JPG la riconvertiamo con un canvas
        if (blob.type !== 'image/png') {
          const bmp = await createImageBitmap(blob);
          const c = document.createElement('canvas');
          c.width = bmp.width; c.height = bmp.height;
          c.getContext('2d').drawImage(bmp, 0, 0);
          blob = await new Promise((r) => c.toBlob(r, 'image/png'));
        }
        await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })]);
        btn.textContent = 'Copiata ✓';
      } catch (err) {
        btn.textContent = 'Copia non riuscita';
        console.warn('Area Capture: copia negli appunti fallita', err);
      }
    });
    backdrop.querySelector('.save').addEventListener('click', save);

    async function save() {
      const capture = {
        createdAt: new Date().toISOString(),
        kind: backdrop.querySelector('.kind').value,
        comment: ta.value.trim(),
        ...cap
      };
      const res = await chrome.runtime.sendMessage({ type: 'AC_SAVE', capture });
      cleanup();
      toast(res?.ok ? `Cattura salvata (${res.count} in totale). Esporta dal popup dell'estensione.` : 'Errore nel salvataggio');
    }
  }

  function toast(text) {
    ensureHost();
    const t = document.createElement('div');
    t.className = 'toast';
    t.textContent = text;
    root.appendChild(t);
    const h = host;
    setTimeout(() => { t.remove(); if (h && !active && h === host && root.childElementCount <= 1) cleanup(); }, 3000);
  }

  chrome.runtime.onMessage.addListener((msg) => {
    if (msg.type === 'AC_START') {
      if (msg.mode === 'record') startRecordingUi(msg);
      else (msg.mode === 'element' ? startElementPick : startSelection)();
    }
  });
  chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
    if (msg.type !== 'AC_REC_DONE') return false;
    showVideoDialog(msg.result);
    sendResponse({ ok: true });
    return false;
  });
})();
