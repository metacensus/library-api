package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/metacensus/library-api/go/kit"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
)

const shutdownGrace = 10 * time.Second

// Serve is a backend's whole HTTP process on port: the API under
// routes.Prefix, and outside it GET /healthz, its liveness, and GET /readyz,
// which answers 503 while any of checks fails; behind kit.Handler, with a
// panic answered as a Failure, and timeouts. Cancelling ctx drains in-flight
// requests for up to 10s.
func (h *Handlers) Serve(ctx context.Context, port int, logger *slog.Logger, checks ...kit.Check) error {
	addr := fmt.Sprintf(":%d", port)
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	logger.InfoContext(ctx, "listening", slog.String("event", "listening"),
		slog.Int("port", port), slog.String("prefix", routes.Prefix))
	return h.serve(ctx, listener, logger, checks...)
}

func (h *Handlers) serve(ctx context.Context, listener net.Listener, logger *slog.Logger, checks ...kit.Check) error {
	srv := &http.Server{
		Handler:           h.handler(logger, checks...),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	served := make(chan error, 1)
	go func() {
		err := srv.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		served <- err
	}()

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}

	logger.InfoContext(ctx, "shutting down", slog.String("event", "shutting_down"),
		slog.Duration("grace", shutdownGrace))
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	return <-served
}

func (h *Handlers) handler(logger *slog.Logger, checks ...kit.Check) http.Handler {
	mux := http.NewServeMux()
	live, ready := kit.Health(checks...)
	mux.Handle("GET /healthz", live)
	mux.Handle("GET /readyz", ready)
	h.Register(server.StdMux{ServeMux: mux}, &server.Runtime{Prefix: routes.Prefix})
	return kit.Handler(logger, server.Recover(mux))
}
