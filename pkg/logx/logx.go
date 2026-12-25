package logx

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Logger wraps slog.Logger with structured key-value logging plus Printf/Fatal
// helpers for concise service call sites.
type Logger struct {
	slog *slog.Logger
}

// Options controls structured logger output format and level.
type Options struct {
	Component string
	Format    string // "json" or "text" (default: env NETFLOW_LOG_FORMAT or "json")
	Level     string // "debug", "info", "warn", "error" (default: env NETFLOW_LOG_LEVEL or "info")
	Output    io.Writer
}

// New constructs a component-scoped structured logger configured via
// NETFLOW_LOG_FORMAT (default "json"; set "text" for human-readable dev output)
// and NETFLOW_LOG_LEVEL (default "info").
func New(component string) *Logger {
	return NewWithOptions(Options{
		Component: strings.Trim(strings.TrimSpace(component), "[]"),
	})
}

// NewWithOptions constructs a Logger with explicit options (useful in tests).
func NewWithOptions(opts Options) *Logger {
	out := opts.Output
	if out == nil {
		out = os.Stdout
	}
	format := strings.ToLower(strings.TrimSpace(opts.Format))
	if format == "" {
		format = strings.ToLower(strings.TrimSpace(os.Getenv("NETFLOW_LOG_FORMAT")))
	}
	levelStr := strings.ToLower(strings.TrimSpace(opts.Level))
	if levelStr == "" {
		levelStr = strings.ToLower(strings.TrimSpace(os.Getenv("NETFLOW_LOG_LEVEL")))
	}
	level := parseLevel(levelStr)
	hOpts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	if format == "text" {
		handler = slog.NewTextHandler(out, hOpts)
	} else {
		handler = slog.NewJSONHandler(out, hOpts)
	}
	sl := slog.New(handler)
	if comp := strings.TrimSpace(opts.Component); comp != "" {
		sl = sl.With("component", comp)
	}
	return &Logger{slog: sl}
}

func parseLevel(s string) slog.Level {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func (l *Logger) Slog() *slog.Logger {
	if l == nil {
		return slog.Default()
	}
	return l.slog
}

func (l *Logger) With(args ...any) *Logger {
	if l == nil {
		return New("")
	}
	return &Logger{slog: l.slog.With(args...)}
}

func (l *Logger) Debug(msg string, args ...any) {
	if l != nil {
		l.slog.Debug(msg, args...)
	}
}

func (l *Logger) Info(msg string, args ...any) {
	if l != nil {
		l.slog.Info(msg, args...)
	}
}

func (l *Logger) Warn(msg string, args ...any) {
	if l != nil {
		l.slog.Warn(msg, args...)
	}
}

func (l *Logger) Error(msg string, args ...any) {
	if l != nil {
		l.slog.Error(msg, args...)
	}
}

func (l *Logger) Printf(format string, args ...any) {
	if l != nil {
		l.slog.Info(fmt.Sprintf(format, args...))
	}
}

func (l *Logger) Fatal(args ...any) {
	if l != nil {
		l.slog.Error(fmt.Sprint(args...))
	}
	os.Exit(1)
}

func (l *Logger) Fatalf(format string, args ...any) {
	if l != nil {
		l.slog.Error(fmt.Sprintf(format, args...))
	}
	os.Exit(1)
}
