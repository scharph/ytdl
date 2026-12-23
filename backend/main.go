package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	yt := &YtDlp{cfg: cfg}
	meta := NewMetadata(cfg.Python)
	settings, err := LoadSettings(filepath.Join(cfg.ConfigDir, "settings.json"))
	if err != nil {
		return err
	}
	m, err := NewManager(yt, meta, cfg.DownloadDir, filepath.Join(cfg.ConfigDir, "downloads.json"), cfg.MaxConcurrent,
		func() bool { return settings.Get().Organize })
	if err != nil {
		return err
	}
	defer m.Close()

	srv := &http.Server{Addr: cfg.Addr, Handler: NewServer(cfg, yt, meta, settings, m, ctx.Done()), ReadHeaderTimeout: 10 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("listening", "addr", cfg.Addr, "auth", cfg.AuthUser != "")

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
