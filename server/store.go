package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Ogni invio è una cartella <data_dir>/segnalazioni/<reportId>/ con:
//   report.json      metadati, note e stato di ogni segnalazione (senza immagini)
//   segnalazioni.md  report leggibile
//   img/cattura-NN.png|jpg (e img/cattura-NN-fKK.* per i fotogrammi dei video)
//   video/cattura-NN.webm
// Il formato di report.json è lo stesso del server Node 0.2: i dati esistenti restano validi.

type Report struct {
	ID         string  `json:"id"`
	ReceivedAt string  `json:"receivedAt"`
	From       string  `json:"from"` // username dell'autore (dai claim verificati del token)
	Author     *Author `json:"author,omitempty"`
	Note       string  `json:"note"`
	Items      []*Item `json:"items"`
}

// Author è l'autore dell'invio, preso dai claim verificati del token e mai dal corpo della richiesta.
type Author struct {
	Sub      string `json:"sub"`
	Username string `json:"username"`
	Email    string `json:"email,omitempty"`
	Role     string `json:"role"`
	JTI      string `json:"jti"`
}

// authorLine descrive l'autore per list_annotations e get_annotation.
func (r *Report) authorLine() string {
	if r.Author == nil {
		return r.From // report salvati prima della 0.4: campo libero mandato dall'estensione
	}
	s := r.Author.Username
	if r.Author.Email != "" {
		s += " <" + r.Author.Email + ">"
	}
	return s
}

type Item struct {
	N           int              `json:"n"`
	Status      string           `json:"status"`
	Kind        string           `json:"kind"`
	Comment     string           `json:"comment"`
	CreatedAt   *string          `json:"createdAt"`
	Page        json.RawMessage  `json:"page"`
	Selection   json.RawMessage  `json:"selection"`
	Element     json.RawMessage  `json:"element"`
	CaptureMode string           `json:"captureMode,omitempty"`
	Clipped     bool             `json:"clipped"`
	Image       *FileRef         `json:"image"`
	Video       *VideoRef        `json:"video,omitempty"`
	Frames      []Frame          `json:"frames,omitempty"`
	Events      []map[string]any `json:"events,omitempty"`
	Resolution  *Resolution      `json:"resolution"`
}

type FileRef struct {
	File   string `json:"file"`
	MIME   string `json:"mime"`
	Width  any    `json:"width"`
	Height any    `json:"height"`
}

type VideoRef struct {
	File       *string `json:"file"`
	Size       int     `json:"size"`
	DurationMs float64 `json:"durationMs"`
	Width      any     `json:"width"`
	Height     any     `json:"height"`
}

type Frame struct {
	T      float64 `json:"t"`
	Label  string  `json:"label"`
	File   string  `json:"file"`
	MIME   string  `json:"mime"`
	Width  any     `json:"width"`
	Height any     `json:"height"`
}

type Resolution struct {
	At   string `json:"at"`
	Note string `json:"note"`
	By   string `json:"by"`
}

// Pacchetto inviato dall'estensione
type incoming struct {
	// "from" mandato dall'estensione viene ignorato: l'autore viene dal token
	Note     string      `json:"note"`
	Captures []inCapture `json:"captures"`
}

type inCapture struct {
	Kind        string          `json:"kind"`
	Comment     string          `json:"comment"`
	CreatedAt   *string         `json:"createdAt"`
	Page        json.RawMessage `json:"page"`
	Selection   json.RawMessage `json:"selection"`
	Element     json.RawMessage `json:"element"`
	CaptureMode string          `json:"captureMode"`
	Clipped     bool            `json:"clipped"`
	Image       *struct {
		DataURL string `json:"dataUrl"`
		Width   any    `json:"width"`
		Height  any    `json:"height"`
	} `json:"image"`
	Frames []struct {
		T       float64 `json:"t"`
		Label   any     `json:"label"`
		DataURL string  `json:"dataUrl"`
		Width   any     `json:"width"`
		Height  any     `json:"height"`
	} `json:"frames"`
	Video *struct {
		DataURL    string  `json:"dataUrl"`
		DurationMs float64 `json:"durationMs"`
		Width      any     `json:"width"`
		Height     any     `json:"height"`
	} `json:"video"`
	Events []map[string]any `json:"events"`
}

type Store struct {
	dir string
	mu  sync.Mutex // serializza le scritture di report.json
}

var reportIDRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_\d{6}-[a-z0-9]{4}$`)

func NewStore(dataDir string) (*Store, error) {
	dir := filepath.Join(dataDir, "segnalazioni")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

func (s *Store) Read(id string) (*Report, error) {
	if !reportIDRe.MatchString(id) {
		return nil, fmt.Errorf("id report non valido: %s", id)
	}
	b, err := os.ReadFile(filepath.Join(s.dir, id, "report.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("report %s non trovato", id)
		}
		return nil, err
	}
	r := &Report{}
	if err := json.Unmarshal(b, r); err != nil {
		return nil, fmt.Errorf("report %s illeggibile: %w", id, err)
	}
	return r, nil
}

func (s *Store) write(r *Report) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Join(s.dir, r.ID)
	tmp := filepath.Join(dir, "report.json.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, "report.json")); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "segnalazioni.md"), []byte(reportMarkdown(r)), 0o644)
}

func (s *Store) All() []*Report {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && reportIDRe.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	var out []*Report
	for _, id := range ids {
		if r, err := s.Read(id); err == nil {
			out = append(out, r)
		}
	}
	return out
}

func (s *Store) FilePath(reportID, rel string) string {
	return filepath.Join(s.dir, reportID, filepath.FromSlash(rel))
}

var annIDRe = regexp.MustCompile(`^(.+)#(\d+)$`)

func parseAnnotationID(id string) (string, int, error) {
	m := annIDRe.FindStringSubmatch(strings.TrimSpace(id))
	if m == nil {
		return "", 0, fmt.Errorf(`id segnalazione non valido: "%s" (formato atteso <report>#<numero>, es. 2026-12-11_191500-ab12#1)`, id)
	}
	n, _ := strconv.Atoi(m[2])
	return m[1], n, nil
}

func (r *Report) item(n int) (*Item, error) {
	for _, it := range r.Items {
		if it.N == n {
			return it, nil
		}
	}
	return nil, fmt.Errorf("il report %s non ha la segnalazione #%d", r.ID, n)
}

// SetStatus segna una segnalazione come risolta o la riapre.
func (s *Store) SetStatus(reportID string, n int, done bool, note, by string) (*Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.Read(reportID)
	if err != nil {
		return nil, err
	}
	it, err := r.item(n)
	if err != nil {
		return nil, err
	}
	if done {
		it.Status = "done"
		it.Resolution = &Resolution{At: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), Note: clip(note, 2000), By: by}
	} else {
		it.Status = "open"
		it.Resolution = nil
	}
	return r, s.write(r)
}

var imgDataRe = regexp.MustCompile(`^data:(image/(png|jpeg));base64,`)
var videoDataRe = regexp.MustCompile(`^data:video/webm[^,]*;base64,`)

func decodeImage(dataURL string) (mime, ext string, buf []byte, err error) {
	m := imgDataRe.FindStringSubmatch(dataURL)
	if m == nil {
		return "", "", nil, errors.New("immagine mancante o non in formato PNG/JPEG")
	}
	buf, err = base64.StdEncoding.DecodeString(dataURL[len(m[0]):])
	if err != nil {
		return "", "", nil, errors.New("immagine non decodificabile")
	}
	ext = "png"
	if m[2] == "jpeg" {
		ext = "jpg"
	}
	return m[1], ext, buf, nil
}

func decodeVideo(dataURL string) []byte {
	loc := videoDataRe.FindStringIndex(dataURL)
	if loc == nil {
		return nil
	}
	buf, err := base64.StdEncoding.DecodeString(dataURL[loc[1]:])
	if err != nil {
		return nil
	}
	return buf
}

func stamp(t time.Time) string { return t.Format("2006-01-02_150405") }

func newReportID() string {
	b := make([]byte, 3)
	rand.Read(b)
	return stamp(time.Now()) + "-" + hex.EncodeToString(b)[:4]
}

func orEmptyObject(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return json.RawMessage(`{}`)
	}
	return raw
}

func orNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`null`)
	}
	return raw
}

// Campi del log eventi che conserviamo (gli altri vengono scartati)
func cleanEvent(e map[string]any) map[string]any {
	o := map[string]any{"t": e["t"], "type": clip(str(e["type"]), 30), "selector": clip(str(e["selector"]), 300)}
	for _, k := range []string{"tag", "key", "href", "x", "y", "scrollY"} {
		if v, ok := e[k]; ok {
			o[k] = v
		}
	}
	if truthy(e["text"]) {
		o["text"] = clip(str(e["text"]), 120)
	}
	if v, ok := e["value"]; ok && v != nil {
		o["value"] = clip(str(v), 120)
	}
	if truthy(e["url"]) {
		o["url"] = clip(str(e["url"]), 500)
	}
	if truthy(e["title"]) {
		o["title"] = clip(str(e["title"]), 200)
	}
	if truthy(e["frame"]) {
		o["frame"] = e["frame"]
	}
	return o
}

// Save salva un pacchetto ricevuto dall'estensione.
func (s *Store) Save(in *incoming, by *Principal) (*Report, error) {
	if by == nil {
		return nil, errors.New("autore mancante")
	}
	if len(in.Captures) == 0 {
		return nil, errors.New("nessuna segnalazione nel pacchetto")
	}
	if len(in.Captures) > 200 {
		return nil, errors.New("troppe segnalazioni in un solo invio (max 200)")
	}
	id := newReportID()
	dir := filepath.Join(s.dir, id)
	if err := os.MkdirAll(filepath.Join(dir, "img"), 0o755); err != nil {
		return nil, err
	}
	fail := func(err error) (*Report, error) {
		os.RemoveAll(dir)
		return nil, err
	}
	writeFile := func(rel string, b []byte) error {
		return os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), b, 0o644)
	}

	var items []*Item
	for i, c := range in.Captures {
		n := i + 1
		kind := c.Kind
		if kind == "" {
			kind = "Nota"
		}
		it := &Item{
			N: n, Status: "open", Kind: clip(kind, 40), Comment: clip(c.Comment, 20000),
			CreatedAt: c.CreatedAt, Page: orEmptyObject(c.Page),
		}
		if c.CaptureMode == "video" {
			if err := os.MkdirAll(filepath.Join(dir, "video"), 0o755); err != nil {
				return fail(err)
			}
			frames := c.Frames
			if len(frames) > 30 {
				frames = frames[:30]
			}
			for k, f := range frames {
				mime, ext, buf, err := decodeImage(f.DataURL)
				if err != nil {
					return fail(fmt.Errorf("segnalazione %d, fotogramma %d: %w", n, k+1, err))
				}
				file := fmt.Sprintf("img/cattura-%02d-f%02d.%s", n, k+1, ext)
				if err := writeFile(file, buf); err != nil {
					return fail(err)
				}
				it.Frames = append(it.Frames, Frame{T: f.T, Label: clip(str(f.Label), 300), File: file, MIME: mime, Width: f.Width, Height: f.Height})
			}
			v := &VideoRef{}
			if c.Video != nil {
				v.DurationMs, v.Width, v.Height = c.Video.DurationMs, c.Video.Width, c.Video.Height
				if vb := decodeVideo(c.Video.DataURL); vb != nil {
					file := fmt.Sprintf("video/cattura-%02d.webm", n)
					if err := writeFile(file, vb); err != nil {
						return fail(err)
					}
					v.File, v.Size = &file, len(vb)
				}
			}
			it.Video = v
			it.CaptureMode = "video"
			it.Selection = json.RawMessage(`{}`)
			it.Element = json.RawMessage(`null`)
			if len(it.Frames) > 0 {
				last := it.Frames[len(it.Frames)-1]
				it.Image = &FileRef{File: last.File, MIME: last.MIME, Width: last.Width, Height: last.Height}
			}
			it.Events = []map[string]any{}
			evs := c.Events
			if len(evs) > 2000 {
				evs = evs[:2000]
			}
			for _, e := range evs {
				it.Events = append(it.Events, cleanEvent(e))
			}
		} else {
			if c.Image == nil {
				return fail(fmt.Errorf("segnalazione %d: immagine mancante", n))
			}
			mime, ext, buf, err := decodeImage(c.Image.DataURL)
			if err != nil {
				return fail(fmt.Errorf("segnalazione %d: %w", n, err))
			}
			file := fmt.Sprintf("img/cattura-%02d.%s", n, ext)
			if err := writeFile(file, buf); err != nil {
				return fail(err)
			}
			it.Image = &FileRef{File: file, MIME: mime, Width: c.Image.Width, Height: c.Image.Height}
			it.Selection = orEmptyObject(c.Selection)
			it.Element = orNull(c.Element)
			it.CaptureMode = "area"
			if c.CaptureMode == "element" {
				it.CaptureMode = "element"
			}
			it.Clipped = c.Clipped
		}
		items = append(items, it)
	}
	r := &Report{
		ID: id, ReceivedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		From:   by.Username,
		Author: &Author{Sub: by.Sub, Username: by.Username, Email: by.Email, Role: by.Role, JTI: by.JTI},
		Note:   clip(in.Note, 20000), Items: items,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.write(r); err != nil {
		return fail(err)
	}
	return r, nil
}
