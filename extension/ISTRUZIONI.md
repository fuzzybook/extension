# Area Capture → Claude Code via Tailscale

Tre pezzi:
1. **Estensione Chrome v0.5** (`estensione/area-capture/`): nuovo pulsante **Invia a Claude Code**.
2. **Server** (`claude-code/area-capture-server/`): riceve le catture e le offre a Claude Code via MCP.
3. **Plugin Claude Code** (`claude-code/area-capture-marketplace/`): collega Claude Code al server
   e aggiunge `/area-capture:correggi-segnalazioni`.

```
Chrome (qualsiasi PC della tailnet) ──POST──▶ server :7777 ◀──MCP── Claude Code (qualsiasi PC della tailnet)
```

## 1. Tailscale
Installa Tailscale su ogni macchina coinvolta (quella del server, quelle con Chrome e quelle con
Claude Code) ed entra nella stessa tailnet. Con MagicDNS attivo puoi usare il nome macchina,
es. `http://pc-fabio:7777`, invece dell'IP 100.x.

## 2. Server (sulla macchina che deve tenere le segnalazioni)
Usa il server in Go (`area-capture-server-go.zip`): un solo eseguibile, senza Node.
```bash
unzip area-capture-server-go.zip && cd area-capture-server-go/dist
./area-capture-server-darwin-arm64      # o il file per il tuo sistema
```
Al primo avvio crea `area-capture.toml` accanto all'eseguibile (porta, `host = "tailscale"` o
`"0.0.0.0"`, token) e stampa l'indirizzo e il **token** (salvato in `~/.area-capture/token.txt`).
Dettagli e avvio automatico nel README del server. Il vecchio server Node (`area-capture-server/`)
funziona ancora e usa gli stessi dati.

## 3. Estensione
Ricarica l'estensione dalla cartella `area-capture` v0.5 (`chrome://extensions` → aggiorna).
Nel popup: **Collegamento a Claude Code** → incolla nel campo **Configurazione del server** la riga JSON `{"url":"…","token":"…"}` che il server stampa all'avvio → **Salva e prova**.
Poi, dopo le catture: **Invia a Claude Code**.

## 4. Plugin Claude Code (su ogni macchina dove usi Claude Code)
Estrai `area-capture-marketplace.zip`, poi dentro Claude Code:
```
/plugin marketplace add /percorso/area-capture-marketplace
/plugin install area-capture@area-capture-tools
```
Claude Code chiede l'indirizzo del server e il token (il token resta nel portachiavi di sistema).
Da shell, in alternativa:
```bash
claude plugin marketplace add /percorso/area-capture-marketplace
claude plugin install area-capture@area-capture-tools --config server_url=http://pc-fabio:7777 --config token=IL_TOKEN
```
Verifica con `/mcp`: deve comparire `plugin:area-capture:segnalazioni` collegato.

## 5. Uso
Nella cartella del progetto da correggere:
```
/area-capture:correggi-segnalazioni                 tutte le aperte
/area-capture:correggi-segnalazioni localhost:3000  solo quelle di un URL
/area-capture:correggi-segnalazioni 2026-12-11_191905-48c3#2
```
Claude guarda lo screenshot, trova il componente, corregge e chiama `mark_done` con una nota.
Puoi anche chiederlo a parole: "guarda le segnalazioni aperte".

## Note
- `http://` va bene dentro la tailnet: il traffico è già cifrato da Tailscale.
- Se il plugin finisce su GitHub, gli altri lo installano con `/plugin marketplace add utente/repo`.
