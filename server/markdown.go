package main

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ---------- piccoli aiuti per valori JSON "alla JavaScript" ----------

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// jsv stampa un valore come farebbe un template string JS (undefined/null compresi).
func jsv(v any) string {
	if v == nil {
		return "-"
	}
	return str(v)
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case float64:
		return x != 0 && !math.IsNaN(x)
	case bool:
		return x
	default:
		return true
	}
}

func clip(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

func fmtDate(iso *string) string {
	if iso == nil || *iso == "" {
		return "-"
	}
	t, err := time.Parse(time.RFC3339Nano, *iso)
	if err != nil {
		return *iso
	}
	return t.Local().Format("2006-01-02 15:04")
}

func fmtT(ms float64) string {
	sec := math.Max(0, ms) / 1000
	return fmt.Sprintf("%02d:%04.1f", int(sec/60), math.Mod(sec, 60))
}

var spaces = regexp.MustCompile(`\s+`)

func cell(t string) string {
	return strings.TrimSpace(spaces.ReplaceAllString(strings.ReplaceAll(t, "|", `\|`), " "))
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

// Viste tipizzate dei campi che arrivano dall'estensione così come sono
type pageView struct {
	URL      string `json:"url"`
	Title    string `json:"title"`
	Viewport *struct {
		Width  any `json:"width"`
		Height any `json:"height"`
	} `json:"viewport"`
	DevicePixelRatio any `json:"devicePixelRatio"`
}

type selectionView struct {
	Document *struct {
		X, Y, Width, Height any
	} `json:"document"`
}

type elementView struct {
	Selector any `json:"selector"`
	Tag      any `json:"tag"`
	ID       any `json:"id"`
	Classes  any `json:"classes"`
	Text     any `json:"text"`
	HTML     any `json:"html"`
}

func (it *Item) page() pageView {
	var p pageView
	json.Unmarshal(it.Page, &p)
	return p
}

func eventDetail(e map[string]any) string {
	switch str(e["type"]) {
	case "click":
		s := fmt.Sprintf("(%s, %s)", jsv(e["x"]), jsv(e["y"]))
		if truthy(e["text"]) {
			s += fmt.Sprintf(` "%s"`, str(e["text"]))
		}
		if truthy(e["href"]) {
			s += " → " + str(e["href"])
		}
		if truthy(e["frame"]) {
			s += " 📷"
		}
		return s
	case "input":
		if v, ok := e["value"]; ok && v != nil {
			return fmt.Sprintf(`valore: "%s"`, str(v))
		}
		return ""
	case "tasto":
		return str(e["key"])
	case "scroll":
		return "y=" + jsv(e["scrollY"])
	case "navigazione":
		s := str(e["url"])
		if truthy(e["title"]) {
			s += " — " + str(e["title"])
		}
		return s
	default:
		if truthy(e["url"]) {
			return str(e["url"])
		}
		return str(e["detail"])
	}
}

var backticks = regexp.MustCompile("`+")

func itemMarkdown(r *Report, it *Item) string {
	p := it.page()
	var sel selectionView
	json.Unmarshal(it.Selection, &sel)
	var out []string
	add := func(s ...string) { out = append(out, s...) }

	head := p.Title
	if head == "" {
		head = p.URL
	}
	add(fmt.Sprintf("## %s#%d · [%s] %s", r.ID, it.N, it.Kind, head), "")
	state := "aperta"
	if it.Status == "done" {
		state = "risolta"
	}
	if it.Resolution != nil {
		state += fmt.Sprintf(" — %s (%s)", it.Resolution.Note, fmtDate(&it.Resolution.At))
	}
	add("- **Stato:** " + state)
	add(fmt.Sprintf("- **URL:** <%s>", orDash(p.URL)))
	add("- **Titolo pagina:** " + orDash(p.Title))
	add("- **Data cattura:** " + fmtDate(it.CreatedAt))
	if p.Viewport != nil {
		add(fmt.Sprintf("- **Viewport:** %s×%s px, devicePixelRatio %s", jsv(p.Viewport.Width), jsv(p.Viewport.Height), jsv(p.DevicePixelRatio)))
	}
	mode := "cattura area"
	switch it.CaptureMode {
	case "video":
		mode = "registrazione video dell'interazione"
	case "element":
		mode = "cattura elemento (scelto con un clic)"
	}
	add("- **Modalità:** " + mode)
	if d := sel.Document; d != nil && truthy(d.Width) {
		s := fmt.Sprintf("- **Area (coordinate documento):** x=%s, y=%s, %s×%s px", jsv(d.X), jsv(d.Y), jsv(d.Width), jsv(d.Height))
		if it.Clipped {
			s += " (solo la parte visibile dell'elemento)"
		}
		add(s)
	}
	if it.CaptureMode == "video" {
		v := it.Video
		if v == nil {
			v = &VideoRef{}
		}
		vf := "(non ricevuto)"
		if v.File != nil && *v.File != "" {
			vf = *v.File
		}
		add(fmt.Sprintf("- **Video:** %s — durata %s, %s×%s (un agente non legge i video: usa fotogrammi e log)", vf, fmtT(v.DurationMs), jsv(v.Width), jsv(v.Height)))
		var fr []string
		for _, f := range it.Frames {
			fr = append(fr, fmtT(f.T)+" "+f.File)
		}
		add("- **Fotogrammi chiave:** " + orDash(strings.Join(fr, ", ")))
	} else if it.Image != nil {
		add(fmt.Sprintf("- **Immagine:** %s (%s×%s px)", it.Image.File, jsv(it.Image.Width), jsv(it.Image.Height)))
	}
	add("", "### Commento", "")
	c := it.Comment
	if c == "" {
		c = "_(nessun commento)_"
	}
	lines := strings.Split(c, "\n")
	for i, l := range lines {
		lines[i] = "> " + l
	}
	add(strings.Join(lines, "\n"), "")

	if it.CaptureMode == "video" {
		add("### Fotogrammi chiave", "")
		for _, f := range it.Frames {
			add(fmt.Sprintf("- %s — %s (%s; cerchio rosso = punto del clic)", fmtT(f.T), f.Label, f.File))
		}
		add("", "### Log delle azioni", "", "| Tempo | Azione | Elemento | Dettagli |", "|-------|--------|----------|----------|")
		for _, e := range it.Events {
			selc := "-"
			if truthy(e["selector"]) {
				selc = "`" + strings.ReplaceAll(cell(str(e["selector"])), "`", "'") + "`"
			}
			add(fmt.Sprintf("| %s | %s | %s | %s |", fmtT(num(e["t"])), cell(str(e["type"])), selc, cell(eventDetail(e))))
		}
		add("")
	}

	if len(it.Element) > 0 && string(it.Element) != "null" {
		var e elementView
		json.Unmarshal(it.Element, &e)
		if it.CaptureMode == "element" {
			add("### Elemento HTML (selezionato dall'utente)")
		} else {
			add("### Elemento HTML (il più piccolo che contiene l'area)")
		}
		add("", fmt.Sprintf("- **Selettore CSS:** `%s`", str(e.Selector)))
		tag := fmt.Sprintf("- **Tag:** `<%s>`", str(e.Tag))
		if truthy(e.ID) {
			tag += fmt.Sprintf(" · **id:** `%s`", str(e.ID))
		}
		if truthy(e.Classes) {
			tag += fmt.Sprintf(" · **classi:** `%s`", str(e.Classes))
		}
		add(tag)
		if truthy(e.Text) {
			add(fmt.Sprintf(`- **Testo:** "%s"`, strings.ReplaceAll(str(e.Text), "\n", " ")))
		}
		if html := str(e.HTML); html != "" {
			longest := 2
			for _, m := range backticks.FindAllString(html, -1) {
				if len(m) > longest {
					longest = len(m)
				}
			}
			f := strings.Repeat("`", longest+1)
			add("", f+"html\n"+html+"\n"+f)
		}
		add("")
	}
	return strings.Join(out, "\n")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

var brackets = strings.NewReplacer("[", "", "]", "")

func reportMarkdown(r *Report) string {
	out := []string{"# Segnalazioni UI — " + r.ID, ""}
	if a := r.authorLine(); a != "" {
		out = append(out, "Inviate da: "+a, "")
	}
	if r.Note != "" {
		out = append(out, "## Note generali", "", r.Note, "")
	}
	for _, it := range r.Items {
		out = append(out, "---", "", itemMarkdown(r, it), "")
		if it.CaptureMode == "video" {
			for _, f := range it.Frames {
				out = append(out, fmt.Sprintf("![%s %s](%s)", fmtT(f.T), brackets.Replace(f.Label), f.File), "")
			}
		} else if it.Image != nil {
			out = append(out, fmt.Sprintf("![Segnalazione %d](%s)", it.N, it.Image.File), "")
		}
	}
	return strings.Join(out, "\n")
}

func summaryLine(r *Report, it *Item) string {
	p := it.page()
	first := strings.Split(it.Comment, "\n")[0]
	if first = clip(first, 100); first == "" {
		first = "(nessun commento)"
	}
	where := p.Title
	if where == "" {
		where = p.URL
	}
	done := ""
	if it.Status == "done" {
		done = "✓ "
	}
	return fmt.Sprintf("- `%s#%d` [%s] %s%s — %s <%s>", r.ID, it.N, it.Kind, done, first, clip(where, 60), p.URL)
}
