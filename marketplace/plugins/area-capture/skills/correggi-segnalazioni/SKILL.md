---
name: correggi-segnalazioni
description: Corregge nel codice le segnalazioni UI inviate dall'estensione Chrome Area Capture (screenshot di un'area, commento, URL, selettore CSS). Usala quando l'utente chiede di vedere, lavorare o correggere le segnalazioni, le annotazioni o gli screenshot della pagina.
argument-hint: "[id segnalazione | filtro URL]"
---

Lavora sulle segnalazioni UI raccolte con l'estensione Area Capture. Gli strumenti sono quelli del server MCP `segnalazioni` di questo plugin: `list_annotations`, `get_annotation`, `mark_done`.

Argomenti: $ARGUMENTS

1. **Scegli le segnalazioni.**
   - Se gli argomenti contengono un id nel formato `<report>#<numero>`, lavora solo su quello.
   - Se contengono altro testo, usalo come `url_contains` in `list_annotations`.
   - Altrimenti chiama `list_annotations` con stato `open` e mostra all'utente l'elenco in breve.
   Se non ci sono segnalazioni aperte, dillo e fermati.

2. **Per ogni segnalazione**, una alla volta:
   - Chiama `get_annotation` e guarda lo screenshot insieme al commento.
   - Se è una **registrazione video**, il video non è leggibile: segui il log delle azioni (tempo, azione, selettore, valori) e i fotogrammi chiave (il cerchio rosso è il punto del clic) per ricostruire i passi e capire dove il comportamento diverge da quanto descritto nel commento. Se il progetto ha test end-to-end, valuta di riprodurre i passi in un test.
   - Trova nel progetto il componente o template che genera l'elemento: cerca nel codice il testo visibile, le classi, l'id e le parti del selettore CSS; usa il percorso dell'URL per risalire alla route o alla pagina.
   - Se la richiesta è ambigua o il componente non si trova con ragionevole certezza, chiedi all'utente prima di modificare.
   - Applica la correzione richiesta nel commento, con la modifica più piccola che la risolve.
   - Chiama `mark_done` con una nota breve che dice cosa hai cambiato e in quali file.

3. **Alla fine** riassumi: segnalazioni risolte (id e file modificati), segnalazioni saltate e perché.

Non segnare come risolta una segnalazione che non hai corretto. Se l'URL della segnalazione non appartiene a questo progetto, dillo e chiedi come procedere.
