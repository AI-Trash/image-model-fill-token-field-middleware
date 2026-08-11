package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/AI-Trash/image-model-fill-token-field-middleware/internal/config"
	"github.com/AI-Trash/image-model-fill-token-field-middleware/internal/filler"
	"github.com/AI-Trash/image-model-fill-token-field-middleware/internal/gemini"
	"github.com/AI-Trash/image-model-fill-token-field-middleware/internal/obs"
	"github.com/AI-Trash/image-model-fill-token-field-middleware/internal/proxy"
)

func Run(ctx context.Context) error {
	serverConfig, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	logger, err := obs.NewLogger(serverConfig.LogLevel)
	if err != nil {
		return fmt.Errorf("create logger: %w", err)
	}
	registry := filler.NewRegistry(gemini.NewFillers()...)
	handler, err := proxy.New(serverConfig, logger, registry)
	if err != nil {
		return fmt.Errorf("create proxy: %w", err)
	}

	server := &http.Server{
		Addr:              serverConfig.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: serverConfig.ReadHeaderTimeout,
		IdleTimeout:       serverConfig.IdleTimeout,
	}
	runtime := serverRuntime{
		server:          server,
		handler:         handler,
		shutdownTimeout: serverConfig.ShutdownTimeout,
		logger:          logger,
	}
	return runtime.serve(ctx)
}

type serverRuntime struct {
	server          *http.Server
	handler         *proxy.Handler
	shutdownTimeout time.Duration
	logger          *slog.Logger
}

func (runtime serverRuntime) serve(ctx context.Context) error {
	errorsChannel := make(chan error, 1)
	go func() {
		runtime.logger.InfoContext(ctx, "server started", slog.String("listen_addr", runtime.server.Addr))
		errorsChannel <- runtime.server.ListenAndServe()
	}()

	select {
	case err := <-errorsChannel:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		runtime.logger.InfoContext(ctx, "server shutdown requested")
		shutdownContext, cancel := context.WithTimeout(context.Background(), runtime.shutdownTimeout)
		defer cancel()
		runtime.handler.CloseIdleConnections()
		if err := runtime.server.Shutdown(shutdownContext); err != nil {
			return fmt.Errorf("shutdown HTTP server: %w", err)
		}
		return nil
	}
}
