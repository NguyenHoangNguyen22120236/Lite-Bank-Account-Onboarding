package main

import (
	"context"
	"errors"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/interceptors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"connectrpc.com/connect"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1/onboardingv1connect"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/handler"
	applicationpostgres "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/repository/postgres"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/service"
	applicationworkflow "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/application/workflow"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/config"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/logging"
	platformpostgres "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/postgres"
	platformtemporal "github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/temporal"
)

func main() {
	if err := run(); err != nil {
		slog.Error("Application service stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if err := config.LoadDotEnv(".env"); err != nil {
		return err
	}
	if err := logging.Configure("application"); err != nil {
		return err
	}
	slog.Debug("Initializing dependencies")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	pool, err := platformpostgres.Open(startupCtx, os.Getenv("DATABASE_URL"))
	cancel()
	if err != nil {
		return err
	}
	defer pool.Close()
	temporalConfig := platformtemporal.FromEnv()
	temporalCtx, temporalCancel := context.WithTimeout(ctx, 10*time.Second)
	temporalClient, err := platformtemporal.Open(temporalCtx, temporalConfig, slog.Default())
	temporalCancel()
	if err != nil {
		return err
	}
	defer temporalClient.Close()

	mux := http.NewServeMux()
	applicationRepository := applicationpostgres.NewApplicationRepository(pool)
	transactor := applicationpostgres.NewTransactor(pool)
	signaler := applicationworkflow.NewSignaler(temporalClient)
	applicationHandler := handler.New(
		service.NewStartApplicationService(applicationRepository, applicationworkflow.New(temporalClient, temporalConfig.TaskQueue), slog.Default().With("component", "start_application")),
		service.NewAcceptTermsService(transactor, applicationRepository, signaler, slog.Default().With("component", "accept_terms")),
		service.NewSubmitIdentityService(transactor, applicationRepository, signaler, slog.Default().With("component", "submit_identity")),
		service.NewUpdateApplicationStatusService(transactor, applicationRepository),
		service.NewGetApplicationIdentityService(applicationRepository),
		service.NewReviewApplicationService(applicationRepository, applicationworkflow.NewUpdater(temporalClient), slog.Default().With("component", "review_application")),
		service.NewRecordApplicationReviewService(transactor, applicationRepository, slog.Default().With("component", "record_application_review")),
	)

	path, rpcHandler :=
		onboardingv1connect.NewApplicationServiceHandler(applicationHandler,
			// Logging observes original errors before the outer error interceptor maps them.
			connect.WithInterceptors(interceptors.ErrorInterceptor(), interceptors.LoggingInterceptor(slog.Default().With("component", "application_handler"))),
		)

	mux.Handle(path, rpcHandler)

	mux.HandleFunc("/health", func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("application service healthy"))
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	addr := ":" + port

	slog.Info("Starting application HTTP server", "address", addr)

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	server := &http.Server{
		Protocols:         protocols,
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second, // Prevent Slowloris attack
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()
	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		slog.Info("Shutting down application HTTP server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return err
		}
		slog.Info("Application HTTP server stopped")
		return nil
	}
}
