// Entry point for your project.
//
// Every ATAD project is a web service in a container. The routes (the four
// contract ones and this project's own) are in internal/api.
//
// --version must also keep working. It prints one line of JSON and exits 0.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"atad-project/internal/api"
	"atad-project/internal/links"
	"atad-project/internal/version"
)

// started is the moment the process came up; /health reports the difference.
var started = time.Now()

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	for _, a := range os.Args[1:] {
		if a == "--version" || a == "-v" {
			return version.WriteJSON(os.Stdout)
		}
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// All routes, the four contract ones and the project's own, live in
	// internal/api; main only wires the pieces together and runs the server.
	// Links are kept in an append-only log so they survive a restart. The
	// Dockerfile sets DATA_FILE to /data/links.jsonl; locally the default is a
	// data/ folder next to where the program runs (ignored by git).
	dataFile := os.Getenv("DATA_FILE")
	if dataFile == "" {
		dataFile = "data/links.jsonl"
	}
	store, err := links.Open(dataFile)
	if err != nil {
		return err
	}
	defer store.Close()
	log.Info("data loaded", "file", dataFile, "links", len(store.List()))

	handler := api.New(store, started)

	srv := &http.Server{
		Addr:         ":8080",
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Shut down cleanly on Ctrl-C or on the signal Docker sends when stopping
	// the container, so in-flight requests are allowed to finish.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", srv.Addr, "commit", version.Current().Commit)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}
