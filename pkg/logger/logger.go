package logger

import (
	"os"

	"github.com/rs/zerolog"
)

var log zerolog.Logger

func init() {
	log = zerolog.New(os.Stderr).With().Timestamp().Logger()
}

// Info logs an info level message
func Info(msg string, fields map[string]interface{}) {
	event := log.Info()
	for k, v := range fields {
		event = event.Any(k, v)
	}
	event.Msg(msg)
}

// Debug logs a debug level message
func Debug(msg string, fields map[string]interface{}) {
	event := log.Debug()
	for k, v := range fields {
		event = event.Any(k, v)
	}
	event.Msg(msg)
}

// Warn logs a warning level message
func Warn(msg string, fields map[string]interface{}) {
	event := log.Warn()
	for k, v := range fields {
		event = event.Any(k, v)
	}
	event.Msg(msg)
}

// Error logs an error level message
func Error(msg string, fields map[string]interface{}) {
	event := log.Error()
	for k, v := range fields {
		event = event.Any(k, v)
	}
	event.Msg(msg)
}

// SetLevel sets the log level
func SetLevel(level zerolog.Level) {
	zerolog.SetGlobalLevel(level)
}
