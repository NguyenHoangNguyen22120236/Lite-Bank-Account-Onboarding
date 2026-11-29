// Package logging configures structured process logs. Call Configure once at startup.
package logging

import (
	"errors"
	"io"
	"log/slog"
	"os"
)

type Config struct {
	Level  string
	Format string
}

func FromEnv() Config {
	return Config{Level: os.Getenv("LOG_LEVEL"), Format: os.Getenv("LOG_FORMAT")}
}

// New writes only to output; it does not create files or retain logs.
func New(output io.Writer, service string, cfg Config) (*slog.Logger, error) {
	var level slog.Level
	switch cfg.Level {
	case "", "info":
		level = slog.LevelInfo
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		return nil, errors.New("LOG_LEVEL must be debug, info, warn, or error")
	}
	opts := &slog.HandlerOptions{Level: level, AddSource: true}
	var handler slog.Handler
	switch cfg.Format {
	case "", "text":
		handler = slog.NewTextHandler(output, opts)
	case "json":
		handler = slog.NewJSONHandler(output, opts)
	default:
		return nil, errors.New("LOG_FORMAT must be text or json")
	}
	return slog.New(handler).With("service", service), nil
}

// Configure installs the process logger after environment configuration is loaded.
func Configure(service string) error {
	logger, err := New(os.Stdout, service, FromEnv())
	if err != nil {
		return err
	}
	slog.SetDefault(logger)
	return nil
}
