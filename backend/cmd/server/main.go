// Command server monitors a simulated drone against a geofence and streams
// telemetry and alerts over WebSocket.
//
// It is a portfolio simulation, not a flight-safety system.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"geofencemonitor/backend/internal/api"
	"geofencemonitor/backend/internal/engine"
	"geofencemonitor/backend/internal/fence"
	"geofencemonitor/backend/internal/hub"
	"geofencemonitor/backend/internal/sim"
	"geofencemonitor/backend/internal/telemetry"
)

const (
	droneID = "sim-1"
	simSeed = 42

	// A client that never answers our close frame holds its handler for up to
	// 10 s (5 s to write the frame, 5 s to wait for the reply), so allow more.
	shutdownTimeout = 12 * time.Second
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := start(log); err != nil {
		log.Error("server failed", "err", err)
		os.Exit(1)
	}
}

func start(log *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(cfg.port))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Once the first signal arrives, give signals back their default behaviour, so
	// that a second Ctrl-C kills the process instead of being ignored.
	context.AfterFunc(ctx, stop)
	return run(ctx, cfg, ln, log)
}

// run serves on ln until ctx is cancelled, then shuts down gracefully.
func run(ctx context.Context, cfg config, ln net.Listener, log *slog.Logger) error {
	source, err := sim.New(sim.Config{Scenario: cfg.scenario, Seed: simSeed, TickHz: cfg.tickHz, Clock: sim.SystemClock{}})
	if err != nil {
		return err
	}
	field, err := fence.Demo()
	if err != nil {
		return err
	}
	clients := hub.New(cfg.maxClients)
	instanceID := rand.Text()
	server, err := api.New(api.Config{
		Hub: clients, Log: log, InstanceID: instanceID,
		TickHz: cfg.tickHz, DroneID: droneID, OriginPatterns: cfg.origins,
		Fence: field.Config(), SimToken: cfg.simToken, SwitchScenario: source.Switch,
	})
	if err != nil {
		return err
	}
	monitor := engine.New(field, server, log)
	httpServer := &http.Server{
		Handler: server.Handler(),
		// Against clients that send or read as slowly as they can, to hold connections
		// open. None of these apply to a WebSocket once it is upgraded.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second, // headers and body
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	// The pipeline has its own context, not ctx, because it must outlive the
	// signal: clients are closed first, and what feeds them stops last.
	pipeline, stopPipeline := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	defer func() {
		stopPipeline()
		workers.Wait()
	}()

	frames := make(chan telemetry.Frame)
	failed := make(chan error, 2) // room for both senders, so neither can be stuck sending
	workers.Go(func() { clients.Run(pipeline) })
	workers.Go(func() { server.Heartbeats(pipeline) })
	workers.Go(func() { monitor.Run(pipeline, frames) })
	workers.Go(func() {
		if err := source.Run(pipeline, frames); pipeline.Err() == nil {
			failed <- fmt.Errorf("telemetry source stopped: %w", err)
		}
	})
	workers.Go(func() {
		if err := httpServer.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			failed <- fmt.Errorf("http server: %w", err)
		}
	})
	log.Info("listening", "addr", ln.Addr().String(), "instance_id", instanceID,
		"scenario", cfg.scenario, "tick_hz", cfg.tickHz, "max_clients", cfg.maxClients,
		"fence", field.Config().Name, "sim_control", cfg.simToken != "")

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutting down", "cause", context.Cause(ctx))
	case runErr = <-failed:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	server.BeginShutdown()                 // WebSockets: send 1001, refuse new ones
	err = httpServer.Shutdown(shutdownCtx) // plain HTTP: stop listening, finish requests
	err2 := server.Wait(shutdownCtx)       // WebSockets: wait for the handlers to finish
	log.Info("stopped")
	return errors.Join(runErr, err, err2)
}
