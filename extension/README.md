# Area Capture → Markdown (v0.8.0)

Estensione Chrome (Manifest V3) per selezionare un'area di una pagina, salvarne l'immagine,
aggiungere un commento ed esportare tutto in un file Markdown da passare a un code agent.

## Installazione
1. Estrai lo zip in una cartella.
2. Apri `chrome://extensions`, attiva **Modalità sviluppatore**.
3. **Carica estensione non pacchettizzata** → scegli la cartella `area-capture`.

## Due modalità di cattura
- **Cattura area** (`Alt+Shift+S`): trascini un rettangolo sulla pagina.
- **Cattura elemento** (`Alt+Shift+E`): passando il mouse l'elemento sotto il cursore si evidenzia in arancione
  con tag, classi e dimensioni; `↑` passa all'elemento padre, `↓` torna al figlio, clic (o `Invio`) cattura.
  Il ritaglio segue esattamente i bordi dell'elemento; se è più grande dello schermo viene presa la parte visibile.
  Durante la scelta i clic non arrivano alla pagina (non si attivano pulsanti o link).

## Registrazione video (prova)
- **Registra video** nel popup (o `Alt+Shift+R`) avvia la registrazione della scheda: in basso a sinistra compare
  l'indicatore ● REC con il tempo, il numero di azioni e il pulsante **Stop** (si ferma anche dal popup o con `Alt+Shift+R`).
- Durante la registrazione viene salvato un **log delle azioni**: clic (selettore, testo, coordinate), valori inseriti
  (password e campi tipo carta/IBAN/OTP mascherati), tasti Invio/Esc/Tab, scroll e cambi di pagina, con il tempo.
- Vengono presi fino a 12 **fotogrammi chiave** (inizio, dopo ogni clic con un cerchio rosso sul punto, cambio pagina, fine).
- Allo stop si apre la finestra del commento. Nel .zip: `video/cattura-NN.webm`, `img/cattura-NN-fKK.png` e il log nel .md.
  Nel .md incorporato ci sono fotogrammi e log ma non il video.
- Limiti: formato WebM (niente MP4), durata massima 5 minuti, niente audio. L'indicatore REC compare nel video.
  Se si cambia dominio durante la registrazione il video continua ma il log può fermarsi; in quel caso la cattura
  viene salvata senza commento.

## Uso
1. Clicca l'icona → **Seleziona area** (oppure `Alt+Shift+S`).
2. Trascina sull'area da segnalare (`Esc` annulla).
3. Scegli il tipo (Bug / Modifica / Testo / Nota), scrivi il commento, **Salva cattura** (`Ctrl+Invio`). **Copia immagine** mette il ritaglio negli appunti.
4. Ripeti anche su altre pagine: le catture si accumulano (il numero appare sull'icona).
5. Dal popup: note generali opzionali → **Esporta file** oppure **Invia a Claude Code**.

## Invia a Claude Code
Invece di scaricare lo zip, le catture vanno al server Area Capture (cartella `server/`),
raggiungibile via Tailscale, e Claude Code le legge con il plugin `area-capture`.
Dal server 0.4.0 ogni persona ha un **accesso personale** (token firmato con ruolo e scadenza).

1. **Tester**: l'amministratore ti manda un link come `http://pc-fabio:7777/activate#code=…`.
   Nel popup apri **Collegamento a Claude Code**, incolla il link intero e premi **Collega**.
   Chrome chiede il permesso di contattare solo quell'indirizzo; il link vale una volta sola, per 24 ore.
   Il popup mostra poi con chi sei collegato e fino a quando vale l'accesso.
2. **Admin**: incolla nello stesso campo il JSON `{"url":…,"token":…}` stampato da
   `area-capture-server token create --role admin …`.
3. **Invia a Claude Code** manda tutte le catture con le note generali; l'autore lo ricava il server
   dal token. Con "Svuota le catture dopo l'invio" attivo, la lista si svuota a invio riuscito.
4. In Claude Code: `/area-capture:correggi-segnalazioni`.

Errori: link già usato o scaduto → chiedi un nuovo link; troppi tentativi → riprova tra 15 minuti;
accesso scaduto o revocato → il popup lo segnala e serve un nuovo link. **Scollega** cancella il token salvato.

## Formato immagine
Nel popup scegli PNG (predefinito, senza perdita) o JPG (qualità 90%, file più leggeri). Lo screenshot visibile viene ritagliato su un canvas grande quanto la selezione e convertito nel formato scelto.

## Export
Il file va in `Download/area-capture/`:
- **.zip** (predefinito, consigliato): `segnalazioni_<data>.zip` con `segnalazioni.md` + `img/cattura-01.png` (o `.jpg`).
  Estrailo nella cartella del progetto e passa il .md al code agent: le immagini vengono lette come immagini.
- **.md incorporato**: un solo `segnalazioni_<data>.md` con le immagini in base64 (costa molti più token).

Le immagini sono ridotte a massimo 1568 px sul lato lungo (oltre, i modelli le rimpiccioliscono comunque).

Per ogni cattura il .md contiene: commento, screenshot, URL, titolo, data, viewport,
devicePixelRatio, scroll, user agent, coordinate dell'area, selettore CSS, tag/id/classi,
testo ed estratto HTML dell'elemento più piccolo che contiene l'area, più un'intestazione
con istruzioni per il code agent e una tabella riepilogativa.

## Limiti noti
- Cattura solo la parte visibile della pagina (niente selezioni oltre lo schermo).
- Non funziona su pagine `chrome://`, Chrome Web Store e PDF interni.
- Se in Chrome è attivo "Chiedi dove salvare ogni file", comparirà una finestra per ogni immagine.
