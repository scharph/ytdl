package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Addr          string
	DownloadDir   string
	ConfigDir     string
	TempDir       string
	StaticDir     string
	YtDlp         string
	Python        string // interpreter with mutagen installed
	FFmpeg        string
	MaxConcurrent int
	AllowedHosts  []string // "*" allows every host
	AuthUser      string
	AuthPassword  string
}

func loadConfig() (Config, error) {
	c := Config{
		Addr:         env("ADDR", ":8080"),
		DownloadDir:  env("DOWNLOAD_DIR", "./data/downloads"),
		ConfigDir:    env("CONFIG_DIR", "./data/config"),
		StaticDir:    env("STATIC_DIR", ""),
		YtDlp:        env("YTDLP_PATH", "yt-dlp"),
		Python:       env("PYTHON_PATH", "python3"),
		FFmpeg:       env("FFMPEG_PATH", "ffmpeg"),
		AuthUser:     env("AUTH_USER", ""),
		AuthPassword: env("AUTH_PASSWORD", ""),
	}
	c.TempDir = env("TEMP_DIR", c.ConfigDir+"/tmp")

	n, err := strconv.Atoi(env("MAX_CONCURRENT", "2"))
	if err != nil || n < 1 {
		return c, errors.New("MAX_CONCURRENT must be a positive integer")
	}
	c.MaxConcurrent = n

	for h := range strings.SplitSeq(env("ALLOWED_HOSTS", "youtube.com,youtu.be,youtube-nocookie.com"), ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			c.AllowedHosts = append(c.AllowedHosts, h)
		}
	}
	// A half-configured login must not silently leave the server open.
	if (c.AuthUser == "") != (c.AuthPassword == "") {
		return c, errors.New("AUTH_USER and AUTH_PASSWORD must be set together")
	}
	for _, d := range []string{c.DownloadDir, c.ConfigDir, c.TempDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return c, fmt.Errorf("create directory: %w", err)
		}
	}
	return c, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
