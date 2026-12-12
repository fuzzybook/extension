// Documento offscreen: registra la scheda (tabCapture → MediaRecorder WebM), raccoglie il log
// delle interazioni inviato dal content script e prende i fotogrammi chiave.

const MAX_FRAMES = 12;
const FRAME_MAX_SIDE = 1280;
const MAX_DURATION_MS = 5 * 60 * 1000;

let rec = null; // stato della registrazione in corso

function pickMime() {
  for (const m of ['video/webm;codecs=vp9', 'video/webm;codecs=vp8', 'video/webm']) {
    if (MediaRecorder.isTypeSupported(m)) return m;
  }
  return '';
}

function blobToDataUrl(blob) {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(r.result);
    r.onerror = () => reject(r.error);
    r.readAsDataURL(blob);
  });
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function start({ streamId, format, width, height }) {
  if (rec) throw new Error('registrazione già in corso');
  // Stessa proporzione della scheda, per evitare bande nere (max 1920 px di lato lungo)
  let w = width || 1280, h = height || 720;
  const k = Math.min(1, 1920 / Math.max(w, h));
  w = Math.round(w * k); h = Math.round(h * k);
  const stream = await navigator.mediaDevices.getUserMedia({
    audio: false,
    video: {
      mandatory: {
        chromeMediaSource: 'tab',
        chromeMediaSourceId: streamId,
        minWidth: w, maxWidth: w,
        minHeight: h, maxHeight: h,
        maxFrameRate: 30
      }
    }
  });
  const video = document.getElementById('live');
  video.srcObject = stream;
  await video.play().catch(() => {});

  const mimeType = pickMime();
  const recorder = new MediaRecorder(stream, { mimeType, videoBitsPerSecond: 1_500_000 });
  const chunks = [];
  recorder.ondataavailable = (e) => { if (e.data?.size) chunks.push(e.data); };
  recorder.start(1000);

  rec = {
    stream, video, recorder, chunks, mimeType: mimeType || 'video/webm',
    startedAt: Date.now(), format: format === 'jpg' ? 'jpg' : 'png',
    events: [], frames: [], lastClickFrame: 0,
    timer: setTimeout(() => chrome.runtime.sendMessage({ type: 'AC_REC_STOP', reason: 'durata massima' }).catch(() => {}), MAX_DURATION_MS)
  };
  // Primo fotogramma, appena il video ha un'immagine
  setTimeout(() => grabFrame('inizio registrazione'), 600);
  return { ok: true, startedAt: rec.startedAt };
}

async function grabFrame(label, mark) {
  if (!rec) return;
  if (rec.frames.length >= MAX_FRAMES && label !== 'fine registrazione') return;
  const v = rec.video;
  if (!v.videoWidth) return;
  const k = Math.min(1, FRAME_MAX_SIDE / Math.max(v.videoWidth, v.videoHeight));
  const c = document.createElement('canvas');
  c.width = Math.round(v.videoWidth * k);
  c.height = Math.round(v.videoHeight * k);
  const ctx = c.getContext('2d');
  ctx.drawImage(v, 0, 0, c.width, c.height);
  if (mark && mark.vw) {
    // Cerchio rosso nel punto del clic (coordinate viewport → fotogramma)
    // Se il video avesse bande nere, la pagina è centrata e scalata in proporzione
    const vh = mark.vh || mark.vw * c.height / c.width;
    const s = Math.min(c.width / mark.vw, c.height / vh);
    const ox = (c.width - mark.vw * s) / 2;
    const oy = (c.height - vh * s) / 2;
    const px = ox + mark.x * s, py = oy + mark.y * s;
    ctx.lineWidth = 3;
    ctx.strokeStyle = '#ef4444';
    ctx.beginPath();
    ctx.arc(px, py, 16, 0, Math.PI * 2);
    ctx.stroke();
    ctx.fillStyle = 'rgba(239,68,68,.35)';
    ctx.beginPath();
    ctx.arc(px, py, 5, 0, Math.PI * 2);
    ctx.fill();
  }
  const jpg = rec.format === 'jpg';
  const mime = jpg ? 'image/jpeg' : 'image/png';
  const blob = await new Promise((r) => c.toBlob(r, mime, jpg ? 0.85 : undefined));
  const frame = {
    t: Date.now() - rec.startedAt,
    label,
    dataUrl: await blobToDataUrl(blob),
    mime,
    ext: jpg ? 'jpg' : 'png',
    width: c.width,
    height: c.height
  };
  if (label === 'fine registrazione' && rec.frames.length >= MAX_FRAMES) rec.frames[rec.frames.length - 1] = frame;
  else rec.frames.push(frame);
}

function onEvent(ev) {
  if (!rec) return;
  const e = { ...ev, t: Math.max(0, (ev.ts || Date.now()) - rec.startedAt) };
  delete e.ts;
  rec.events.push(e);
  if (rec.events.length > 2000) rec.events.shift();
  if (e.type === 'click' && e.t - rec.lastClickFrame > 1200) {
    rec.lastClickFrame = e.t;
    e.frame = true;
    // Aspetta che la pagina reagisca al clic
    setTimeout(() => grabFrame(`dopo clic su ${e.selector || e.tag || 'elemento'}`, { x: e.x, y: e.y, vw: e.vw, vh: e.vh }), 450);
  } else if (e.type === 'navigazione') {
    setTimeout(() => grabFrame(`pagina ${e.url || ''}`), 900);
  }
}

async function stop() {
  if (!rec) throw new Error('nessuna registrazione in corso');
  const r = rec;
  clearTimeout(r.timer);
  await grabFrame('fine registrazione');
  const done = new Promise((resolve) => { r.recorder.onstop = resolve; });
  r.recorder.stop();
  await done;
  r.stream.getTracks().forEach((t) => t.stop());
  rec = null;
  const blob = new Blob(r.chunks, { type: r.mimeType.split(';')[0] });
  const videoId = 'video-' + crypto.randomUUID();
  await acVideoPut(videoId, blob);
  return {
    ok: true,
    video: {
      id: videoId,
      mime: blob.type,
      ext: 'webm',
      size: blob.size,
      durationMs: Date.now() - r.startedAt,
      width: r.video.videoWidth,
      height: r.video.videoHeight,
      startedAt: new Date(r.startedAt).toISOString()
    },
    frames: r.frames.sort((a, b) => a.t - b.t),
    events: r.events
  };
}

chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
  if (msg?.target !== 'offscreen') return false;
  if (msg.type === 'REC_EVENT') { onEvent(msg.event); return false; }
  const job = msg.type === 'REC_START' ? start(msg)
    : msg.type === 'REC_STOP' ? stop()
    : msg.type === 'REC_STATUS' ? Promise.resolve({ ok: true, recording: !!rec })
    : Promise.resolve({ ok: false, error: 'comando sconosciuto' });
  job.then(sendResponse).catch((e) => sendResponse({ ok: false, error: String(e?.message || e) }));
  return true;
});
