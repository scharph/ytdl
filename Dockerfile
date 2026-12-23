FROM --platform=$BUILDPLATFORM node:24-alpine AS frontend
WORKDIR /src
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS backend
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /yt-downloader .

FROM alpine:3.23 AS runtime
# deno runs the JavaScript challenges that YouTube downloads need.
RUN apk add --no-cache ca-certificates deno ffmpeg python3 su-exec tzdata
# YTDLP_VERSION is empty for the latest release, or e.g. "==2026.12.12".
ARG YTDLP_VERSION=""
RUN python3 -m venv /opt/yt-dlp \
 && /opt/yt-dlp/bin/pip install --no-cache-dir "yt-dlp[default]${YTDLP_VERSION}" \
 && ln -s /opt/yt-dlp/bin/yt-dlp /usr/local/bin/yt-dlp
ENV PYTHON_PATH=/opt/yt-dlp/bin/python DOWNLOAD_DIR=/downloads CONFIG_DIR=/config STATIC_DIR=/app/static HOME=/tmp
COPY docker-entrypoint.sh /usr/local/bin/
ENTRYPOINT ["docker-entrypoint.sh"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD wget -qO /dev/null http://127.0.0.1:8080/api/health || exit 1

FROM runtime
COPY --from=backend /yt-downloader /app/yt-downloader
COPY --from=frontend /src/dist/frontend/browser /app/static
CMD ["/app/yt-downloader"]
