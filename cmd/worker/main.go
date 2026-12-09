package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/config"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/logging"
	platformtemporal "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/temporal"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/workflow"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/workflow/activities"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/workflow/clients"
	"go.temporal.io/sdk/activity"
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
	applicationURL, err := serviceURL("APPLICATION_SERVICE_URL", "http://localhost:8080")
	if err != nil {
		return err
	}
	thirdPartyURL, err := serviceURL("THIRD_PARTY_SERVICE_URL", "http://localhost:8081")
	if err != nil {
		return err
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP2(true)
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: protocols}
	defer transport.CloseIdleConnections()
	httpClient := &http.Client{Transport: transport}
	application := clients.NewApplication(httpClient, applicationURL)
	thirdParty := clients.NewThirdParty(httpClient, thirdPartyURL)
	activityHandlers := activities.New(application, thirdParty, thirdParty, application, application)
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
	w := worker.New(
		c,
		cfg.TaskQueue,
		worker.Options{
			MaxConcurrentActivityExecutionSize:     30,
			MaxConcurrentWorkflowTaskExecutionSize: 20,
			WorkerStopTimeout:                      8 * time.Second,
		},
	)
	w.RegisterWorkflowWithOptions(workflow.OnboardingWorkflow, temporalworkflow.RegisterOptions{Name: workflow.Name})
	w.RegisterActivityWithOptions(activityHandlers.VerifyIdentityActivity, activity.RegisterOptions{Name: activities.VerifyIdentityName})
	w.RegisterActivityWithOptions(activityHandlers.ScreenSanctionsActivity, activity.RegisterOptions{Name: activities.ScreenSanctionsName})
	w.RegisterActivityWithOptions(activityHandlers.UpdateApplicationStatusActivity, activity.RegisterOptions{Name: activities.UpdateApplicationStatusName})
	w.RegisterActivityWithOptions(activityHandlers.RecordReviewActivity, activity.RegisterOptions{Name: activities.RecordReviewName})
	if err := w.Start(); err != nil {
		return err
	}
	defer w.Stop()
	slog.Info("Onboarding worker polling", "task_queue", cfg.TaskQueue, "namespace", cfg.Namespace)
	<-ctx.Done()
	slog.Info("Shutting down onboarding worker")
	return nil
}

func serviceURL(key, fallback string) (string, error) {
	address := os.Getenv(key)
	if address == "" {
		address = fallback
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New(key + " must be an HTTP(S) service URL without credentials, query or fragment")
	}
	return address, nil
}
