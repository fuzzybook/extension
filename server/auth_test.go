package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------- impianto di prova ----------

type env struct {
	t     *testing.T
	dir   string
	auth  *Auth
	store *Store
	srv   *server
	http  *httptest.Server
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := NewAuth(dir, 60*24*time.Hour, "")
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, dir: dir, auth: auth, store: store}
	e.srv = &server{cfg: &Config{MaxBodyMB: 5, TokenDays: 60}, auth: auth, store: store, publicURL: "http://pc-test:7777"}
	mcpServer := newMCPServer(store, auth, func() string { return e.srv.publicURL })
	e.srv.mcp = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	e.http = httptest.NewServer(e.srv)
	t.Cleanup(e.http.Close)
	return e
}

func (e *env) token(role, email, user string) string {
	e.t.Helper()
	tok, _, err := e.auth.CreateToken(email, user, role)
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

func (e *env) do(method, path, token string, body any) (int, map[string]any, string) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.http.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var m map[string]any
	json.Unmarshal(raw, &m)
	return res.StatusCode, m, string(raw)
}

// pacchetto minimo dell'estensione, con un "from" falso che deve essere ignorato
func reportBody() map[string]any {
	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfinto"))
	return map[string]any{
		"from": "impostore",
		"note": "nota",
		"captures": []any{map[string]any{
			"kind": "Bug", "comment": "bottone storto",
			"page":  map[string]any{"url": "http://localhost:3000/", "title": "Home"},
			"image": map[string]any{"dataUrl": png, "width": 10, "height": 10},
		}},
	}
}

func mcpInit() map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
		"protocolVersion": "2025-03-26", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"},
	}}
}

// client MCP vero (go-sdk) con il token nell'header
type bearer struct {
	tok string
	rt  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.tok)
	return b.rt.RoundTrip(r)
}

func (e *env) mcpSession(tok string) *mcp.ClientSession {
	e.t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	tr := &mcp.StreamableClientTransport{Endpoint: e.http.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{tok, http.DefaultTransport}}}
	cs, err := c.Connect(context.Background(), tr, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { cs.Close() })
	return cs
}

func callText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

// ---------- token ----------

func TestTokenValido(t *testing.T) {
	e := newEnv(t)
	tok := e.token(RoleTester, "Anna@Example.com", "anna")
	p, err := e.auth.Verify(tok)
	if err != nil || p.Username != "anna" || p.Role != RoleTester || p.Email != "anna@example.com" {
		t.Fatalf("token valido rifiutato: %v %+v", err, p)
	}
}

func TestTokenScaduto(t *testing.T) {
	e := newEnv(t)
	e.auth.now = func() time.Time { return time.Now().Add(-61 * 24 * time.Hour) }
	tok := e.token(RoleAdmin, "a@example.com", "a")
	e.auth.now = time.Now
	if _, err := e.auth.Verify(tok); err == nil {
		t.Fatal("token scaduto accettato")
	}
}

func TestFirmaSbagliata(t *testing.T) {
	e := newEnv(t)
	good := e.token(RoleAdmin, "a@example.com", "a")
	// stessi claim, chiave diversa
	claims := &Claims{}
	jwt.ParseWithClaims(good, claims, func(*jwt.Token) (any, error) { return e.auth.key, nil })
	bad, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("un'altra chiave di almeno 32 byte!!"))
	if _, err := e.auth.Verify(bad); err == nil {
		t.Fatal("firma sbagliata accettata")
	}
	// token manomesso: ruolo cambiato nel payload
	parts := strings.Split(good, ".")
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	payload = bytes.Replace(payload, []byte(`"admin"`), []byte(`"tester"`), 1)
	parts[1] = base64.RawURLEncoding.EncodeToString(payload)
	if _, err := e.auth.Verify(strings.Join(parts, ".")); err == nil {
		t.Fatal("token manomesso accettato")
	}
}

func TestAlgoritmoNone(t *testing.T) {
	e := newEnv(t)
	good := e.token(RoleAdmin, "a@example.com", "a")
	claims := &Claims{}
	jwt.ParseWithClaims(good, claims, func(*jwt.Token) (any, error) { return e.auth.key, nil })
	none, err := jwt.NewWithClaims(jwt.SigningMethodNone, claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.auth.Verify(none); err == nil {
		t.Fatal(`algoritmo "none" accettato`)
	}
	// HS512 con la chiave giusta: algoritmo diverso, va rifiutato
	hs512, _ := jwt.NewWithClaims(jwt.SigningMethodHS512, claims).SignedString(e.auth.key)
	if _, err := e.auth.Verify(hs512); err == nil {
		t.Fatal("HS512 accettato")
	}
}

func TestRevocaEAssenteDalRegistro(t *testing.T) {
	e := newEnv(t)
	tok := e.token(RoleTester, "b@example.com", "b")
	p, _ := e.auth.Verify(tok)
	// revoca fatta da un altro processo (riga di comando) sulla stessa cartella
	other, err := NewAuth(e.dir, time.Hour, "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if _, _, err := other.Revoke(p.JTI, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.auth.Verify(tok); err == nil {
		t.Fatal("token revocato accettato")
	}
	// firma valida ma jti mai registrato
	claims := Claims{Role: RoleAdmin, Username: "x", RegisteredClaims: jwt.RegisteredClaims{
		Subject: "u_x", ID: "t_inventato", IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}}
	forged, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(e.auth.key)
	if _, err := e.auth.Verify(forged); err == nil {
		t.Fatal("token assente dal registro accettato")
	}
}

func TestRisposte401Uguali(t *testing.T) {
	e := newEnv(t)
	e.auth.now = func() time.Time { return time.Now().Add(-61 * 24 * time.Hour) }
	expired := e.token(RoleAdmin, "a@example.com", "a")
	e.auth.now = time.Now
	revoked := e.token(RoleAdmin, "c@example.com", "c")
	e.auth.Revoke("", "c@example.com")
	var bodies []string
	for _, tok := range []string{"", "malformato", expired, revoked} {
		code, _, raw := e.do("GET", "/api/ping", tok, nil)
		if code != 401 {
			t.Fatalf("atteso 401, avuto %d", code)
		}
		bodies = append(bodies, raw)
	}
	for _, b := range bodies[1:] {
		if b != bodies[0] {
			t.Fatalf("risposte 401 diverse: %q vs %q", b, bodies[0])
		}
	}
	if code, m, _ := e.do("GET", "/health", "", nil); code != 200 || len(m) != 1 {
		t.Fatalf("/health deve dire solo lo stato: %v", m)
	}
}

// ---------- ruoli ----------

func TestRuoli(t *testing.T) {
	e := newEnv(t)
	tester := e.token(RoleTester, "t@example.com", "tester1")
	admin := e.token(RoleAdmin, "a@example.com", "admin1")

	if code, _, _ := e.do("POST", "/mcp", tester, mcpInit()); code != 403 {
		t.Fatalf("tester su /mcp: atteso 403, avuto %d", code)
	}
	if code, _, raw := e.do("POST", "/api/reports", tester, reportBody()); code != 201 {
		t.Fatalf("tester sull'invio: atteso 201, avuto %d %s", code, raw)
	}
	if code, m, _ := e.do("GET", "/api/ping", tester, nil); code != 200 || m["host"] != nil {
		t.Fatalf("ping del tester: %d %v", code, m)
	}
	if code, _, raw := e.do("POST", "/mcp", admin, mcpInit()); code != 200 {
		t.Fatalf("admin su /mcp: atteso 200, avuto %d %s", code, raw)
	}
	if code, _, _ := e.do("POST", "/api/reports", admin, reportBody()); code != 201 {
		t.Fatalf("admin sull'invio: atteso 201, avuto %d", code)
	}
}

func TestAutoreDaiClaim(t *testing.T) {
	e := newEnv(t)
	tok := e.token(RoleTester, "anna@example.com", "anna")
	p, _ := e.auth.Verify(tok)
	_, m, _ := e.do("POST", "/api/reports", tok, reportBody())
	r, err := e.store.Read(m["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if r.From != "anna" || r.Author == nil || r.Author.JTI != p.JTI || r.Author.Email != "anna@example.com" {
		t.Fatalf("autore sbagliato: from=%q author=%+v", r.From, r.Author)
	}
	admin := e.token(RoleAdmin, "a@example.com", "admin1")
	cs := e.mcpSession(admin)
	list, _ := callText(t, cs, "list_annotations", nil)
	if !strings.Contains(list, "da anna <anna@example.com>") || strings.Contains(list, "impostore") {
		t.Fatalf("list_annotations non mostra l'autore verificato:\n%s", list)
	}
	get, _ := callText(t, cs, "get_annotation", map[string]any{"id": r.ID + "#1"})
	if !strings.Contains(get, "**Inviata da:** anna <anna@example.com>") {
		t.Fatalf("get_annotation non mostra l'autore:\n%s", get)
	}
}

func TestTokenCondivisoLegacy(t *testing.T) {
	e := newEnv(t)
	if code, _, _ := e.do("POST", "/mcp", "vecchio-token", mcpInit()); code != 401 {
		t.Fatal("token condiviso accettato senza LEGACY_TOKEN")
	}
	e.auth.legacy = "vecchio-token"
	if code, _, _ := e.do("POST", "/mcp", "vecchio-token", mcpInit()); code != 200 {
		t.Fatal("token condiviso rifiutato con LEGACY_TOKEN")
	}
}

// ---------- link di attivazione ----------

var codeRe = regexp.MustCompile(`/activate#code=([A-Za-z0-9_-]+)`)

func TestCreateTesterAccessEAttivazione(t *testing.T) {
	e := newEnv(t)
	admin := e.token(RoleAdmin, "a@example.com", "admin1")
	cs := e.mcpSession(admin)

	// lo strumento non accetta un ruolo
	tools, _ := cs.ListTools(context.Background(), nil)
	for _, tl := range tools.Tools {
		if tl.Name == "create_tester_access" {
			if strings.Contains(string(mustJSON(tl.InputSchema)), "role") {
				t.Fatal("create_tester_access non deve avere il parametro role")
			}
		}
	}
	// un ruolo passato comunque viene rifiutato dallo schema
	if out, isErr := callText(t, cs, "create_tester_access", map[string]any{"email": "beta@example.com", "username": "beta", "role": "admin"}); !isErr {
		t.Fatalf("role accettato:\n%s", out)
	}
	out, isErr := callText(t, cs, "create_tester_access", map[string]any{"email": "beta@example.com", "username": "beta"})
	if isErr {
		t.Fatalf("errore: %s", out)
	}
	if strings.Contains(out, "eyJ") {
		t.Fatalf("create_tester_access ha restituito un token:\n%s", out)
	}
	m := codeRe.FindStringSubmatch(out)
	if m == nil || !strings.Contains(out, "http://pc-test:7777/activate#code=") {
		t.Fatalf("link mancante:\n%s", out)
	}
	code := m[1]
	if len(code) < 43 { // 32 byte in base64url
		t.Fatalf("codice troppo corto: %d", len(code))
	}
	// il codice non è salvato in chiaro
	raw, _ := os.ReadFile(filepath.Join(e.dir, "activations.json"))
	if strings.Contains(string(raw), code) {
		t.Fatal("codice salvato in chiaro")
	}
	if fi, _ := os.Stat(filepath.Join(e.dir, "activations.json")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("permessi di activations.json: %v", fi.Mode().Perm())
	}

	st, res, _ := e.do("POST", "/activate", "", map[string]any{"code": code})
	if st != 200 || res["role"] != RoleTester {
		t.Fatalf("attivazione fallita: %d %v", st, res)
	}
	tok := res["token"].(string)
	if code, _, _ := e.do("POST", "/api/reports", tok, reportBody()); code != 201 {
		t.Fatal("il token attivato non può inviare")
	}
	if code, _, _ := e.do("POST", "/mcp", tok, mcpInit()); code != 403 {
		t.Fatal("il token attivato non deve usare /mcp")
	}
	// seconda volta
	if st, _, _ := e.do("POST", "/activate", "", map[string]any{"code": code}); st != 400 {
		t.Fatalf("codice usato due volte: atteso 400, avuto %d", st)
	}
	// list_access non mostra token né codici
	acc, _ := callText(t, cs, "list_access", nil)
	if strings.Contains(acc, "eyJ") || strings.Contains(acc, code) || !strings.Contains(acc, "beta@example.com") {
		t.Fatalf("list_access:\n%s", acc)
	}
	// revoca per email
	if out, isErr := callText(t, cs, "revoke_access", map[string]any{"email": "beta@example.com"}); isErr {
		t.Fatal(out)
	}
	if code, _, _ := e.do("POST", "/api/reports", tok, reportBody()); code != 401 {
		t.Fatal("token revocato ancora accettato")
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func TestAttivazioneScadutaESbagliata(t *testing.T) {
	e := newEnv(t)
	code, _, err := e.auth.CreateActivation("x@example.com", "x")
	if err != nil {
		t.Fatal(err)
	}
	if st, _, _ := e.do("POST", "/activate", "", map[string]any{"code": "sbagliato"}); st != 400 {
		t.Fatalf("codice sbagliato: atteso 400, avuto %d", st)
	}
	e.auth.now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if st, _, _ := e.do("POST", "/activate", "", map[string]any{"code": code}); st != 400 {
		t.Fatalf("codice scaduto: atteso 400, avuto %d", st)
	}
}

func TestLimiteTentativi(t *testing.T) {
	e := newEnv(t)
	code, _, _ := e.auth.CreateActivation("y@example.com", "y")
	for i := 0; i < activateMaxFails; i++ {
		if st, _, _ := e.do("POST", "/activate", "", map[string]any{"code": "sbagliato"}); st != 400 {
			t.Fatalf("tentativo %d: atteso 400, avuto %d", i+1, st)
		}
	}
	// anche il codice giusto viene bloccato finché dura la finestra
	if st, _, _ := e.do("POST", "/activate", "", map[string]any{"code": code}); st != 429 {
		t.Fatalf("atteso 429, avuto %d", st)
	}
	// passata la finestra di 15 minuti i fallimenti vecchi non contano più
	e.auth.now = func() time.Time { return time.Now().Add(activateFailWindow + time.Minute) }
	if st, _, _ := e.do("POST", "/activate", "", map[string]any{"code": code}); st != 200 {
		t.Fatalf("dopo la finestra il codice giusto deve funzionare, avuto %d", st)
	}
}

func TestFilePrivati(t *testing.T) {
	e := newEnv(t)
	e.token(RoleAdmin, "a@example.com", "a")
	for _, f := range []string{"signing.key", "tokens.json"} {
		fi, err := os.Stat(filepath.Join(e.dir, f))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: permessi %v (%v)", f, fi.Mode().Perm(), err)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(e.dir, "tokens.json"))
	if strings.Contains(string(raw), "eyJ") {
		t.Fatal("token intero nel registro")
	}
}
