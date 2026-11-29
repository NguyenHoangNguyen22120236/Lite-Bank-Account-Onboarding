package service

import (
	"context"
	"io"
	"log/slog"
)

// Logger is the structured logging capability consumed by application use cases.
type Logger interface {
	Log(context.Context, slog.Level, string, ...any)
}

// Optional injection preserves existing callers without introducing a global logger.
func useLogger(loggers []Logger) Logger {
	if len(loggers) > 0 && loggers[0] != nil {
		return loggers[0]
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
