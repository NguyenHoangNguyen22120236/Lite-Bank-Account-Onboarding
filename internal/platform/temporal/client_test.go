package temporal

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
)

func TestFromEnv(t *testing.T) {
	for _, key := range []string{"TEMPORAL_ADDRESS", "TEMPORAL_NAMESPACE", "TEMPORAL_TASK_QUEUE", "TEMPORAL_API_KEY"} {
		t.Setenv(key, "")
	}
	require.Equal(t, Config{Address: "localhost:7233", Namespace: "default", TaskQueue: "bank-onboarding"}, FromEnv())

	t.Setenv("TEMPORAL_ADDRESS", "example.account.tmprl.cloud:7233")
	t.Setenv("TEMPORAL_NAMESPACE", "example.account")
	t.Setenv("TEMPORAL_TASK_QUEUE", "custom-queue")
	t.Setenv("TEMPORAL_API_KEY", "synthetic-test-key")
	require.Equal(t, Config{
		Address: "example.account.tmprl.cloud:7233", Namespace: "example.account",
		TaskQueue: "custom-queue", APIKey: "synthetic-test-key",
	}, FromEnv())
}

func TestClientOptions(t *testing.T) {
	for _, tt := range []struct {
		name    string
		address string
		apiKey  string
	}{
		{name: "local", address: "localhost:7233"},
		{name: "local IPv6", address: "[::1]:7233"},
		{name: "custom local host", address: "temporal:7233"},
		{name: "similar domain remains local", address: "not-tmprl.cloud:7233"},
		{name: "cloud suffix in unrelated domain", address: "example.tmprl.cloud.invalid:7233"},
		{name: "namespace cloud endpoint", address: "example.account.tmprl.cloud:7233", apiKey: "synthetic-test-key"},
		{name: "regional cloud endpoint", address: "us-west-2.aws.api.temporal.io:7233", apiKey: "synthetic-test-key"},
		{name: "custom authenticated endpoint", address: "temporal.example.test:7233", apiKey: "synthetic-test-key"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{Address: tt.address, Namespace: "test-namespace", TaskQueue: "test-queue", APIKey: tt.apiKey}
			options, err := clientOptions(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
			require.NoError(t, err)
			require.Equal(t, cfg.Address, options.HostPort)
			require.Equal(t, cfg.Namespace, options.Namespace)
			require.NotNil(t, options.Logger)
			if tt.apiKey == "" {
				require.Nil(t, options.Credentials)
				require.Nil(t, options.ConnectionOptions.TLS)
				return
			}
			require.NotNil(t, options.Credentials)
			require.IsType(t, client.NewAPIKeyStaticCredentials(tt.apiKey), options.Credentials)
			require.NotNil(t, options.ConnectionOptions.TLS)
			require.Equal(t, uint16(tls.VersionTLS12), options.ConnectionOptions.TLS.MinVersion)
			require.False(t, options.ConnectionOptions.TLS.InsecureSkipVerify)
			require.Nil(t, options.ConnectionOptions.TLS.RootCAs, "use system trust roots")
		})
	}
}

func TestClientOptionsRejectsInvalidConfiguration(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*Config)
		field  string
	}{
		{name: "empty address", change: func(c *Config) { c.Address = "" }, field: "TEMPORAL_ADDRESS"},
		{name: "blank address", change: func(c *Config) { c.Address = " \t" }, field: "TEMPORAL_ADDRESS"},
		{name: "URL instead of host port", change: func(c *Config) { c.Address = "https://example.tmprl.cloud:7233" }, field: "TEMPORAL_ADDRESS"},
		{name: "missing port", change: func(c *Config) { c.Address = "localhost" }, field: "TEMPORAL_ADDRESS"},
		{name: "invalid port", change: func(c *Config) { c.Address = "localhost:invalid" }, field: "TEMPORAL_ADDRESS"},
		{name: "empty host", change: func(c *Config) { c.Address = ":7233" }, field: "TEMPORAL_ADDRESS"},
		{name: "empty namespace", change: func(c *Config) { c.Namespace = "" }, field: "TEMPORAL_NAMESPACE"},
		{name: "blank namespace", change: func(c *Config) { c.Namespace = " \t" }, field: "TEMPORAL_NAMESPACE"},
		{name: "empty queue", change: func(c *Config) { c.TaskQueue = "" }, field: "TEMPORAL_TASK_QUEUE"},
		{name: "blank queue", change: func(c *Config) { c.TaskQueue = " \t" }, field: "TEMPORAL_TASK_QUEUE"},
		{name: "namespace cloud missing key", change: func(c *Config) { c.Address = "example.account.tmprl.cloud:7233"; c.APIKey = "" }, field: "TEMPORAL_API_KEY"},
		{name: "regional cloud missing key", change: func(c *Config) { c.Address = "us-west-2.aws.api.temporal.io:7233"; c.APIKey = "" }, field: "TEMPORAL_API_KEY"},
		{name: "case insensitive cloud host", change: func(c *Config) { c.Address = "EXAMPLE.TMPRL.CLOUD:7233"; c.APIKey = "" }, field: "TEMPORAL_API_KEY"},
		{name: "absolute cloud hostname", change: func(c *Config) { c.Address = "example.tmprl.cloud.:7233"; c.APIKey = "" }, field: "TEMPORAL_API_KEY"},
		{name: "blank key", change: func(c *Config) { c.APIKey = " \t" }, field: "TEMPORAL_API_KEY"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{Address: "localhost:7233", Namespace: "default", TaskQueue: "bank-onboarding", APIKey: "synthetic-test-key"}
			tt.change(&cfg)
			_, err := clientOptions(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
			require.ErrorContains(t, err, tt.field)
			require.NotContains(t, err.Error(), "synthetic-test-key")

			// Invalid configuration must fail before the SDK can dial any endpoint.
			c, openErr := Open(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
			require.Nil(t, c)
			require.EqualError(t, openErr, err.Error())
		})
	}
}
