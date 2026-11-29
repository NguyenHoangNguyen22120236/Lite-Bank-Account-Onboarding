package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/config"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/logging"
	platformtemporal "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/temporal"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/workflow"
	"go.temporal.io/sdk/worker"
	temporalworkflow "go.temporal.io/sdk/workflow"
)

func main() {
	if err := run(); err != nil {
		slog.Error("Worker stopped unexpectedly", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if err := config.LoadDotEnv(".env"); err != nil {
		return err
	}
	if err := logging.Configure("worker"); err != nil {
		return err
	}
	slog.Debug("Initializing Temporal worker")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg := platformtemporal.FromEnv()
	startupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	c, err := platformtemporal.Open(startupCtx, cfg, slog.Default())
	cancel()
	if err != nil {
		return err
	}
	defer c.Close()
	w := worker.New(c, cfg.TaskQueue, worker.Options{WorkerStopTimeout: 10 * time.Second})
	w.RegisterWorkflowWithOptions(workflow.OnboardingWorkflow, temporalworkflow.RegisterOptions{Name: workflow.Name})
	if err := w.Start(); err != nil {
		return err
	}
	defer w.Stop()
	slog.Info("Onboarding worker polling", "task_queue", cfg.TaskQueue, "namespace", cfg.Namespace)
	<-ctx.Done()
	slog.Info("Shutting down onboarding worker")
	return nil
}
