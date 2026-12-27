package logging

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/mateothegreat/go-config/validation"
	"github.com/mateothegreat/go-multilog/multilog"
	"gopkg.in/yaml.v3"
)

var (
	// consoleMu guards consoleRegistered and all reads and writes to consoleArgs.
	consoleMu sync.RWMutex

	// consoleRegistered tracks whether the console logger has been registered with multilog.
	consoleRegistered bool

	// consoleArgs is the live configuration of the console logger. Its Level and Format are updated
	// by Configure and ApplyLogLevel under consoleMu, which is why it is kept here rather than inlined.
	consoleArgs = &multilog.NewConsoleLoggerArgs{
		Level:  multilog.TRACE,
		Format: multilog.FormatText,
	}
)

// Logging holds the logging settings read from the `logging` section of a config file or from the
// LOG_LEVEL and LOG_FORMAT environment variables. Embed or nest it in your config type to have the
// level and format applied before the rest of the configuration is loaded.
type Logging struct {
	Level  string          `yaml:"level"  env:"LOG_LEVEL"  env-default:"info" validate:"oneof=trace debug info warn error fatal"`
	Format multilog.Format `yaml:"format" env:"LOG_FORMAT" env-default:"text" validate:"oneof=text json"`
}

// ParseLogLevel maps a level name to a multilog level, ignoring case. An empty name is not an
// error: it returns ok false so the logger keeps its current level.
func ParseLogLevel(name string) (level multilog.LogLevel, ok bool, err error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "":
		return 0, false, nil
	case "trace":
		return multilog.TRACE, true, nil
	case "debug":
		return multilog.DEBUG, true, nil
	case "info":
		return multilog.INFO, true, nil
	case "warn", "warning":
		return multilog.WARN, true, nil
	case "error":
		return multilog.ERROR, true, nil
	case "fatal":
		return multilog.FATAL, true, nil
	default:
		return 0, false, fmt.Errorf(
			"unknown log level %q: want trace, debug, info, warn, error, or fatal",
			name,
		)
	}
}

// ParseLogFormat maps a format name to a multilog format, ignoring case and surrounding whitespace.
// An empty format is not an error: it returns ok false so the logger keeps its current format.
func ParseLogFormat(format multilog.Format) (parsed multilog.Format, ok bool, err error) {
	switch strings.ToLower(strings.TrimSpace(string(format))) {
	case "":
		return "", false, nil
	case "text":
		return multilog.FormatText, true, nil
	case "json":
		return multilog.FormatJSON, true, nil
	default:
		return "", false, fmt.Errorf("unknown log format %q: want text or json", format)
	}
}

// ensureConsoleLoggerLocked registers the console logger with multilog once and wraps its Log
// function so reads of consoleArgs synchronize with concurrent updates.
// Callers must hold consoleMu.Lock().
func ensureConsoleLoggerLocked() {
	if consoleRegistered {
		return
	}

	cl := multilog.NewConsoleLogger(consoleArgs)
	origLog := cl.Log
	cl.Log = func(level multilog.LogLevel, group string, message string, v map[string]interface{}) {
		consoleMu.RLock()
		defer consoleMu.RUnlock()
		origLog(level, group, message, v)
	}

	_ = multilog.RegisterLogger(multilog.LoggerConsole, cl)
	consoleRegistered = true
}

// Configure validates cfg and applies its non-empty level and format to the console logger,
// registering the console logger with multilog if it has not been registered yet.
func Configure(cfg Logging) error {
	parsedLevel, levelOK, err := ParseLogLevel(cfg.Level)
	if err != nil {
		return fmt.Errorf("logging.level: %w", err)
	}

	parsedFormat, formatOK, err := ParseLogFormat(cfg.Format)
	if err != nil {
		return fmt.Errorf("logging.format: %w", err)
	}

	consoleMu.Lock()
	defer consoleMu.Unlock()

	ensureConsoleLoggerLocked()

	if levelOK {
		consoleArgs.Level = parsedLevel
	}
	if formatOK {
		consoleArgs.Format = parsedFormat
	}

	return nil
}

// ApplyLogLevel reads only the logging section from the file at path and from the environment
// (LOG_LEVEL, LOG_FORMAT), then applies any non-empty fields from override and updates the console
// logger. It runs before the full config is layered so that everything logged during loading
// already respects the configured level and format.
func ApplyLogLevel(path string, override Logging) error {
	var doc struct {
		Logging Logging `yaml:"logging"`
	}

	if path != "" {
		if err := decodeYAMLFile(path, &doc); err != nil {
			return &validation.ParseError{Filename: path, Err: err}
		}
	}

	level := doc.Logging.Level
	format := doc.Logging.Format

	if envLevel, ok := os.LookupEnv("LOG_LEVEL"); ok && strings.TrimSpace(envLevel) != "" {
		level = envLevel
	}
	if envFormat, ok := os.LookupEnv("LOG_FORMAT"); ok && strings.TrimSpace(envFormat) != "" {
		format = multilog.Format(envFormat)
	}

	if strings.TrimSpace(override.Level) != "" {
		level = override.Level
	}
	if strings.TrimSpace(string(override.Format)) != "" {
		format = override.Format
	}

	return Configure(Logging{
		Level:  level,
		Format: format,
	})
}

// decodeYAMLFile decodes a YAML document from the file at path into target.
// Returns nil on success, or an error if the file cannot be opened or decoded.
// Empty files (io.EOF) are treated as empty documents and return nil.
func decodeYAMLFile(path string, target any) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	if err := yaml.NewDecoder(file).Decode(target); err != nil && !errors.Is(err, io.EOF) {
		return err
	}

	return nil
}

// convertLevelToString converts a multilog.LogLevel to its string representation.
func convertLevelToString(level multilog.LogLevel) string {
	switch level {
	case multilog.TRACE:
		return "trace"
	case multilog.DEBUG:
		return "debug"
	case multilog.INFO:
		return "info"
	case multilog.WARN:
		return "warn"
	case multilog.ERROR:
		return "error"
	case multilog.FATAL:
		return "fatal"
	default:
		return ""
	}
}
