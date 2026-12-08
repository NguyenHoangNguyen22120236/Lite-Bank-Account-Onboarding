package temporal

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"

	"go.temporal.io/sdk/client"
	temporallog "go.temporal.io/sdk/log"
)

type Config struct{ Address, Namespace, TaskQueue, APIKey string }

func FromEnv() Config {
	return Config{
		Address:   setting("TEMPORAL_ADDRESS", "localhost:7233"),
		Namespace: setting("TEMPORAL_NAMESPACE", "default"),
		TaskQueue: setting("TEMPORAL_TASK_QUEUE", "bank-onboarding"),
		APIKey:    os.Getenv("TEMPORAL_API_KEY"),
	}
}

func setting(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// Open owns no retry loop. The caller bounds connection setup and closes the client.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (client.Client, error) {
	options, err := clientOptions(cfg, logger)
	if err != nil {
		return nil, err
	}
	c, err := client.DialContext(ctx, options)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("could not connect to Temporal")
	}
	return c, nil
}

// clientOptions validates configuration without connecting or exposing its values.
func clientOptions(cfg Config, logger *slog.Logger) (client.Options, error) {
	host, port, err := net.SplitHostPort(cfg.Address)
	portNumber, portErr := strconv.Atoi(port)
	if err != nil || strings.TrimSpace(host) == "" || strings.ContainsAny(host, " /\\\t\r\n@?#") || portErr != nil || portNumber < 1 || portNumber > 65535 {
		return client.Options{}, errors.New("TEMPORAL_ADDRESS must be a host:port endpoint")
	}
	if strings.TrimSpace(cfg.Namespace) == "" {
		return client.Options{}, errors.New("TEMPORAL_NAMESPACE must not be blank")
	}
	if strings.TrimSpace(cfg.TaskQueue) == "" {
		return client.Options{}, errors.New("TEMPORAL_TASK_QUEUE must not be blank")
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	cloud := strings.HasSuffix(host, ".tmprl.cloud") || strings.HasSuffix(host, ".api.temporal.io")
	if (cloud || cfg.APIKey != "") && strings.TrimSpace(cfg.APIKey) == "" {
		return client.Options{}, errors.New("TEMPORAL_API_KEY must not be blank for authenticated or Temporal Cloud connections")
	}
	options := client.Options{
		HostPort:  cfg.Address,
		Namespace: cfg.Namespace,
		Logger: temporallog.NewStructuredLogger(
			logger.With("component", "temporal"),
		),
	}

	if cfg.APIKey != "" {
		options.Credentials =
			client.NewAPIKeyStaticCredentials(cfg.APIKey)

		options.ConnectionOptions.TLS = &tls.Config{
			MinVersion: tls.VersionTLS12,
		}
	}

	return options, nil
}
