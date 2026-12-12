// Area Capture server: riceve le segnalazioni dall'estensione Chrome e le offre a Claude Code via MCP.
//
//	POST /api/reports   (Bearer token)  l'estensione invia un pacchetto di segnalazioni
//	GET  /api/ping      (Bearer token)  verifica indirizzo e token dalle opzioni dell'estensione
//	POST /mcp           (Bearer token)  endpoint MCP "streamable HTTP" per Claude Code
//	GET  /health                        stato, senza token
//
//	POST /activate      (pubblico)      scambia un codice di attivazione monouso con il token del tester
//
// Ogni persona ha un token personale firmato (JWT) con ruolo tester o admin: vedi auth.go.
// La configurazione (porta, indirizzo, cartella dati, durata dei token) è in un file TOML:
// per default area-capture.toml accanto all'eseguibile, creato al primo avvio.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const Version = "0.4.0"

func logf(format string, a ...any) { log.Printf(format, a...) }

func defaultConfigPath() string {
	if p := os.Getenv("AC_CONFIG"); p != "" {
		return p
	}
	exe, err := os.Executable()
	if err != nil {
		return "area-capture.toml"
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Join(filepath.Dir(exe), "area-capture.toml")
}

type server struct {
	cfg       *Config
	auth      *Auth
	store     *Store
	mcp       http.Handler
	publicURL string
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func unauthorized(w http.ResponseWriter) {
	// Stessa risposta per token mancante, malformato, scaduto o revocato
	w.Header().Set("WWW-Authenticate", "Bearer")
	writeJSON(w, 401, map[string]any{"ok": false, "error": "token mancante o non valido"})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

const activatePage = `<!DOCTYPE html><html lang="it"><meta charset="utf-8"><title>Area Capture</title>
<body style="font:15px system-ui;max-width:34em;margin:3em auto;padding:0 1em">
<h1 style="font-size:1.3em">Attivazione Area Capture</h1>
<p>Questo è un link di attivazione per l'estensione Chrome <b>Area Capture</b>.</p>
<p>Apri il popup dell'estensione, vai su <b>Collegamento a Claude Code</b> e incolla lì
<b>l'intero link</b>. Il link vale una sola volta e scade dopo 24 ore.</p></body></html>`

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Solo l'estensione (origine chrome-extension://) può chiamare l'API dal browser
	if o := r.Header.Get("Origin"); strings.HasPrefix(o, "chrome-extension://") {
		w.Header().Set("Access-Control-Allow-Origin", o)
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Add("Vary", "Origin")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch r.URL.Path {
	case "/health":
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "/activate":
		s.handleActivate(w, r)
		return
	}

	p, err := s.auth.Authenticate(r)
	if err != nil {
		unauthorized(w)
		return
	}

	switch {
	case r.URL.Path == "/api/ping" && r.Method == http.MethodGet:
		res := map[string]any{"ok": true, "version": Version, "username": p.Username, "role": p.Role}
		if p.Role == RoleAdmin {
			open := 0
			for _, rep := range s.store.All() {
				for _, it := range rep.Items {
					if it.Status == "open" {
						open++
					}
				}
			}
			host, _ := os.Hostname()
			res["host"], res["open"] = host, open
		}
		writeJSON(w, 200, res)

	case r.URL.Path == "/api/reports" && r.Method == http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, int64(s.cfg.MaxBodyMB)<<20)
		in := &incoming{}
		if err := json.NewDecoder(r.Body).Decode(in); err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				writeJSON(w, 413, map[string]any{"ok": false, "error": fmt.Sprintf("pacchetto troppo grande (max %d MB)", s.cfg.MaxBodyMB)})
				return
			}
			writeJSON(w, 400, map[string]any{"ok": false, "error": "JSON non valido"})
			return
		}
		rep, err := s.store.Save(in, p)
		if err != nil {
			logf("! errore nell'invio di %s: %v", p.Username, err)
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		logf("+ ricevuto report %s con %d segnalazioni da %s (%s)", rep.ID, len(rep.Items), p.Username, p.JTI)
		writeJSON(w, 201, map[string]any{"ok": true, "id": rep.ID, "count": len(rep.Items)})

	case r.URL.Path == "/mcp":
		if p.Role != RoleAdmin {
			writeJSON(w, 403, map[string]any{"ok": false, "error": "accesso a Claude Code riservato agli admin"})
			return
		}
		s.mcp.ServeHTTP(w, r)

	default:
		writeJSON(w, 404, map[string]any{"ok": false, "error": "non trovato"})
	}
}

func (s *server) handleActivate(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		// Il codice è dopo "#" e non arriva al server: la pagina spiega solo cosa farne
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(activatePage))
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "metodo non consentito"})
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
		in.Code = ""
	}
	tok, rec, err := s.auth.Activate(in.Code, clientIP(r))
	switch {
	case errors.Is(err, errTooManyAttempts):
		w.Header().Set("Retry-After", fmt.Sprint(int(activateFailWindow.Seconds())))
		writeJSON(w, 429, map[string]any{"ok": false, "error": "troppi tentativi falliti: riprova più tardi"})
	case errors.Is(err, errBadCode):
		writeJSON(w, 400, map[string]any{"ok": false, "error": errBadCode.Error()})
	case err != nil:
		logf("! errore nell'attivazione: %v", err)
		writeJSON(w, 500, map[string]any{"ok": false, "error": "errore interno"})
	default:
		logf("+ attivato l'accesso di %s (%s)", rec.Username, rec.JTI)
		writeJSON(w, 200, map[string]any{"ok": true, "token": tok, "username": rec.Username, "role": rec.Role, "expiresAt": rec.ExpiresAt})
	}
}

// serverURL sceglie l'indirizzo da comunicare: preferisce quello Tailscale a quello locale.
func serverURL(addrs []string) string {
	url := ""
	for _, a := range addrs {
		host, port, err := net.SplitHostPort(a)
		if err != nil {
			continue
		}
		if host == "0.0.0.0" || host == "::" {
			if ip := tailscaleIPv4(); ip != nil {
				host = ip.String()
			} else if h, err := os.Hostname(); err == nil {
				host = h
			}
		}
		u := "http://" + net.JoinHostPort(host, port)
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			if url == "" {
				url = u
			}
			continue
		}
		return u
	}
	return url
}

func openStores(cfg *Config) (*Store, *Auth) {
	store, err := NewStore(cfg.DataDir)
	if err != nil {
		log.Fatalf("Cartella dati: %v", err)
	}
	legacy := ""
	if legacyEnabled() {
		var from string
		legacy, from = loadLegacyToken(cfg)
		if legacy == "" {
			logf("! LEGACY_TOKEN=true ma non trovo nessun vecchio token (AC_TOKEN, token nel TOML o token.txt)")
		} else {
			logf("! ATTENZIONE: il vecchio token condiviso (%s) è accettato come admin perché LEGACY_TOKEN=true. "+
				"Passa ai token personali e togli LEGACY_TOKEN appena puoi.", from)
		}
	} else if t, _ := loadLegacyToken(cfg); t != "" {
		logf("Il vecchio token condiviso non è più accettato (per riattivarlo temporaneamente: LEGACY_TOKEN=true)")
	}
	auth, err := NewAuth(cfg.DataDir, time.Duration(cfg.TokenDays)*24*time.Hour, legacy)
	if err != nil {
		log.Fatalf("Token: %v", err)
	}
	return store, auth
}

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	cfgPath := flag.String("config", defaultConfigPath(), "file di configurazione TOML")
	showVersion := flag.Bool("version", false, "mostra la versione ed esce")
	flag.Usage = usage
	flag.Parse()
	if *showVersion {
		fmt.Println("area-capture-server", Version)
		return
	}

	cfg, created, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("Configurazione: %v", err)
	}
	if created {
		logf("Creato il file di configurazione %s con i valori predefiniti", *cfgPath)
	}

	if args := flag.Args(); len(args) > 0 {
		if args[0] != "token" {
			usage()
			os.Exit(2)
		}
		_, auth := openStores(cfg)
		os.Exit(runTokenCmd(auth, cfg, args[1:]))
	}

	store, auth := openStores(cfg)
	addrs, err := listenAddrs(cfg)
	if err != nil {
		log.Fatal(err)
	}
	s := &server{cfg: cfg, auth: auth, store: store, publicURL: cfg.PublicURL}
	if s.publicURL == "" {
		s.publicURL = serverURL(addrs)
	}
	mcpServer := newMCPServer(store, auth, func() string { return s.publicURL })
	s.mcp = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})

	logf("Area Capture server %s", Version)
	logf("Configurazione: %s", *cfgPath)
	logf("Dati: %s", store.dir)

	errc := make(chan error, len(addrs))
	started := 0
	for _, a := range addrs {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			logf("! impossibile ascoltare su %s: %v", a, err)
			continue
		}
		started++
		hs := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
		go func() { errc <- hs.Serve(ln) }()
		shown := a
		if host, port, _ := net.SplitHostPort(a); host == "0.0.0.0" {
			shown = "0.0.0.0:" + port + " (tutte le interfacce)"
			if ip := tailscaleIPv4(); ip != nil {
				shown += fmt.Sprintf("; indirizzo Tailscale: http://%s:%s", ip, port)
			}
		}
		logf("In ascolto su http://%s  (MCP: /mcp)", shown)
	}
	if started == 0 {
		log.Fatal("Nessun indirizzo disponibile: controlla host e port nel file di configurazione")
	}
	logf("Link di attivazione con base %s; token validi %d giorni", s.publicURL, cfg.TokenDays)
	if !auth.HasActiveAdmin() && auth.legacy == "" {
		exe := filepath.Base(os.Args[0])
		logf("Nessun admin ancora: crealo con  %s token create --role admin --email TUA@EMAIL --username TUONOME", exe)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
		logf("Arresto")
	case err := <-errc:
		log.Fatal(err)
	}
}

func usage() {
	exe := filepath.Base(os.Args[0])
	fmt.Fprintf(os.Stderr, `Uso:
  %[1]s [-config file.toml]                  avvia il server
  %[1]s [-config file.toml] token create --role admin|tester --email E --username U
  %[1]s [-config file.toml] token list
  %[1]s [-config file.toml] token revoke (--jti ID | --email E)
  %[1]s -version
`, exe)
}
