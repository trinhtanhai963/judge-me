package logger

import (
	"context"
	"log/slog"
	"os"
)

func Setup(level string, isProd bool) *slog.Logger {
	var logLevel slog.Level
	err := logLevel.UnmarshalText([]byte(level))
	if err != nil {
		logLevel = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{
		Level: logLevel,
	}

	var handler slog.Handler
	if isProd {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		handler = slog.NewTextHandler(os.Stdout, opts)
	}

	logger := slog.New(handler)
	slog.SetDefault(logger)
	return logger
}

type ctxKey string
const reqIDKey ctxKey = "req_id"

func WithRequestID(ctx context.Context, logger *slog.Logger) *slog.Logger {
	if reqID, ok := ctx.Value(reqIDKey).(string); ok {
		return logger.With("req_id", reqID)
	}
	return logger
}
