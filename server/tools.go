package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listIn struct {
	Status      string `json:"status,omitempty" jsonschema:"open = da fare (predefinito), done = risolte, all = tutte"`
	URLContains string `json:"url_contains,omitempty" jsonschema:"Filtra per testo contenuto nell'URL della pagina, es. \"localhost:3000/checkout\""`
}

type getIn struct {
	ID string `json:"id" jsonschema:"Id della segnalazione, es. \"2026-12-11_191500-ab12#1\""`
}

type doneIn struct {
	ID     string `json:"id" jsonschema:"Id della segnalazione, es. \"2026-12-11_191500-ab12#1\""`
	Note   string `json:"note,omitempty" jsonschema:"Cosa è stato fatto, es. \"Corretto padding in src/components/Header.vue\""`
	Reopen bool   `json:"reopen,omitempty" jsonschema:"true per riaprire una segnalazione già risolta"`
}

func text(s string) *mcp.TextContent { return &mcp.TextContent{Text: s} }

func newMCPServer(store *Store) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "area-capture", Version: Version}, nil)

	listSchema, err := jsonschema.For[listIn](nil)
	if err != nil {
		panic(err)
	}
	listSchema.Properties["status"].Enum = []any{"open", "done", "all"}
	listSchema.Properties["status"].Default = []byte(`"open"`)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "list_annotations",
		Title:       "Elenca segnalazioni",
		Description: `Elenca le segnalazioni UI inviate dall'estensione Chrome Area Capture (screenshot di un'area + commento + dati della pagina). Ogni segnalazione ha un id "<report>#<numero>". Per i dettagli e lo screenshot usa get_annotation.`,
		InputSchema: listSchema,
	}, func(ctx context.Context, req *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, any, error) {
		status := in.Status
		if status == "" {
			status = "open"
		}
		if status != "open" && status != "done" && status != "all" {
			return nil, nil, fmt.Errorf("status non valido: %q (open, done o all)", status)
		}
		var lines []string
		count := 0
		for _, r := range store.All() {
			var items []*Item
			for _, it := range r.Items {
				if (status == "all" || it.Status == status) &&
					(in.URLContains == "" || strings.Contains(it.page().URL, in.URLContains)) {
					items = append(items, it)
				}
			}
			if len(items) == 0 {
				continue
			}
			h := fmt.Sprintf("### Report %s (ricevuto %s", r.ID, fmtDate(&r.ReceivedAt))
			if r.From != "" {
				h += ", da " + r.From
			}
			lines = append(lines, h+")")
			if r.Note != "" {
				lines = append(lines, "Note generali: "+clip(strings.ReplaceAll(r.Note, "\n", " "), 300))
			}
			for _, it := range items {
				lines = append(lines, summaryLine(r, it))
			}
			lines = append(lines, "")
			count += len(items)
		}
		var head string
		switch {
		case count == 0:
			head = fmt.Sprintf("Nessuna segnalazione (%s).", status)
		case count == 1:
			head = fmt.Sprintf("1 segnalazione (%s).\n\n", status)
		default:
			head = fmt.Sprintf("%d segnalazioni (%s).\n\n", count, status)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{text(head + strings.Join(lines, "\n"))}}, nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_annotation",
		Title:       "Dettaglio segnalazione",
		Description: `Restituisce una segnalazione completa: commento dell'utente, URL e dati della pagina, selettore CSS ed estratto HTML dell'elemento, e lo screenshot dell'area come immagine. Per le registrazioni video restituisce il log delle azioni (tempo, azione, selettore) e i fotogrammi chiave. Usa i dati per trovare nel codice il componente da correggere.`,
	}, func(ctx context.Context, req *mcp.CallToolRequest, in getIn) (*mcp.CallToolResult, any, error) {
		reportID, n, err := parseAnnotationID(in.ID)
		if err != nil {
			return nil, nil, err
		}
		r, err := store.Read(reportID)
		if err != nil {
			return nil, nil, err
		}
		it, err := r.item(n)
		if err != nil {
			return nil, nil, err
		}
		t := itemMarkdown(r, it)
		if r.Note != "" {
			t = "**Note generali del report:** " + r.Note + "\n\n" + t
		}
		content := []mcp.Content{text(t)}
		// Video: fino a 8 fotogrammi chiave (sempre il primo e l'ultimo); altrimenti lo screenshot
		type img struct {
			file, mime, label string
		}
		var imgs []img
		if it.CaptureMode == "video" {
			for _, f := range it.Frames {
				imgs = append(imgs, img{f.File, f.MIME, "Fotogramma " + fmtT(f.T) + " — " + f.Label})
			}
			if len(imgs) > 8 {
				step := float64(len(imgs)-1) / 7
				sel := make([]img, 8)
				for k := range sel {
					sel[k] = imgs[int(float64(k)*step+0.5)]
				}
				imgs = sel
			}
		} else if it.Image != nil {
			imgs = append(imgs, img{it.Image.File, it.Image.MIME, ""})
		}
		for _, im := range imgs {
			if im.label != "" {
				content = append(content, text(im.label))
			}
			b, err := os.ReadFile(store.FilePath(reportID, im.file))
			if err != nil {
				return nil, nil, fmt.Errorf("immagine %s non leggibile: %w", im.file, err)
			}
			content = append(content, &mcp.ImageContent{Data: b, MIMEType: im.mime})
		}
		return &mcp.CallToolResult{Content: content}, nil, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "mark_done",
		Title:       "Segna come risolta",
		Description: `Segna una segnalazione come risolta, con una nota breve su cosa è stato cambiato (file modificati). Usala solo dopo aver applicato la correzione. Con reopen=true la riapre.`,
	}, func(ctx context.Context, req *mcp.CallToolRequest, in doneIn) (*mcp.CallToolResult, any, error) {
		reportID, n, err := parseAnnotationID(in.ID)
		if err != nil {
			return nil, nil, err
		}
		host, _ := os.Hostname()
		r, err := store.SetStatus(reportID, n, !in.Reopen, in.Note, host)
		if err != nil {
			return nil, nil, err
		}
		left := 0
		for _, it := range r.Items {
			if it.Status == "open" {
				left++
			}
		}
		what := "segnata come risolta"
		if in.Reopen {
			what = "riaperta"
		}
		return &mcp.CallToolResult{Content: []mcp.Content{text(fmt.Sprintf("%s#%d %s. Restano %d segnalazioni aperte in questo report.", reportID, n, what, left))}}, nil, nil
	})

	return srv
}
