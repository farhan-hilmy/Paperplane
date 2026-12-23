// Command paperplane serves the Paperplane web app.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/farhan-hilmy/Paperplane/internal/config"
	"github.com/farhan-hilmy/Paperplane/internal/platform/zenodo"
	"github.com/farhan-hilmy/Paperplane/internal/publish"
	"github.com/farhan-hilmy/Paperplane/internal/secret"
	"github.com/farhan-hilmy/Paperplane/internal/tokenstore"
	"github.com/farhan-hilmy/Paperplane/internal/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("paperplane stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	if err := config.LoadDotEnv(".env"); err != nil {
		return err
	}
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}

	key, created, err := tokenstore.LoadKey(cfg.DataDir, cfg.SecretKey)
	if err != nil {
		return err
	}
	if created {
		log.Info("created an encryption key for stored tokens", "dir", cfg.DataDir)
	}
	tokens, err := tokenstore.Open(cfg.DataDir, key, log)
	if err != nil {
		return err
	}

	var zen *zenodo.Client
	zen, err = zenodo.New(cfg.ZenodoBaseURL, func() secret.String { return tokens.Token(zen.CredentialKey()) }, nil)
	if err != nil {
		return err
	}
	tokens.SetEnv(zen.CredentialKey(), cfg.ZenodoToken, "ZENODO_TOKEN")

	// New platforms (OSF, Figshare, Dataverse) are added to this list.
	publishers := []publish.Publisher{zen}

	srv, err := web.New(web.Config{Publishers: publishers, Connections: tokens, MaxFileBytes: cfg.MaxFileBytes, Logger: log})
	if err != nil {
		return err
	}

	hs := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// No ReadTimeout/WriteTimeout: large uploads can take a long time.
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("paperplane listening", "url", "http://"+cfg.Addr, "zenodo", cfg.ZenodoBaseURL)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := hs.Shutdown(sctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
