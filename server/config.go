package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Config è il contenuto del file area-capture.toml.
type Config struct {
	// "tailscale" = solo l'IP 100.x di questa macchina, "0.0.0.0" = tutte le interfacce,
	// oppure un IP preciso.
	Host string `toml:"host"`
	Port int    `toml:"port"`
	// Con host = "tailscale" o un IP preciso, ascolta anche su 127.0.0.1.
	Localhost bool `toml:"localhost"`
	// Token condiviso. Vuoto = generato e salvato in <data_dir>/token.txt.
	// La variabile d'ambiente AC_TOKEN, se impostata, ha la precedenza.
	Token   string `toml:"token"`
	DataDir string `toml:"data_dir"`
	// Dimensione massima di un invio, in MB (le registrazioni video sono grandi).
	MaxBodyMB int `toml:"max_body_mb"`
	// Secondi di attesa dell'IP Tailscale all'avvio (utile se il server parte prima di Tailscale).
	TailscaleWait int `toml:"tailscale_wait"`
	// Durata dei token personali in giorni (AC_TOKEN_DAYS ha la precedenza).
	TokenDays int `toml:"token_days"`
	// Indirizzo base dei link di attivazione, es. "http://pc-fabio:7777" (PUBLIC_URL ha la precedenza).
	// Vuoto = indirizzo Tailscale (o locale) su cui ascolta il server. Mai preso dalla richiesta.
	PublicURL string `toml:"public_url"`
}

const defaultConfig = `# Configurazione del server Area Capture
# Modifica e riavvia il server per applicare.

# Dove ascoltare:
#   "tailscale"  solo sull'indirizzo Tailscale (100.x) di questa macchina  (consigliato)
#   "0.0.0.0"    su tutte le interfacce (rete locale compresa: il token resta obbligatorio)
#   "100.101.102.103" o un altro IP preciso
host = "tailscale"

# Porta TCP
port = 7777

# Con host = "tailscale" o un IP preciso, ascolta anche su 127.0.0.1
localhost = true

# Durata dei token personali, in giorni (variabile AC_TOKEN_DAYS)
token_days = 60

# Indirizzo base dei link di attivazione per i tester, es. "http://pc-fabio:7777"
# (variabile PUBLIC_URL). Vuoto = l'indirizzo Tailscale su cui ascolta il server.
public_url = ""

# VECCHIO token condiviso (prima della 0.4). Viene accettato, come admin, solo se avvii
# il server con la variabile d'ambiente LEGACY_TOKEN=true. Vuoto = <data_dir>/token.txt
# (la variabile AC_TOKEN, se presente, ha la precedenza)
token = ""

# Cartella delle segnalazioni ("~" = cartella home)
data_dir = "~/.area-capture"

# Dimensione massima di un invio in MB (i video WebM occupano spazio)
max_body_mb = 250

# Secondi di attesa dell'indirizzo Tailscale all'avvio
tailscale_wait = 60
`

// loadConfig legge il file TOML; se non esiste lo crea con i valori predefiniti.
func loadConfig(path string) (*Config, bool, error) {
	created := false
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, false, err
		}
		if err := os.WriteFile(path, []byte(defaultConfig), 0o644); err != nil {
			return nil, false, fmt.Errorf("impossibile creare %s: %w", path, err)
		}
		created = true
	}
	cfg := &Config{}
	// Prima i valori predefiniti, poi quelli del file
	if _, err := toml.Decode(defaultConfig, cfg); err != nil {
		return nil, false, err
	}
	md, err := toml.DecodeFile(path, cfg)
	if err != nil {
		return nil, false, fmt.Errorf("errore in %s: %w", path, err)
	}
	if und := md.Undecoded(); len(und) > 0 {
		return nil, false, fmt.Errorf("chiave sconosciuta in %s: %v", path, und)
	}
	cfg.Host = strings.TrimSpace(cfg.Host)
	if cfg.Host == "" {
		cfg.Host = "tailscale"
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		return nil, false, fmt.Errorf("porta non valida in %s: %d", path, cfg.Port)
	}
	if cfg.Host != "tailscale" && net.ParseIP(cfg.Host) == nil {
		return nil, false, fmt.Errorf("host non valido in %s: %q (usa \"tailscale\", \"0.0.0.0\" o un IP)", path, cfg.Host)
	}
	if cfg.MaxBodyMB <= 0 {
		cfg.MaxBodyMB = 250
	}
	if v := strings.TrimSpace(os.Getenv("AC_TOKEN_DAYS")); v != "" {
		d, err := strconv.Atoi(v)
		if err != nil {
			return nil, false, fmt.Errorf("AC_TOKEN_DAYS non valido: %q", v)
		}
		cfg.TokenDays = d
	}
	if cfg.TokenDays <= 0 || cfg.TokenDays > 3650 {
		return nil, false, fmt.Errorf("durata dei token non valida: %d giorni", cfg.TokenDays)
	}
	if v := strings.TrimSpace(os.Getenv("PUBLIC_URL")); v != "" {
		cfg.PublicURL = v
	}
	cfg.PublicURL = strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/")
	if cfg.PublicURL != "" {
		u, err := url.Parse(cfg.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, false, fmt.Errorf("public_url / PUBLIC_URL non valido: %q", cfg.PublicURL)
		}
	}
	cfg.DataDir = expandHome(cfg.DataDir)
	if !filepath.IsAbs(cfg.DataDir) {
		// Percorso relativo: rispetto alla cartella del file di configurazione
		cfg.DataDir = filepath.Join(filepath.Dir(path), cfg.DataDir)
	}
	if abs, err := filepath.Abs(cfg.DataDir); err == nil {
		cfg.DataDir = abs
	}
	return cfg, created, nil
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[1:])
		}
	}
	return p
}

// legacyEnabled dice se il vecchio token condiviso è ancora ammesso (solo con LEGACY_TOKEN=true).
func legacyEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("LEGACY_TOKEN")))
	return v == "true" || v == "1" || v == "yes"
}

// loadLegacyToken legge il vecchio token condiviso (AC_TOKEN, poi token nel TOML, poi token.txt).
// Non ne genera più uno nuovo.
func loadLegacyToken(cfg *Config) (string, string) {
	if t := strings.TrimSpace(os.Getenv("AC_TOKEN")); t != "" {
		return t, "variabile AC_TOKEN"
	}
	if t := strings.TrimSpace(cfg.Token); t != "" {
		return t, "file di configurazione"
	}
	file := filepath.Join(cfg.DataDir, "token.txt")
	if b, err := os.ReadFile(file); err == nil && strings.TrimSpace(string(b)) != "" {
		return strings.TrimSpace(string(b)), file
	}
	return "", ""
}

// tailscaleIPv4 cerca un indirizzo nel blocco CGNAT 100.64.0.0/10 usato da Tailscale.
func tailscaleIPv4() net.IP {
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip4 := ipn.IP.To4(); ip4 != nil && cgnat.Contains(ip4) {
				return ip4
			}
		}
	}
	return nil
}

func waitTailscale(seconds int) net.IP {
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	warned := false
	for {
		if ip := tailscaleIPv4(); ip != nil {
			return ip
		}
		if time.Now().After(deadline) {
			return nil
		}
		if !warned {
			logf("In attesa dell'indirizzo Tailscale (max %d s)…", seconds)
			warned = true
		}
		time.Sleep(2 * time.Second)
	}
}

// listenAddrs restituisce gli indirizzi host:porta su cui ascoltare.
func listenAddrs(cfg *Config) ([]string, error) {
	var hosts []string
	switch cfg.Host {
	case "tailscale":
		ip := waitTailscale(cfg.TailscaleWait)
		if ip == nil {
			if !cfg.Localhost {
				return nil, errors.New("nessun indirizzo Tailscale (100.x) trovato: Tailscale è connesso? In alternativa usa host = \"0.0.0.0\"")
			}
			logf("! Nessun indirizzo Tailscale (100.x) trovato: Tailscale è connesso? Ascolto solo su 127.0.0.1.")
		} else {
			hosts = append(hosts, ip.String())
		}
	default:
		hosts = append(hosts, cfg.Host)
	}
	ip := net.ParseIP(hosts0(hosts))
	if cfg.Localhost && (ip == nil || !ip.IsUnspecified()) && !contains(hosts, "127.0.0.1") {
		hosts = append(hosts, "127.0.0.1")
	}
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, net.JoinHostPort(h, fmt.Sprint(cfg.Port)))
	}
	return out, nil
}

func hosts0(h []string) string {
	if len(h) == 0 {
		return ""
	}
	return h[0]
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
