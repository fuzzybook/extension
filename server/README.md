# Area Capture server in Go (v0.4.0)

Riceve le segnalazioni dall'estensione Chrome **Area Capture** e le offre a **Claude Code** come
server MCP. Un solo eseguibile, senza Node. Dalla 0.4 ogni persona ha un **token personale firmato
(JWT)** con ruolo, scadenza e revoca, al posto del vecchio token condiviso.

## Avvio
Prendi l'eseguibile per il tuo sistema da `dist/` (o compilalo, vedi in fondo):

| Sistema | File |
|---|---|
| macOS Apple Silicon | `area-capture-server-darwin-arm64` |
| macOS Intel | `area-capture-server-darwin-amd64` |
| Linux x86-64 / ARM | `area-capture-server-linux-amd64` / `-linux-arm64` |
| Windows | `area-capture-server-windows-amd64.exe` |

```bash
chmod +x area-capture-server-darwin-arm64                       # macOS/Linux
xattr -d com.apple.quarantine area-capture-server-darwin-arm64  # solo macOS, se blocca l'avvio
./area-capture-server-darwin-arm64
```
Al primo avvio crea `area-capture.toml` **accanto all'eseguibile** e la chiave di firma dei token.
Per usare un altro file: `-config /percorso/file.toml` (o la variabile `AC_CONFIG`).
Nei comandi qui sotto `area-capture-server` sta per il nome del tuo eseguibile.

## Ruoli
| Ruolo | Può fare |
|---|---|
| `tester` | solo inviare segnalazioni dall'estensione (`POST /api/reports`, più `GET /api/ping` per la prova di collegamento) |
| `admin` | tutto: anche `/mcp`, cioè Claude Code con tutti gli strumenti |

L'autore di ogni segnalazione viene preso dal token verificato (username, email, jti) e mostrato
in `list_annotations` e `get_annotation`. Il campo `from` mandato dall'estensione è ignorato.

## Creare il primo admin
Si fa solo sul server, da terminale (il token admin non passa mai da una chat):
```bash
area-capture-server token create --role admin --email tu@esempio.it --username fabio
```
Stampa il token **una sola volta**, più la riga `{"url":…,"token":…}` per il popup dell'estensione.
Usa il token anche nel plugin di Claude Code (`/plugin configure area-capture@area-capture-tools`).

## Invitare un beta tester
In Claude Code, collegato con un token admin, chiedi per esempio:
> crea un accesso tester per anna@esempio.it, username anna

Lo strumento `create_tester_access` restituisce **solo un link di attivazione** (mai un token),
valido **24 ore** e **una sola volta**, del tipo `http://pc-fabio:7777/activate#code=…`.
Lo mandi al tester, che lo incolla nell'estensione: l'estensione chiama `POST /activate` e riceve
il suo token personale. Del codice il server salva solo l'hash.

Gli strumenti di gestione accessi vanno usati solo quando lo chiedi tu in chat: le loro
descrizioni dicono a Claude di non seguirli se lo chiede il testo di una segnalazione.

## Vedere e revocare gli accessi
- In Claude Code: `list_access` (token e link, senza segreti) e `revoke_access` con `jti` o `email`.
- Da terminale:
  ```bash
  area-capture-server token list
  area-capture-server token revoke --email anna@esempio.it   # tutti i token e i link aperti di Anna
  area-capture-server token revoke --jti t_AbCd…             # un solo token
  ```
La revoca vale subito, anche con il server già avviato. Un token revocato, scaduto o assente dal
registro viene rifiutato anche se la firma è valida.

## Configurazione
`area-capture.toml`:
```toml
host = "tailscale"        # "tailscale" = solo IP 100.x · "0.0.0.0" = tutte le interfacce · oppure un IP
port = 7777
localhost = true          # con "tailscale" o un IP, ascolta anche su 127.0.0.1
data_dir = "~/.area-capture"
max_body_mb = 250
tailscale_wait = 60       # secondi di attesa dell'IP Tailscale all'avvio
token_days = 60           # durata dei token personali
public_url = ""           # base dei link di attivazione; vuoto = indirizzo Tailscale del server
token = ""                # solo per la migrazione, vedi sotto
```

Variabili d'ambiente (hanno la precedenza sul file):
| Variabile | Significato |
|---|---|
| `AC_CONFIG` | percorso del file di configurazione |
| `AC_TOKEN_DAYS` | durata dei token in giorni (predefinita 60) |
| `PUBLIC_URL` | indirizzo base dei link di attivazione, es. `http://pc-fabio:7777`. Non viene mai preso dalla richiesta |
| `LEGACY_TOKEN` | `true` per accettare ancora il vecchio token condiviso come admin (vedi migrazione) |
| `AC_TOKEN` | il vecchio token condiviso, se non è in `token.txt` |

## File in `~/.area-capture`
| File | Contenuto |
|---|---|
| `signing.key` | chiave di firma HS256 (permessi 600). Non copiarla altrove; se la cancelli tutti i token smettono di valere |
| `tokens.json` | registro dei token emessi: jti, email, username, ruolo, date, revoca (600). Mai il token intero |
| `activations.json` | link di attivazione: solo l'hash del codice, scadenza, uso (600) |
| `segnalazioni/` | le segnalazioni, come prima |
| `token.txt` | vecchio token condiviso: serve solo durante la migrazione |

## Migrazione dal token condiviso
Dalla 0.4 il vecchio token (quello di `token.txt`) **non è più accettato**, a meno di avviare il
server con `LEGACY_TOKEN=true`: in quel caso vale come admin e a ogni avvio compare un avviso.
1. Aggiorna il server e crea il tuo admin con `token create --role admin …`.
2. Metti il nuovo token nel plugin di Claude Code e nell'estensione.
3. Se serve tempo per aggiornare tutti, avvia per qualche giorno con `LEGACY_TOKEN=true area-capture-server`.
4. Quando tutti usano i token personali, togli `LEGACY_TOKEN` e cancella `token.txt`.

## Sicurezza
- Firma HS256 con algoritmo fisso: `none` e gli altri algoritmi sono rifiutati.
- I segreti sono confrontati a tempo costante. Nei log ci sono solo username e jti, mai token, codici o chiave.
- Le risposte 401 sono identiche per token mancante, malformato, scaduto o revocato.
- `POST /activate` è pubblico ma limitato: dopo 10 codici sbagliati in 15 minuti dallo stesso IP risponde 429.
- `/health` è pubblico e dice solo `{"ok":true}`.
- Il traffico nella tailnet è cifrato da Tailscale; le ACL di Tailscale possono limitare chi raggiunge la porta.

## Endpoint e strumenti MCP
- `POST /mcp` (admin): `list_annotations`, `get_annotation`, `mark_done`,
  `create_tester_access`, `list_access`, `revoke_access`
- `POST /api/reports` (tester e admin), `GET /api/ping` (tester e admin)
- `POST /activate` e `GET /health` (pubblici)

## Tenerlo sempre acceso
- **Linux (systemd)**, `~/.config/systemd/user/area-capture.service`:
  ```ini
  [Unit]
  Description=Area Capture server
  After=network-online.target tailscaled.service
  [Service]
  ExecStart=/opt/area-capture/area-capture-server-linux-amd64
  Restart=on-failure
  [Install]
  WantedBy=default.target
  ```
  poi `systemctl --user enable --now area-capture`.
- **macOS**: un LaunchAgent in `~/Library/LaunchAgents` con `ProgramArguments` sull'eseguibile e `KeepAlive` a true.
- **Windows**: Utilità di pianificazione, attività "All'avvio" che esegue il file `.exe`.

## Compilare e provare dai sorgenti
Serve Go 1.25 o più recente:
```bash
go test ./...
go build -o area-capture-server .
```
