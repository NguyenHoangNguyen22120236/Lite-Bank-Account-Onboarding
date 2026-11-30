package main

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/gen/onboarding/v1/onboardingv1connect"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/config"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/platform/logging"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/thirdparty/handler"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/thirdparty/mock"
	"github.com/NguyenHoangNguyen22120236/Lite-Bank-Account-Onboarding/internal/thirdparty/service"
)

func main() {
	if err := run(); err != nil {
		slog.Error("Third-party service stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if err := config.LoadDotEnv(".env"); err != nil {
		return err
	}
	if err := logging.Configure("thirdparty"); err != nil {
		return err
	}
	slog.Debug("Initializing third-party server")
	mux := http.NewServeMux()

	thirdPartyHandler := handler.New(
		service.New(mock.NewIdentityVerifier()),
		service.NewScreenSanctionsService(mock.NewSanctionsScreener()),
	)

	path, rpcHandler :=
		onboardingv1connect.NewThirdPartyServiceHandler(thirdPartyHandler)

	mux.Handle(path, rpcHandler)

	mux.HandleFunc("/health", func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("third-party service healthy"))
	})

	addr := ":8081"

	slog.Info("Starting third-party HTTP server", "address", addr)

	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	server := &http.Server{
		Addr:              addr,
		Handler:           mux,
		Protocols:         protocols,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	slog.Info("Third-party HTTP server stopped")
	return nil
}
