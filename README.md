# YT Downloader

Selbst gehosteter YouTube-Downloader: Go-Backend mit Warteschlange (yt-dlp, ffmpeg), Angular-Oberfläche mit [Optimus UI](https://optimus.openng.org/), ein Container.

- Videos, Playlists und Kanäle (bis 200 Einträge pro Link)
- MP4 in wählbarer Auflösung oder MP3, M4A, Opus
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

## Entwicklung

Voraussetzungen: Go 1.27, Node ab 24.15, `yt-dlp`, `ffmpeg` und `deno`.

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
| GET | `/api/downloads` | Liste |
| POST | `/api/downloads` | `{format, quality, items: [{url, title, thumbnail}]}` |
| POST | `/api/downloads/{id}/cancel`, `/retry` | Abbrechen, wiederholen |
| DELETE | `/api/downloads/{id}?file=true` | Eintrag löschen, optional mit Datei |
| GET | `/api/downloads/{id}/file` | Datei laden |
| GET | `/api/events` | Liste bei jeder Änderung (SSE) |
| GET | `/api/health` | Healthcheck, ohne Login |

Lade nur Inhalte herunter, an denen du die nötigen Rechte hast.
