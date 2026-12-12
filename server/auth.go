package main

// Token personali firmati (JWT HS256) con ruoli, scadenza, registro e revoca,
// più i link di attivazione monouso per i tester.
//
// File nella cartella dati (permessi 600, scrittura atomica):
//   signing.key       chiave di firma HS256 (32 byte casuali, in base64)
//   tokens.json       registro dei token emessi: jti, utente, ruolo, date; mai il token
//   activations.json  link di attivazione: solo l'hash SHA-256 del codice

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	RoleTester = "tester"
	RoleAdmin  = "admin"

	activationTTL      = 24 * time.Hour
	activateMaxFails   = 10
	activateFailWindow = 15 * time.Minute
	timeFormat         = "2006-01-02T15:04:05Z"
)

// Principal è l'utente autenticato di una richiesta, ricavato dai claim verificati.
type Principal struct {
	Sub      string
	Email    string
	Username string
	Role     string
	JTI      string
}

// Claims del JWT: niente altri dati personali (il token è firmato, non cifrato).
type Claims struct {
	Email    string `json:"email"`
	Username string `json:"username"`
	Role     string `json:"role"`
	jwt.RegisteredClaims
}

type TokenRecord struct {
	JTI       string `json:"jti"`
	Sub       string `json:"sub"`
	Email     string `json:"email"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	CreatedAt string `json:"createdAt"`
	ExpiresAt string `json:"expiresAt"`
	RevokedAt string `json:"revokedAt,omitempty"`
}

type ActivationRecord struct {
	ID        string `json:"id"`
	CodeHash  string `json:"codeHash"`
	Sub       string `json:"sub"`
	Email     string `json:"email"`
	Username  string `json:"username"`
	CreatedAt string `json:"createdAt"`
	ExpiresAt string `json:"expiresAt"`
	UsedAt    string `json:"usedAt,omitempty"`
	UsedJTI   string `json:"usedJti,omitempty"`
	RevokedAt string `json:"revokedAt,omitempty"`
}

type Auth struct {
	dir      string
	key      []byte
	tokenTTL time.Duration
	legacy   string // token condiviso accettato come admin solo con LEGACY_TOKEN=true
	now      func() time.Time

	mu          sync.Mutex
	tokens      []TokenRecord
	tokensMod   time.Time
	activations []ActivationRecord

	failMu sync.Mutex
	fails  map[string][]time.Time
}

var errUnauthorized = errors.New("non autorizzato")

func NewAuth(dataDir string, tokenTTL time.Duration, legacy string) (*Auth, error) {
	a := &Auth{dir: dataDir, tokenTTL: tokenTTL, legacy: legacy, now: time.Now, fails: map[string][]time.Time{}}
	key, err := loadOrCreateKey(filepath.Join(dataDir, "signing.key"))
	if err != nil {
		return nil, err
	}
	a.key = key
	if err := a.reloadTokens(true); err != nil {
		return nil, err
	}
	if err := a.loadActivations(); err != nil {
		return nil, err
	}
	return a, nil
}

func loadOrCreateKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || len(key) < 32 {
			return nil, fmt.Errorf("%s non valida", path)
		}
		return key, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(path, []byte(base64.StdEncoding.EncodeToString(key)+"\n")); err != nil {
		return nil, err
	}
	logf("Creata la chiave di firma dei token in %s", path)
	return key, nil
}

func writeFileAtomic(path string, b []byte) error {
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	os.Chmod(tmp, 0o600) // anche se umask o file preesistenti avevano altri permessi
	return os.Rename(tmp, path)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s illeggibile: %w", path, err)
	}
	return nil
}

func writeJSON600(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, b)
}

func (a *Auth) tokensPath() string      { return filepath.Join(a.dir, "tokens.json") }
func (a *Auth) activationsPath() string { return filepath.Join(a.dir, "activations.json") }

// reloadTokens rilegge tokens.json se è cambiato (per esempio per una revoca fatta da riga di comando).
// Va chiamata con a.mu bloccato, tranne all'avvio.
func (a *Auth) reloadTokens(force bool) error {
	st, err := os.Stat(a.tokensPath())
	if errors.Is(err, os.ErrNotExist) {
		a.tokens, a.tokensMod = nil, time.Time{}
		return nil
	}
	if err != nil {
		return err
	}
	if !force && st.ModTime().Equal(a.tokensMod) {
		return nil
	}
	var reg struct {
		Tokens []TokenRecord `json:"tokens"`
	}
	if err := readJSON(a.tokensPath(), &reg); err != nil {
		return err
	}
	a.tokens, a.tokensMod = reg.Tokens, st.ModTime()
	return nil
}

func (a *Auth) saveTokens() error {
	if err := writeJSON600(a.tokensPath(), struct {
		Tokens []TokenRecord `json:"tokens"`
	}{a.tokens}); err != nil {
		return err
	}
	if st, err := os.Stat(a.tokensPath()); err == nil {
		a.tokensMod = st.ModTime()
	}
	return nil
}

func (a *Auth) saveActivations() error { return writeJSON600(a.activationsPath(), a.activations) }

// loadActivations rilegge activations.json (può averlo cambiato la riga di comando). Con a.mu bloccato.
func (a *Auth) loadActivations() error {
	var acts []ActivationRecord
	if err := readJSON(a.activationsPath(), &acts); err != nil {
		return err
	}
	a.activations = acts
	return nil
}

func randomString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashCode(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])
}

func (a *Auth) ts(t time.Time) string { return t.UTC().Format(timeFormat) }

func parseTS(s string) time.Time {
	t, _ := time.Parse(timeFormat, s)
	return t
}

// subFor restituisce l'id utente già usato per questa email, o ne crea uno nuovo.
func (a *Auth) subFor(email string) string {
	for _, t := range a.tokens {
		if strings.EqualFold(t.Email, email) {
			return t.Sub
		}
	}
	for _, r := range a.activations {
		if strings.EqualFold(r.Email, email) {
			return r.Sub
		}
	}
	return "u_" + randomString(9)
}

func normalizeIdentity(email, username string) (string, string, error) {
	email = strings.TrimSpace(email)
	username = strings.TrimSpace(username)
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return "", "", fmt.Errorf("email non valida: %q", email)
	}
	if username == "" || len([]rune(username)) > 60 || strings.ContainsAny(username, "\r\n\t") {
		return "", "", errors.New("username obbligatorio, una riga, massimo 60 caratteri")
	}
	return strings.ToLower(email), username, nil
}

// issue firma un nuovo JWT e lo registra. Va chiamata con a.mu bloccato.
func (a *Auth) issue(sub, email, username, role string) (string, TokenRecord, error) {
	now := a.now()
	rec := TokenRecord{
		JTI: "t_" + randomString(12), Sub: sub, Email: email, Username: username, Role: role,
		CreatedAt: a.ts(now), ExpiresAt: a.ts(now.Add(a.tokenTTL)),
	}
	claims := Claims{
		Email: email, Username: username, Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   sub,
			ID:        rec.JTI,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(a.tokenTTL)),
		},
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(a.key)
	if err != nil {
		return "", rec, err
	}
	a.tokens = append(a.tokens, rec)
	if err := a.saveTokens(); err != nil {
		a.tokens = a.tokens[:len(a.tokens)-1]
		return "", rec, err
	}
	return tok, rec, nil
}

// CreateToken emette un token (usata dal sottocomando "token create", anche per gli admin).
func (a *Auth) CreateToken(email, username, role string) (string, TokenRecord, error) {
	if role != RoleTester && role != RoleAdmin {
		return "", TokenRecord{}, fmt.Errorf("ruolo non valido: %q (tester o admin)", role)
	}
	email, username, err := normalizeIdentity(email, username)
	if err != nil {
		return "", TokenRecord{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.reloadTokens(false); err != nil {
		return "", TokenRecord{}, err
	}
	return a.issue(a.subFor(email), email, username, role)
}

// Verify controlla firma, algoritmo, scadenza e registro. Qualsiasi problema dà errUnauthorized.
func (a *Auth) Verify(token string) (*Principal, error) {
	if a.legacy != "" && subtle.ConstantTimeCompare([]byte(token), []byte(a.legacy)) == 1 {
		return &Principal{Sub: "legacy", Username: "admin (token condiviso)", Role: RoleAdmin, JTI: "legacy"}, nil
	}
	claims := &Claims{}
	_, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (any, error) { return a.key, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(a.now),
	)
	if err != nil || claims.ID == "" || claims.Subject == "" {
		return nil, errUnauthorized
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.reloadTokens(false); err != nil {
		logf("! registro dei token illeggibile: %v", err)
		return nil, errUnauthorized
	}
	for _, r := range a.tokens {
		if subtle.ConstantTimeCompare([]byte(r.JTI), []byte(claims.ID)) == 1 {
			if r.RevokedAt != "" || r.Role != claims.Role || r.Sub != claims.Subject {
				return nil, errUnauthorized
			}
			return &Principal{Sub: r.Sub, Email: r.Email, Username: r.Username, Role: r.Role, JTI: r.JTI}, nil
		}
	}
	return nil, errUnauthorized // assente dal registro
}

// Authenticate legge l'header Authorization: Bearer <token>.
func (a *Auth) Authenticate(r *http.Request) (*Principal, error) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return nil, errUnauthorized
	}
	return a.Verify(strings.TrimSpace(h[len("Bearer "):]))
}

// CreateActivation crea un link di attivazione per un tester. Il ruolo è sempre tester.
// Restituisce il codice in chiaro (da mettere nel link) e la scadenza; salva solo l'hash.
func (a *Auth) CreateActivation(email, username string) (string, time.Time, error) {
	email, username, err := normalizeIdentity(email, username)
	if err != nil {
		return "", time.Time{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.reloadTokens(false); err != nil {
		return "", time.Time{}, err
	}
	if err := a.loadActivations(); err != nil {
		return "", time.Time{}, err
	}
	now := a.now()
	code := randomString(32)
	rec := ActivationRecord{
		ID: "a_" + randomString(9), CodeHash: hashCode(code), Sub: a.subFor(email), Email: email, Username: username,
		CreatedAt: a.ts(now), ExpiresAt: a.ts(now.Add(activationTTL)),
	}
	a.activations = append(a.activations, rec)
	if err := a.saveActivations(); err != nil {
		a.activations = a.activations[:len(a.activations)-1]
		return "", time.Time{}, err
	}
	return code, now.Add(activationTTL), nil
}

var (
	errTooManyAttempts = errors.New("troppi tentativi")
	errBadCode         = errors.New("codice di attivazione non valido o scaduto")
)

func (a *Auth) tooManyFails(ip string) bool {
	a.failMu.Lock()
	defer a.failMu.Unlock()
	cut := a.now().Add(-activateFailWindow)
	var keep []time.Time
	for _, t := range a.fails[ip] {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(a.fails, ip)
	} else {
		a.fails[ip] = keep
	}
	return len(keep) >= activateMaxFails
}

func (a *Auth) recordFail(ip string) {
	a.failMu.Lock()
	defer a.failMu.Unlock()
	a.fails[ip] = append(a.fails[ip], a.now())
}

// Activate consuma un codice valido ed emette il JWT del tester.
func (a *Auth) Activate(code, ip string) (string, TokenRecord, error) {
	if a.tooManyFails(ip) {
		return "", TokenRecord{}, errTooManyAttempts
	}
	h := hashCode(strings.TrimSpace(code))
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.reloadTokens(false); err != nil {
		return "", TokenRecord{}, err
	}
	if err := a.loadActivations(); err != nil {
		return "", TokenRecord{}, err
	}
	now := a.now()
	for i := range a.activations {
		r := &a.activations[i]
		if subtle.ConstantTimeCompare([]byte(r.CodeHash), []byte(h)) != 1 {
			continue
		}
		if r.UsedAt != "" || r.RevokedAt != "" || now.After(parseTS(r.ExpiresAt)) {
			break
		}
		tok, rec, err := a.issue(r.Sub, r.Email, r.Username, RoleTester)
		if err != nil {
			return "", TokenRecord{}, err
		}
		r.UsedAt, r.UsedJTI = a.ts(now), rec.JTI
		if err := a.saveActivations(); err != nil {
			return "", TokenRecord{}, err
		}
		return tok, rec, nil
	}
	a.recordFail(ip)
	return "", TokenRecord{}, errBadCode
}

// Revoke revoca il token con quel jti, oppure tutti i token e i link aperti di quell'email.
func (a *Auth) Revoke(jti, email string) (int, int, error) {
	jti, email = strings.TrimSpace(jti), strings.ToLower(strings.TrimSpace(email))
	if (jti == "") == (email == "") {
		return 0, 0, errors.New("indica jti oppure email (uno dei due)")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.reloadTokens(true); err != nil {
		return 0, 0, err
	}
	now := a.ts(a.now())
	nt, na := 0, 0
	for i := range a.tokens {
		t := &a.tokens[i]
		if t.RevokedAt == "" && ((jti != "" && t.JTI == jti) || (email != "" && strings.EqualFold(t.Email, email))) {
			t.RevokedAt = now
			nt++
		}
	}
	if email != "" {
		if err := a.loadActivations(); err != nil {
			return 0, 0, err
		}
		for i := range a.activations {
			r := &a.activations[i]
			if r.UsedAt == "" && r.RevokedAt == "" && strings.EqualFold(r.Email, email) {
				r.RevokedAt = now
				na++
			}
		}
		if na > 0 {
			if err := a.saveActivations(); err != nil {
				return 0, 0, err
			}
		}
	}
	if nt > 0 {
		if err := a.saveTokens(); err != nil {
			return 0, 0, err
		}
	}
	if nt == 0 && na == 0 {
		return 0, 0, errors.New("nessun token o link attivo corrisponde")
	}
	return nt, na, nil
}

// AccessList restituisce copie del registro e dei link (senza codici né hash).
func (a *Auth) AccessList() ([]TokenRecord, []ActivationRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.reloadTokens(false); err != nil {
		return nil, nil, err
	}
	if err := a.loadActivations(); err != nil {
		return nil, nil, err
	}
	toks := append([]TokenRecord(nil), a.tokens...)
	acts := make([]ActivationRecord, 0, len(a.activations))
	for _, r := range a.activations {
		r.CodeHash = ""
		acts = append(acts, r)
	}
	return toks, acts, nil
}

func (a *Auth) tokenStatus(t TokenRecord) string {
	switch {
	case t.RevokedAt != "":
		return "revocato il " + t.RevokedAt[:10]
	case a.now().After(parseTS(t.ExpiresAt)):
		return "scaduto"
	default:
		return "attivo"
	}
}

func (a *Auth) activationStatus(r ActivationRecord) string {
	switch {
	case r.UsedAt != "":
		return "usato il " + r.UsedAt[:10]
	case r.RevokedAt != "":
		return "revocato"
	case a.now().After(parseTS(r.ExpiresAt)):
		return "scaduto"
	default:
		return "in attesa"
	}
}

// HasActiveAdmin dice se nel registro c'è almeno un admin attivo.
func (a *Auth) HasActiveAdmin() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reloadTokens(false)
	for _, t := range a.tokens {
		if t.Role == RoleAdmin && a.tokenStatus(t) == "attivo" {
			return true
		}
	}
	return false
}
