# YT Downloader

Selbst gehosteter YouTube-Downloader: Go-Backend mit Warteschlange (yt-dlp, ffmpeg), Angular-Oberfläche mit [Optimus UI](https://optimus.openng.org/), ein Container.

- Videos, Playlists und Kanäle (bis 200 Einträge pro Link)
- YouTube-Suche nach Stichwort mit Auswahl aus 20 Treffern
- Vorhören vor dem Download und Anhören fertiger Dateien im Browser
- Player im Seitenkopf mit Pause, Spulen und nächstem Titel
- Getaggte Audio-Dateien landen in `Künstler/Album/Titel` (abschaltbar)
- Einstellungen für angebotene Formate, deren Reihenfolge, Videoauflösung und Metadatensuche
- MP3 (Standard), M4A, Opus oder MP4 in wählbarer Auflösung
- Musik-Metadaten und Cover aus dem Internet, automatisch oder von Hand bearbeitet
- Live-Fortschritt, Abbrechen, Wiederholen; die Warteschlange übersteht Neustarts

## Start

```bash
docker compose up -d --build
```

Danach <http://localhost:8080> öffnen. Dateien landen in `data/downloads`. Für eigene Einstellungen `.env.example` nach `.env` kopieren.

> **Ohne `AUTH_USER` und `AUTH_PASSWORD` kann jeder im Netzwerk die App benutzen.** Basic Auth ist unverschlüsselt: aus dem Internet nur über einen Reverse Proxy mit HTTPS erreichbar machen.

## yt-dlp aktualisieren

YouTube ändert sich oft. Schlagen Downloads plötzlich fehl, hilft meist ein Neubau mit der aktuellen Version:

```bash
docker compose build --pull --no-cache && docker compose up -d
```

## Cookies

Für altersbeschränkte Videos oder die Meldung „Sign in to confirm you're not a bot“ eine `cookies.txt` im Netscape-Format nach `data/config/cookies.txt` legen. Ein Neustart ist nicht nötig. Die Datei enthält deine Anmeldung, also nicht weitergeben; am besten ein Zweitkonto nutzen.

## Metadaten

Audio-Downloads werden bei [MusicBrainz](https://musicbrainz.org) gesucht, Cover kommen vom [Cover Art Archive](https://coverartarchive.org). Beides ist kostenlos und braucht keinen API-Key. Übertragen werden Titel, Interpret und Länge.

Automatisch übernommen wird ein Treffer nur, wenn Titel und Interpret übereinstimmen und die Länge höchstens 15 Sekunden abweicht. Sonst bleiben die Angaben von YouTube erhalten. Über den Stift in der Liste lassen sich alle Felder ändern und andere Treffer auswählen. Die Suche ist pro Download abschaltbar.

## Entwicklung

Voraussetzungen: Go 1.27, Node ab 24.15, `yt-dlp`, `ffmpeg`, `deno` und Python 3 mit `mutagen` (Interpreter über `PYTHON_PATH` wählbar, `ffmpeg` über `FFMPEG_PATH`).

```bash
cd backend && go run .
```

```bash
cd frontend && npm ci && npm start
```

Die Oberfläche läuft auf <http://localhost:4200> und leitet `/api` an Port 8080 weiter. Tests: `go test -race ./...` und `npm test`.

## API

| Methode | Pfad | Zweck |
| --- | --- | --- |
| POST | `/api/info` | Metadaten zu `{url}` |
| POST | `/api/search` | YouTube-Treffer zu `{query}` |
| GET | `/api/preview?url=` | Tonspur als Stream zum Vorhören |
| GET | `/api/downloads` | Liste |
| POST | `/api/downloads` | `{format, quality, autoTags, items: [{url, title, thumbnail}]}` |
| POST | `/api/downloads/{id}/cancel`, `/retry` | Abbrechen, wiederholen |
| DELETE | `/api/downloads/{id}?file=true` | Eintrag löschen, optional mit Datei |
| GET | `/api/downloads/{id}/file` | Datei laden |
| PUT | `/api/downloads/{id}/tags` | Tags einer Audiodatei schreiben |
| GET | `/api/metadata?title=&artist=` | Treffer bei MusicBrainz |
| GET, PUT | `/api/settings` | Einstellungen `{formats, quality, autoTags, organize}` |
| GET | `/api/events` | Liste bei jeder Änderung (SSE) |
| GET | `/api/health` | Healthcheck, ohne Login |

Lade nur Inhalte herunter, an denen du die nötigen Rechte hast.
