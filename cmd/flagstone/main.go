package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Eliahhango/Flagstone/config"
	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/server"
)

func main() {
	log.SetOutput(logbuf.NewWriter(os.Stderr, logbuf.Default))
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("flagstone: config: %v", err)
	}
	dsn, err := cfg.DSN()
	if err != nil {
		log.Fatalf("flagstone: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		log.Fatalf("flagstone: %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		log.Fatalf("flagstone: %v", err)
	}
	srv, err := server.New(cfg, store)
	if err != nil {
		log.Fatalf("flagstone: server: %v", err)
	}
	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		log.Printf("flagstone listening on %s (workspace %s)", cfg.ListenAddr, cfg.WorkspaceRoot)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("flagstone: listen: %v", err)
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	httpDone := make(chan error, 1)
	go func() { httpDone <- httpSrv.Shutdown(shutdownCtx) }()
	srv.Shutdown(shutdownCtx)
	if err := <-httpDone; err != nil {
		log.Printf("flagstone: shutdown: %v", err)
	}
}
