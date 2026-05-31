// Package log is the structured logger wrapper used by every Go service.
//
// Discipline:
//   - one logger per service, created in main with New(serviceName)
//   - per-request logger derived in HTTP middleware, attached to ctx
//   - downstream code retrieves via FromContext(ctx)
//
// Never log: tokens, full PII, raw passwords, raw message bodies (mask).
package log

import (
	"context"
	"os"

	"github.com/rs/zerolog"
)

type ctxKey struct{}

// New returns a service-scoped logger writing JSON to stdout.
func New(service string) zerolog.Logger {
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnixMs
	level := zerolog.InfoLevel
	if lvl, err := zerolog.ParseLevel(os.Getenv("LOG_LEVEL")); err == nil && lvl != zerolog.NoLevel {
		level = lvl
	}
	return zerolog.New(os.Stdout).Level(level).With().
		Timestamp().
		Str("service", service).
		Logger()
}

// WithLogger attaches a logger to the context.
func WithLogger(ctx context.Context, l zerolog.Logger) context.Context {
	return context.WithValue(ctx, ctxKey{}, &l)
}

// FromContext retrieves the logger attached to ctx, or a no-op logger.
// Returns a pointer so callers can chain `.Error().Msg(...)` etc. directly
// (zerolog's level methods have pointer receivers).
func FromContext(ctx context.Context) *zerolog.Logger {
	if l, ok := ctx.Value(ctxKey{}).(*zerolog.Logger); ok {
		return l
	}
	nop := zerolog.Nop()
	return &nop
}
