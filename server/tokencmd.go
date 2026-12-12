package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
)

// cliServerURL stima l'indirizzo del server senza aspettare Tailscale (per la riga dell'estensione).
func cliServerURL(cfg *Config) string {
	if cfg.PublicURL != "" {
		return cfg.PublicURL
	}
	host := cfg.Host
	if host == "tailscale" || host == "0.0.0.0" || host == "::" {
		if ip := tailscaleIPv4(); ip != nil {
			host = ip.String()
		} else if host == "tailscale" {
			host = "127.0.0.1"
		} else if h, err := os.Hostname(); err == nil {
			host = h
		}
	}
	return "http://" + net.JoinHostPort(host, fmt.Sprint(cfg.Port))
}

// runTokenCmd gestisce i sottocomandi "token create|list|revoke". Gira sul server, dove sta la chiave:
// è l'unico modo per creare un token admin. Il token viene stampato una volta sola sul terminale.
func runTokenCmd(auth *Auth, cfg *Config, args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("token create", flag.ContinueOnError)
		role := fs.String("role", "", "admin o tester")
		email := fs.String("email", "", "email della persona")
		username := fs.String("username", "", "nome breve della persona")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		tok, rec, err := auth.CreateToken(*email, *username, *role)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Errore:", err)
			return 1
		}
		fmt.Printf("Creato token %s per %s <%s>, ruolo %s, scade il %s.\n", rec.JTI, rec.Username, rec.Email, rec.Role, rec.ExpiresAt[:10])
		fmt.Println("Copialo ora: non verrà più mostrato.")
		fmt.Println()
		fmt.Println(tok)
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		enc.Encode(struct {
			URL   string `json:"url"`
			Token string `json:"token"`
		}{cliServerURL(cfg), tok})
		fmt.Println()
		fmt.Println("Riga per il popup dell'estensione (controlla l'indirizzo):")
		fmt.Print(b.String())
		return 0
	case "list":
		toks, acts, err := auth.AccessList()
		if err != nil {
			fmt.Fprintln(os.Stderr, "Errore:", err)
			return 1
		}
		fmt.Print(accessReport(auth, toks, acts))
		return 0
	case "revoke":
		fs := flag.NewFlagSet("token revoke", flag.ContinueOnError)
		jti := fs.String("jti", "", "id del token")
		email := fs.String("email", "", "revoca tutti i token e i link di questa email")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		nt, na, err := auth.Revoke(*jti, *email)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Errore:", err)
			return 1
		}
		fmt.Printf("Revocati %d token e %d link di attivazione. Il server in esecuzione li rifiuta subito.\n", nt, na)
		return 0
	default:
		usage()
		return 2
	}
}
