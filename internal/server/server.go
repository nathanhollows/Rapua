package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-chi/chi"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/admin"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/players"
	"github.com/nathanhollows/Rapua/v8/internal/handlers/public"
	"github.com/nathanhollows/Rapua/v8/internal/scheduler"
)

const (
	writeTimeout    = 2 * time.Minute
	readTimeout     = 1 * time.Minute
	readHeadTimeout = 10 * time.Second
	shutdownTimeout = 5 * time.Second
)

var router *chi.Mux
var server *http.Server

func Start(
	logger *slog.Logger,
	publicHandler *public.Handler,
	playerHandler *players.PlayerHandler,
	adminHandler *admin.Handler,
	agentAPI *AgentAPI,
	scheduler *scheduler.Scheduler,
) {
	router = setupRouter(logger, publicHandler, playerHandler, adminHandler, agentAPI)

	killSig := make(chan os.Signal, 1)

	signal.Notify(killSig, os.Interrupt, syscall.SIGTERM)

	server = &http.Server{
		Addr:              os.Getenv("SERVER_ADDR"),
		Handler:           router,
		ReadHeaderTimeout: readHeadTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
	}

	go func() {
		err := server.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			logger.Info("server closed")
		} else {
			logger.Error("server failed to start", "err", err)
			os.Exit(1)
		}
	}()

	logger.Info("Server started", "addr", os.Getenv("SERVER_ADDR"))
	<-killSig

	logger.Info("Shutting down server and scheduler")

	// Stop scheduler first
	if scheduler != nil {
		scheduler.Stop()
	}

	// Create a context with a timeout for the shutdown
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	// Shutdown the server
	if err := server.Shutdown(ctx); err != nil {
		logger.Error("Server shutdown failed", "error", err)
	}

	logger.Info("Server and scheduler shutdown complete")
}
