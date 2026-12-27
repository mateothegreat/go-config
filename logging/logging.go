package logging

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mateothegreat/go-config/validation"
	"github.com/mateothegreat/go-multilog/multilog"
	"gopkg.in/yaml.v3"
)

// consoleArgs is the live configuration of the console logger. Its Level is lowered or raised by
// applyLogLevel once the config has been read, which is why it is kept here rather than inlined.
var consoleArgs = &multilog.NewConsoleLoggerArgs{
	Level:  multilog.TRACE,
	Format: multilog.FormatText,
}

// Logging holds the logging settings read from the `logging` section of a config file or from the
// LOG_LEVEL environment variable. Embed or nest it in your config type to have the level applied
// before the rest of the configuration is loaded.
type Logging struct {
	Level  string          `yaml:"level"  env:"LOG_LEVEL"  env-default:"info" validate:"oneof=debug|info|warn|error"`
	Format multilog.Format `yaml:"format" env:"LOG_FORMAT" env-default:"text" validate:"oneof=text|json"`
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

// applyLogLevel reads only the logging section from the file at path and from the environment, then
// sets the console logger level. A level passed with WithLogging wins over both. It runs before the
// full config is layered so that everything logged during loading already respects the level.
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
	if override.Level != "" {
		level = override.Level
	}

	parsed, ok, err := ParseLogLevel(level)
	if err != nil {
		return fmt.Errorf("logging.level: %w", err)
	}

	if ok {
		consoleArgs.Level = parsed
	}

	return nil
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
