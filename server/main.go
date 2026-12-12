// Area Capture server: riceve le segnalazioni dall'estensione Chrome e le offre a Claude Code via MCP.
//
//	POST /api/reports   (Bearer token)  l'estensione invia un pacchetto di segnalazioni
//	GET  /api/ping      (Bearer token)  verifica indirizzo e token dalle opzioni dell'estensione
//	POST /mcp           (Bearer token)  endpoint MCP "streamable HTTP" per Claude Code
//	GET  /health                        stato, senza token
//
// La configurazione (porta, indirizzo, token, cartella dati) è in un file TOML:
// per default area-capture.toml accanto all'eseguibile, creato al primo avvio.
package main

import (
	"crypto/subtle"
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

const Version = "0.3.1"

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
	cfg   *Config
	token string
	store *Store
	mcp   http.Handler
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *server) authorized(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return false
	}
	given := strings.TrimSpace(h[len("Bearer "):])
	return subtle.ConstantTimeCompare([]byte(given), []byte(s.token)) == 1
}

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
	if r.URL.Path == "/health" {
		writeJSON(w, 200, map[string]any{"ok": true, "name": "area-capture", "version": Version})
		return
	}
	if !s.authorized(r) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeJSON(w, 401, map[string]any{"ok": false, "error": "token mancante o errato"})
		return
	}

	switch {
	case r.URL.Path == "/api/ping" && r.Method == http.MethodGet:
		open := 0
		for _, rep := range s.store.All() {
			for _, it := range rep.Items {
				if it.Status == "open" {
					open++
				}
			}
		}
		host, _ := os.Hostname()
		writeJSON(w, 200, map[string]any{"ok": true, "version": Version, "host": host, "open": open})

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
		rep, err := s.store.Save(in)
		if err != nil {
			logf("! errore: %v", err)
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		from := ""
		if rep.From != "" {
			from = " da " + rep.From
		}
		logf("+ ricevuto report %s con %d segnalazioni%s", rep.ID, len(rep.Items), from)
		writeJSON(w, 201, map[string]any{"ok": true, "id": rep.ID, "count": len(rep.Items)})

	case r.URL.Path == "/mcp":
		s.mcp.ServeHTTP(w, r)

	default:
		writeJSON(w, 404, map[string]any{"ok": false, "error": "non trovato"})
	}
}

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	cfgPath := flag.String("config", defaultConfigPath(), "file di configurazione TOML")
	showVersion := flag.Bool("version", false, "mostra la versione ed esce")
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
	store, err := NewStore(cfg.DataDir)
	if err != nil {
		log.Fatalf("Cartella dati: %v", err)
	}
	token, tokenFrom, err := loadToken(cfg)
	if err != nil {
		log.Fatalf("Token: %v", err)
	}

	mcpServer := newMCPServer(store)
	s := &server{
		cfg: cfg, token: token, store: store,
		mcp: mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer },
			&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}),
	}

	addrs, err := listenAddrs(cfg)
	if err != nil {
		log.Fatal(err)
	}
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
	if strings.Contains(tokenFrom, "token.txt") {
		logf("Token: %s  (da %s)", token, tokenFrom)
	} else {
		logf("Token: (da %s)", tokenFrom)
	}

	printExtensionConfig(addrs, token)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
		logf("Arresto")
	case err := <-errc:
		log.Fatal(err)
	}
}

// printExtensionConfig stampa la riga JSON da incollare nel campo "Configurazione del server"
// del popup dell'estensione: preferisce l'indirizzo Tailscale a quello locale.
func printExtensionConfig(addrs []string, token string) {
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
		url = u
		break
	}
	b, _ := json.Marshal(struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	}{url, token})
	fmt.Println()
	fmt.Println("Configurazione per l'estensione (copia e incolla nel popup):")
	fmt.Println(string(b))
	fmt.Println()
}
