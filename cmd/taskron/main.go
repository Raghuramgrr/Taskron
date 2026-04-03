package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/taskron/internal/api"
	"github.com/taskron/internal/service"
	"github.com/taskron/internal/usecase"
	"github.com/taskron/internal/worker"
	"github.com/taskron/pkg/logger"
)

func main() {
	mode     := flag.String("mode", "coordinator", "run as: coordinator | worker")
	port     := flag.String("port", "8080", "coordinator listen port")
	coordURL := flag.String("coordinator", "http://localhost:8080", "coordinator URL (worker mode)")
	dataDir  := flag.String("data", "./data", "directory for persistent store (coordinator mode)")
	adminKey := flag.String("admin-key", "", "secret key for admin endpoints (loaded from store or auto-generated if empty)")
	flag.Parse()

	switch *mode {
	case "coordinator":
		runCoordinator(*port, *dataDir, *adminKey)
	case "worker":
		runWorker(*coordURL)
	default:
		fmt.Fprintf(os.Stderr, "unknown mode: %s (use coordinator or worker)\n", *mode)
		os.Exit(1)
	}
}

func runCoordinator(port, dataDir, providedAdminKey string) {
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		logger.Error("failed to create data dir", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}

	ctx, cancel := context.WithCancel(context.Background())

	coord, err := service.NewCoordinatorService(ctx, dataDir)
	if err != nil {
		cancel()
		logger.Error("failed to start coordinator service", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}

	// Load admin key from store, or use provided, or generate a new one.
	adminKey, isNew := coord.LoadOrCreateAdminKey(providedAdminKey)
	if isNew {
		fmt.Fprintf(os.Stderr, "\n========================================\n")
		fmt.Fprintf(os.Stderr, "  ADMIN KEY (save this): %s\n", adminKey)
		fmt.Fprintf(os.Stderr, "========================================\n\n")
	} else {
		logger.Info("admin key loaded", map[string]interface{}{"source": "store"})
	}

	jobUC    := usecase.NewJobUseCase(coord)
	nodeUC   := usecase.NewNodeUseCase(coord)
	tokenUC  := usecase.NewTokenUseCase(coord)
	healthUC := usecase.NewHealthUseCase(coord)

	srv := api.NewServer(adminKey, jobUC, nodeUC, tokenUC, healthUC)
	httpSrv := &http.Server{
		Addr:         ":" + port,
		Handler:      srv,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	logger.Info("taskron coordinator starting", map[string]interface{}{
		"port": port, "data_dir": dataDir,
	})
	logger.Info("endpoints", map[string]interface{}{
		"health":         fmt.Sprintf("GET  http://localhost:%s/health", port),
		"metrics":        fmt.Sprintf("GET  http://localhost:%s/metrics", port),
		"openapi":        fmt.Sprintf("GET  http://localhost:%s/openapi.yaml", port),
		"submit":         fmt.Sprintf("POST http://localhost:%s/jobs", port),
		"jobs":           fmt.Sprintf("GET  http://localhost:%s/jobs", port),
		"nodes":          fmt.Sprintf("GET  http://localhost:%s/nodes", port),
		"generate_token": fmt.Sprintf("POST http://localhost:%s/admin/tokens", port),
		"list_tokens":    fmt.Sprintf("GET  http://localhost:%s/admin/tokens", port),
	})

	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("server error", map[string]interface{}{"error": err.Error()})
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("shutting down coordinator...", nil)

	// Cancel context — stops dispatch loop, heartbeat watcher, and store flush worker
	cancel()

	// Give in-flight HTTP requests up to 10 seconds to complete
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logger.Error("http shutdown error", map[string]interface{}{"error": err.Error()})
	}

	logger.Info("coordinator stopped", nil)
}

func runWorker(coordURL string) {
	ctx, cancel := context.WithCancel(context.Background())

	w := worker.New(coordURL)
	logger.Info("taskron worker starting", map[string]interface{}{"coordinator": coordURL})
	if err := w.Start(ctx); err != nil {
		cancel()
		logger.Error("worker failed to start", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	logger.Info("worker running — waiting for jobs", nil)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("shutting down worker...", nil)
	cancel()
	logger.Info("worker stopped", nil)
}
