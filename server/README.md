# Area Capture server in Go (v0.3.1)

Riscrittura in Go del server Node: stesso comportamento, stessi endpoint, stessi strumenti MCP
e stesso formato dei dati, quindi le segnalazioni già ricevute dal server Node restano valide.
È un solo eseguibile, senza Node né `npm install`.

## Avvio
Prendi l'eseguibile per il tuo sistema da `dist/`:

| Sistema | File |
|---|---|
| macOS Apple Silicon | `area-capture-server-darwin-arm64` |
| macOS Intel | `area-capture-server-darwin-amd64` |
| Linux x86-64 / ARM | `area-capture-server-linux-amd64` / `-linux-arm64` |
| Windows | `area-capture-server-windows-amd64.exe` |

```bash
chmod +x area-capture-server-darwin-arm64          # macOS/Linux
xattr -d com.apple.quarantine area-capture-server-darwin-arm64   # solo macOS, se blocca l'avvio
./area-capture-server-darwin-arm64
```

Al primo avvio crea `area-capture.toml` **accanto all'eseguibile** e stampa il token
(salvato in `~/.area-capture/token.txt`). A ogni avvio stampa anche la riga da incollare nel campo
**Configurazione del server** del popup dell'estensione, per esempio
`{"url":"http://100.101.102.103:7777","token":"…"}`. Per usare un altro file: `-config /percorso/file.toml`
(oppure la variabile `AC_CONFIG`).

## Configurazione (area-capture.toml)
```toml
host = "tailscale"        # "tailscale" = solo IP 100.x · "0.0.0.0" = tutte le interfacce · oppure un IP
port = 7777
localhost = true          # con "tailscale" o un IP, ascolta anche su 127.0.0.1
token = ""                # vuoto = generato in <data_dir>/token.txt; AC_TOKEN ha la precedenza
data_dir = "~/.area-capture"
max_body_mb = 250
tailscale_wait = 60       # secondi di attesa dell'IP Tailscale all'avvio
```
- Con `host = "tailscale"` il server cerca l'indirizzo 100.x di questa macchina. Se Tailscale non
  è ancora connesso aspetta fino a `tailscale_wait` secondi (utile quando parte all'avvio del PC).
- Con `host = "0.0.0.0"` ascolta su tutte le interfacce, rete locale compresa. Il token resta
  obbligatorio e all'avvio viene stampato anche l'indirizzo Tailscale da usare.
- Una chiave scritta male (es. `porta`) blocca l'avvio con un errore chiaro.

## Endpoint e strumenti MCP
Identici al server Node: `POST /mcp`, `POST /api/reports`, `GET /api/ping`, `GET /health`;
strumenti `list_annotations`, `get_annotation` (screenshot o fino a 8 fotogrammi dei video), `mark_done`.
L'estensione e il plugin di Claude Code non cambiano: punta solo indirizzo e porta giusti.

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

## Compilare dai sorgenti
Serve Go 1.25 o più recente:
```bash
go build -o area-capture-server .
```
