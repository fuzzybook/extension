// Costruzione del report Markdown pensato per un code agent.
// Usato dal service worker (importScripts) e dai test.

function acPad(n, len = 2) { return String(n).padStart(len, '0'); }

function acStamp(d = new Date()) {
  return `${d.getFullYear()}-${acPad(d.getMonth() + 1)}-${acPad(d.getDate())}_${acPad(d.getHours())}${acPad(d.getMinutes())}${acPad(d.getSeconds())}`;
}

function acFormatDate(iso) {
  const d = new Date(iso);
  return `${d.getFullYear()}-${acPad(d.getMonth() + 1)}-${acPad(d.getDate())} ${acPad(d.getHours())}:${acPad(d.getMinutes())}:${acPad(d.getSeconds())}`;
}

function acFence(text, lang = '') {
  // Usa una recinzione più lunga di qualsiasi sequenza di backtick presente
  const longest = Math.max(2, ...((text.match(/`+/g) || []).map((s) => s.length)));
  const f = '`'.repeat(longest + 1);
  return `${f}${lang}\n${text}\n${f}`;
}

function acQuote(text) {
  return (text || '_(nessun commento)_').split('\n').map((l) => '> ' + l).join('\n');
}

function acCell(text) {
  return String(text || '').replace(/\|/g, '\\|').replace(/\s+/g, ' ').trim();
}

// ---------- Registrazioni video ----------
function acFrameName(i, k, f) { return `img/cattura-${acPad(i + 1)}-f${acPad(k + 1)}.${(f && f.ext) || 'png'}`; }
function acVideoName(i) { return `video/cattura-${acPad(i + 1)}.webm`; }
function acFmtT(ms) {
  const sec = Math.max(0, ms || 0) / 1000;
  return `${acPad(Math.floor(sec / 60))}:${(sec % 60).toFixed(1).padStart(4, '0')}`;
}
function acFmtSize(b) { return b > 1048576 ? (b / 1048576).toFixed(1) + ' MB' : Math.round(b / 1024) + ' KB'; }

function acEventDetail(e) {
  switch (e.type) {
    case 'click': return `(${e.x}, ${e.y})${e.text ? ` "${e.text}"` : ''}${e.href ? ` → ${e.href}` : ''}${e.frame ? ' 📷' : ''}`;
    case 'input': return e.value != null ? `valore: "${e.value}"` : '';
    case 'tasto': return e.key;
    case 'scroll': return `y=${e.scrollY}${e.selector && e.selector !== 'document' ? '' : ' (pagina)'}`;
    case 'navigazione': return `${e.url}${e.title ? ` — ${e.title}` : ''}`;
    case 'uscita': return e.url || '';
    default: return e.detail || '';
  }
}

function acVideoSection(c, i, embed, out) {
  const v = c.video || {};
  out.push('### Registrazione video');
  out.push('');
  out.push(embed
    ? `- **Video:** non incluso nel .md (usa l'export .zip per avere \`${acVideoName(i)}\`)`
    : `- **Video:** [${acVideoName(i)}](${acVideoName(i)}) (WebM)`);
  out.push(`- **Durata:** ${acFmtT(v.durationMs)} · **dimensione:** ${acFmtSize(v.size || 0)} · **risoluzione:** ${v.width}×${v.height}`);
  out.push(`- **Azioni registrate:** ${(c.events || []).length} · **fotogrammi chiave:** ${(c.frames || []).length}`);
  out.push('');
  out.push('### Fotogrammi chiave');
  out.push('');
  out.push('_Il cerchio rosso indica il punto del clic. Un code agent non legge i video: usa questi fotogrammi e il log._');
  out.push('');
  (c.frames || []).forEach((f, k) => {
    out.push(`**${acFmtT(f.t)}** — ${f.label}`);
    out.push('');
    out.push(`![${acFmtT(f.t)} ${f.label.replace(/[[\]]/g, '')}](${embed ? f.dataUrl : acFrameName(i, k, f)})`);
    out.push('');
  });
  out.push('### Log delle azioni');
  out.push('');
  if (!(c.events || []).length) {
    out.push('_(nessuna azione registrata)_');
  } else {
    out.push('| Tempo | Azione | Elemento | Dettagli |');
    out.push('|-------|--------|----------|----------|');
    c.events.forEach((e) => {
      out.push(`| ${acFmtT(e.t)} | ${acCell(e.type)} | ${e.selector ? '`' + acCell(e.selector).replace(/`/g, "'") + '`' : '-'} | ${acCell(acEventDetail(e))} |`);
    });
  }
  out.push('');
}

/**
 * @param {Array} captures
 * @param {{embed: boolean, note: string, imageName: (i:number)=>string}} opts
 */
function buildMarkdown(captures, opts = {}) {
  const embed = !!opts.embed;
  const imageName = opts.imageName || ((i) => `img/cattura-${acPad(i + 1)}.${captures[i].image.ext || 'png'}`);
  const now = new Date();
  const pages = [...new Set(captures.map((c) => c.page.url).filter(Boolean))];
  const out = [];

  out.push(`# Segnalazioni UI — ${acFormatDate(now.toISOString())}`);
  out.push('');
  out.push('> **Istruzioni per il code agent**');
  out.push('> Questo file contiene segnalazioni visive raccolte su una o più pagine web.');
  out.push('> Ogni segnalazione ha: lo screenshot dell\'area interessata, il commento dell\'utente, l\'URL della pagina,');
  out.push('> il selettore CSS e un estratto HTML dell\'elemento più vicino all\'area selezionata.');
  out.push('> Per ciascuna: individua nel codice sorgente il componente/template che genera l\'elemento');
  out.push('> (usa selettore, classi, id e testo come indizi), applica la correzione richiesta nel commento');
  out.push('> e indica quali file hai modificato. Se una richiesta è ambigua, chiedi prima di procedere.');
  if (captures.some((c) => c.captureMode === 'video')) {
    out.push('> Le segnalazioni **video** hanno un log delle azioni (tempo, azione, selettore) e dei fotogrammi chiave:');
    out.push('> usa il log per riprodurre i passi (es. con un test end-to-end) e i fotogrammi per vedere cosa succede.');
  }
  out.push('');
  if (opts.note && opts.note.trim()) {
    out.push('## Note generali');
    out.push('');
    out.push(opts.note.trim());
    out.push('');
  }
  out.push('## Riepilogo');
  out.push('');
  out.push(`- Segnalazioni: **${captures.length}**`);
  out.push(`- Pagine coinvolte: ${pages.length}`);
  pages.forEach((u) => out.push(`  - <${u}>`));
  out.push('');
  out.push('| # | Tipo | Pagina | Elemento | Commento |');
  out.push('|---|------|--------|----------|----------|');
  captures.forEach((c, i) => {
    const firstLine = (c.comment || '').split('\n')[0];
    out.push(`| ${i + 1} | ${acCell(c.kind)}${c.captureMode === 'video' ? ' 🎬' : ''} | ${acCell(c.page.title || c.page.url)} | \`${acCell(c.element?.selector || '-').replace(/`/g, "'")}\` | ${acCell(firstLine.length > 80 ? firstLine.slice(0, 80) + '…' : firstLine)} |`);
  });
  out.push('');

  captures.forEach((c, i) => {
    const n = i + 1;
    const p = c.page;
    const s = c.selection.document;
    const v = c.selection.viewport;
    out.push('---');
    out.push('');
    out.push(`## ${n}. [${c.kind}] ${p.title || p.url}`);
    out.push('');
    out.push('### Commento');
    out.push('');
    out.push(acQuote(c.comment));
    out.push('');
    const isVideo = c.captureMode === 'video';
    if (isVideo) {
      acVideoSection(c, i, embed, out);
    } else {
      out.push('### Screenshot');
      out.push('');
      const src = embed ? c.image.dataUrl : imageName(i);
      out.push(`![Segnalazione ${n}](${src})`);
      out.push('');
      out.push(`_${c.image.width}×${c.image.height} px (immagine), area ${s.width}×${s.height} px CSS_`);
      out.push('');
    }
    out.push(isVideo ? '### Pagina (alla fine della registrazione)' : '### Pagina');
    out.push('');
    out.push(`- **URL:** <${p.url}>`);
    out.push(`- **Titolo:** ${p.title || '-'}`);
    out.push(`- **Data cattura:** ${acFormatDate(c.createdAt)}`);
    out.push(`- **Viewport:** ${p.viewport.width}×${p.viewport.height} px, devicePixelRatio ${p.devicePixelRatio}`);
    out.push(`- **Scroll:** x=${p.scroll.x}, y=${p.scroll.y}`);
    if (p.lang) out.push(`- **Lingua:** ${p.lang}`);
    out.push(`- **User agent:** \`${p.userAgent}\``);
    out.push('');
    if (isVideo) return;
    const byElement = c.captureMode === 'element';
    out.push(byElement ? '### Area catturata (bordi dell\'elemento)' : '### Area selezionata');
    out.push('');
    out.push(`- **Modalità:** ${byElement ? 'cattura elemento (scelto con un clic)' : 'cattura area (rettangolo disegnato)'}`);
    out.push(`- **Coordinate documento:** x=${s.x}, y=${s.y}, larghezza=${s.width}, altezza=${s.height}`);
    out.push(`- **Coordinate viewport:** x=${v.x}, y=${v.y}`);
    if (c.clipped) out.push('- **Nota:** l\'elemento è più grande dello schermo, lo screenshot ne mostra solo la parte visibile');
    out.push('');
    if (c.element) {
      const e = c.element;
      out.push(byElement ? '### Elemento HTML (selezionato dall\'utente)' : '### Elemento HTML (il più piccolo che contiene l\'area)');
      out.push('');
      out.push(`- **Selettore CSS:** \`${e.selector}\``);
      out.push(`- **Tag:** \`<${e.tag}>\`${e.id ? ` · **id:** \`${e.id}\`` : ''}${e.classes ? ` · **classi:** \`${e.classes}\`` : ''}`);
      out.push(`- **Box:** x=${e.box.x}, y=${e.box.y}, ${e.box.width}×${e.box.height} px`);
      if (e.text) out.push(`- **Testo:** "${e.text.replace(/\n/g, ' ')}"`);
      out.push('');
      out.push('<details><summary>Estratto HTML</summary>');
      out.push('');
      out.push(acFence(e.html, 'html'));
      out.push('');
      out.push('</details>');
      out.push('');
    }
  });

  return out.join('\n');
}

if (typeof module !== 'undefined') module.exports = { buildMarkdown, acStamp, acFrameName, acVideoName };
