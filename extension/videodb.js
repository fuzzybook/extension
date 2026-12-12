// Archivio dei video registrati (IndexedDB dell'estensione, condiviso da service worker, offscreen e popup).

function acIdb() {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open('area-capture', 1);
    req.onupgradeneeded = () => req.result.createObjectStore('videos');
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
  });
}

async function acIdbRun(mode, fn) {
  const db = await acIdb();
  try {
    return await new Promise((resolve, reject) => {
      const tx = db.transaction('videos', mode);
      const req = fn(tx.objectStore('videos'));
      tx.oncomplete = () => resolve(req?.result);
      tx.onerror = () => reject(tx.error);
      tx.onabort = () => reject(tx.error);
    });
  } finally {
    db.close();
  }
}

const acVideoPut = (id, blob) => acIdbRun('readwrite', (s) => s.put(blob, id));
const acVideoGet = (id) => acIdbRun('readonly', (s) => s.get(id));
const acVideoDelete = (id) => acIdbRun('readwrite', (s) => s.delete(id));
const acVideoKeys = () => acIdbRun('readonly', (s) => s.getAllKeys());
