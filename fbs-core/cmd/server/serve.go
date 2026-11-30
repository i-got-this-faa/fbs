package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"github.com/i-got-this-faa/fbs/fbs-core/internal/config"
	httpapi "github.com/i-got-this-faa/fbs/fbs-core/internal/http"
)

// serve runs the HTTP server (and optional web console server) until one fails
// or ctx is done, then shuts down gracefully within cfg.ShutdownTimeout.
func serve(ctx context.Context, cfg config.Config, handler http.Handler, logger *slog.Logger) error {
	var webSrv *http.Server
	var webListener net.Listener
	if cfg.WebAddr != "" {
		webHandler, err := newWebHandler(cfg.WebDir, logger)
		if err != nil {
			return fmt.Errorf("initialize web console: %w", err)
		}
		webListener, err = net.Listen("tcp", cfg.WebAddr)
		if err != nil {
			return fmt.Errorf("listen web console: %w", err)
		}
		webSrv = &http.Server{
			Addr:         cfg.WebAddr,
			Handler:      webHandler,
			ReadTimeout:  cfg.ReadTimeout,
			WriteTimeout: cfg.WriteTimeout,
			IdleTimeout:  cfg.IdleTimeout,
		}
	}

	srv := &http.Server{
		Addr:         cfg.HTTPAddr,
		Handler:      handler,
		ReadTimeout:  cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout,
		IdleTimeout:  cfg.IdleTimeout,
		ConnContext:  httpapi.WriteTimeoutConnContext,
	}
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		if webListener != nil {
			_ = webListener.Close()
		}
		return fmt.Errorf("listen: %w", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(httpapi.NewWriteTimeoutListener(listener))
	}()

	var webErrCh chan error
	if webSrv != nil {
		webErrCh = make(chan error, 1)
		go func() {
			webErrCh <- webSrv.Serve(webListener)
		}()
	}

	logger.Info(
		"starting server",
		"http_addr", cfg.HTTPAddr,
		"web_addr", cfg.WebAddr,
		"db_path", cfg.DBPath,
		"data_dir", cfg.DataDir,
		"public_base_url", cfg.PublicBaseURL,
		"cors_allowed_origins", cfg.CORSAllowedOrigins,
	)

	var runErr error
	var primaryStopped, webStopped bool
	select {
	case err := <-errCh:
		primaryStopped = true
		runErr = fmt.Errorf("listen: %w", err)
	case err := <-webErrCh:
		webStopped = true
		runErr = fmt.Errorf("listen web console: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down server")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	var shutdownErr error
	if !primaryStopped {
		if err := srv.Shutdown(shutdownCtx); err != nil {
			shutdownErr = fmt.Errorf("shutdown: %w", err)
		}
		if err := <-errCh; !errors.Is(err, http.ErrServerClosed) && shutdownErr == nil {
			shutdownErr = fmt.Errorf("listen: %w", err)
		}
	}
	if webSrv != nil && !webStopped {
		if err := webSrv.Shutdown(shutdownCtx); err != nil && shutdownErr == nil {
			shutdownErr = fmt.Errorf("shutdown web console: %w", err)
		}
		if err := <-webErrCh; !errors.Is(err, http.ErrServerClosed) && shutdownErr == nil {
			shutdownErr = fmt.Errorf("listen web console: %w", err)
		}
	}

	if runErr != nil {
		return runErr
	}
	return shutdownErr
}
