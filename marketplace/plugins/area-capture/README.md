# Plugin Claude Code: area-capture

Collega Claude Code al server **Area Capture**, che raccoglie le segnalazioni UI inviate
dall'estensione Chrome (screenshot di un'area, commento, URL, selettore CSS ed estratto HTML).

Fornisce:
- il server MCP `segnalazioni` con gli strumenti `list_annotations`, `get_annotation` (con immagine) e `mark_done`;
- la skill `/area-capture:correggi-segnalazioni [id | filtro URL]`, che legge le segnalazioni aperte,
  trova il componente nel codice, applica la correzione e la segna come risolta.

All'installazione Claude Code chiede l'indirizzo del server (es. `http://pc-fabio:7777`) e il token.
Per cambiarli: `/plugin configure area-capture@area-capture-tools`.
