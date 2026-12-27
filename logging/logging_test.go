package logging

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/mateothegreat/go-config/validation"
	"github.com/mateothegreat/go-multilog/multilog"
	govalidation "github.com/mateothegreat/go-validation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func snapshotConsoleArgs(t *testing.T) {
	t.Helper()
	consoleMu.RLock()
	origLevel := consoleArgs.Level
	origFormat := consoleArgs.Format
	consoleMu.RUnlock()

	t.Cleanup(func() {
		consoleMu.Lock()
		consoleArgs.Level = origLevel
		consoleArgs.Format = origFormat
		consoleMu.Unlock()
	})
}

func readConsoleArgs() (multilog.LogLevel, multilog.Format) {
	consoleMu.RLock()
	defer consoleMu.RUnlock()
	return consoleArgs.Level, consoleArgs.Format
}

func writeTempFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestParseLogLevel(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantLevel multilog.LogLevel
		wantOK    bool
		wantErr   bool
	}{
		{name: "empty", input: "", wantLevel: 0, wantOK: false},
		{name: "whitespace only", input: "   \t\n ", wantLevel: 0, wantOK: false},
		{name: "trace", input: "trace", wantLevel: multilog.TRACE, wantOK: true},
		{name: "debug", input: "debug", wantLevel: multilog.DEBUG, wantOK: true},
		{name: "info", input: "info", wantLevel: multilog.INFO, wantOK: true},
		{name: "warn", input: "warn", wantLevel: multilog.WARN, wantOK: true},
		{name: "warning alias", input: "warning", wantLevel: multilog.WARN, wantOK: true},
		{name: "error", input: "error", wantLevel: multilog.ERROR, wantOK: true},
		{name: "fatal", input: "fatal", wantLevel: multilog.FATAL, wantOK: true},
		{name: "uppercase and whitespace", input: "  DEBUG \t", wantLevel: multilog.DEBUG, wantOK: true},
		{name: "mixed case", input: "\nWaRnInG ", wantLevel: multilog.WARN, wantOK: true},
		{name: "invalid level", input: "verbose", wantErr: true},
		{name: "pipe separated invalid", input: "debug|info", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			level, ok, err := ParseLogLevel(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				assert.False(t, ok)
				assert.Equal(t, multilog.LogLevel(0), level)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.wantLevel, level)
		})
	}
}

func TestParseLogFormat(t *testing.T) {
	tests := []struct {
		name       string
		input      multilog.Format
		wantFormat multilog.Format
		wantOK     bool
		wantErr    bool
	}{
		{name: "empty", input: "", wantFormat: "", wantOK: false},
		{name: "whitespace only", input: "  \t\n ", wantFormat: "", wantOK: false},
		{name: "text", input: multilog.FormatText, wantFormat: multilog.FormatText, wantOK: true},
		{name: "json", input: multilog.FormatJSON, wantFormat: multilog.FormatJSON, wantOK: true},
		{name: "uppercase text with whitespace", input: "  TEXT \n", wantFormat: multilog.FormatText, wantOK: true},
		{name: "mixed case json with whitespace", input: "\tJsOn ", wantFormat: multilog.FormatJSON, wantOK: true},
		{name: "invalid yaml", input: "yaml", wantErr: true},
		{name: "invalid pipe separated", input: "text|json", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			format, ok, err := ParseLogFormat(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "want text or json")
				assert.False(t, ok)
				assert.Equal(t, multilog.Format(""), format)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.wantFormat, format)
		})
	}
}

func TestConfigure(t *testing.T) {
	snapshotConsoleArgs(t)

	t.Run("idempotent repeated calls update level and format", func(t *testing.T) {
		require.NoError(t, Configure(Logging{Level: "warn", Format: multilog.FormatJSON}))
		level, format := readConsoleArgs()
		assert.Equal(t, multilog.WARN, level)
		assert.Equal(t, multilog.FormatJSON, format)

		require.NoError(t, Configure(Logging{Level: "debug", Format: multilog.FormatText}))
		level, format = readConsoleArgs()
		assert.Equal(t, multilog.DEBUG, level)
		assert.Equal(t, multilog.FormatText, format)

		// Repeating the same configuration succeeds without error.
		require.NoError(t, Configure(Logging{Level: "debug", Format: multilog.FormatText}))
		level, format = readConsoleArgs()
		assert.Equal(t, multilog.DEBUG, level)
		assert.Equal(t, multilog.FormatText, format)
	})

	t.Run("empty fields leave current settings unchanged", func(t *testing.T) {
		require.NoError(t, Configure(Logging{Level: "error", Format: multilog.FormatJSON}))

		require.NoError(t, Configure(Logging{Level: "info"}))
		level, format := readConsoleArgs()
		assert.Equal(t, multilog.INFO, level)
		assert.Equal(t, multilog.FormatJSON, format)

		require.NoError(t, Configure(Logging{Format: multilog.FormatText}))
		level, format = readConsoleArgs()
		assert.Equal(t, multilog.INFO, level)
		assert.Equal(t, multilog.FormatText, format)

		require.NoError(t, Configure(Logging{}))
		level, format = readConsoleArgs()
		assert.Equal(t, multilog.INFO, level)
		assert.Equal(t, multilog.FormatText, format)
	})

	t.Run("rejects invalid level without mutating state", func(t *testing.T) {
		require.NoError(t, Configure(Logging{Level: "info", Format: multilog.FormatText}))

		err := Configure(Logging{Level: "invalid", Format: multilog.FormatJSON})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "logging.level")

		level, format := readConsoleArgs()
		assert.Equal(t, multilog.INFO, level)
		assert.Equal(t, multilog.FormatText, format)
	})

	t.Run("rejects invalid format without mutating state", func(t *testing.T) {
		require.NoError(t, Configure(Logging{Level: "info", Format: multilog.FormatText}))

		err := Configure(Logging{Level: "fatal", Format: "xml"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "logging.format")

		level, format := readConsoleArgs()
		assert.Equal(t, multilog.INFO, level)
		assert.Equal(t, multilog.FormatText, format)
	})
}

func TestApplyLogLevel(t *testing.T) {
	snapshotConsoleArgs(t)

	clearEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("LOG_LEVEL", "")
		t.Setenv("LOG_FORMAT", "")
	}

	t.Run("YAML only", func(t *testing.T) {
		clearEnv(t)
		require.NoError(t, Configure(Logging{Level: "trace", Format: multilog.FormatText}))

		path := writeTempFile(t, "config.yaml", "logging:\n  level: warn\n  format: json\n")
		require.NoError(t, ApplyLogLevel(path, Logging{}))

		level, format := readConsoleArgs()
		assert.Equal(t, multilog.WARN, level)
		assert.Equal(t, multilog.FormatJSON, format)
	})

	t.Run("env overrides YAML", func(t *testing.T) {
		t.Setenv("LOG_LEVEL", "error")
		t.Setenv("LOG_FORMAT", "text")
		require.NoError(t, Configure(Logging{Level: "trace", Format: multilog.FormatJSON}))

		path := writeTempFile(t, "config.yaml", "logging:\n  level: debug\n  format: json\n")
		require.NoError(t, ApplyLogLevel(path, Logging{}))

		level, format := readConsoleArgs()
		assert.Equal(t, multilog.ERROR, level)
		assert.Equal(t, multilog.FormatText, format)
	})

	t.Run("whitespace env does not override YAML", func(t *testing.T) {
		t.Setenv("LOG_LEVEL", "   ")
		t.Setenv("LOG_FORMAT", "\t ")
		require.NoError(t, Configure(Logging{Level: "trace", Format: multilog.FormatText}))

		path := writeTempFile(t, "config.yaml", "logging:\n  level: debug\n  format: json\n")
		require.NoError(t, ApplyLogLevel(path, Logging{}))

		level, format := readConsoleArgs()
		assert.Equal(t, multilog.DEBUG, level)
		assert.Equal(t, multilog.FormatJSON, format)
	})

	t.Run("explicit override beats env and YAML", func(t *testing.T) {
		t.Setenv("LOG_LEVEL", "error")
		t.Setenv("LOG_FORMAT", "text")

		path := writeTempFile(t, "config.yaml", "logging:\n  level: debug\n  format: text\n")
		require.NoError(t, ApplyLogLevel(path, Logging{
			Level:  "fatal",
			Format: multilog.FormatJSON,
		}))

		level, format := readConsoleArgs()
		assert.Equal(t, multilog.FATAL, level)
		assert.Equal(t, multilog.FormatJSON, format)
	})

	t.Run("partial override merges with env and YAML", func(t *testing.T) {
		t.Setenv("LOG_LEVEL", "warn")
		t.Setenv("LOG_FORMAT", "")

		path := writeTempFile(t, "config.yaml", "logging:\n  level: debug\n  format: json\n")
		require.NoError(t, ApplyLogLevel(path, Logging{Level: "info"}))

		level, format := readConsoleArgs()
		assert.Equal(t, multilog.INFO, level)
		assert.Equal(t, multilog.FormatJSON, format)
	})

	t.Run("empty file succeeds and preserves current settings", func(t *testing.T) {
		clearEnv(t)
		require.NoError(t, Configure(Logging{Level: "error", Format: multilog.FormatJSON}))

		path := writeTempFile(t, "empty.yaml", "")
		require.NoError(t, ApplyLogLevel(path, Logging{}))

		level, format := readConsoleArgs()
		assert.Equal(t, multilog.ERROR, level)
		assert.Equal(t, multilog.FormatJSON, format)
	})

	t.Run("empty path with env and override", func(t *testing.T) {
		t.Setenv("LOG_LEVEL", "debug")
		t.Setenv("LOG_FORMAT", "json")

		require.NoError(t, ApplyLogLevel("", Logging{Level: "warn"}))

		level, format := readConsoleArgs()
		assert.Equal(t, multilog.WARN, level)
		assert.Equal(t, multilog.FormatJSON, format)
	})

	t.Run("invalid YAML returns ParseError", func(t *testing.T) {
		clearEnv(t)
		path := writeTempFile(t, "bad.yaml", "logging:\n  level: [unclosed\n")

		err := ApplyLogLevel(path, Logging{})
		require.Error(t, err)

		var parseErr *validation.ParseError
		require.ErrorAs(t, err, &parseErr)
		assert.Equal(t, path, parseErr.Filename)
		assert.NotNil(t, parseErr.Unwrap())
	})

	t.Run("missing file returns ParseError", func(t *testing.T) {
		clearEnv(t)
		path := filepath.Join(t.TempDir(), "does-not-exist.yaml")

		err := ApplyLogLevel(path, Logging{})
		require.Error(t, err)

		var parseErr *validation.ParseError
		require.ErrorAs(t, err, &parseErr)
		assert.Equal(t, path, parseErr.Filename)
	})

	t.Run("invalid level returns wrapped error", func(t *testing.T) {
		clearEnv(t)
		path := writeTempFile(t, "bad-level.yaml", "logging:\n  level: bogus\n  format: text\n")

		err := ApplyLogLevel(path, Logging{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "logging.level")
	})

	t.Run("invalid format returns wrapped error", func(t *testing.T) {
		clearEnv(t)
		path := writeTempFile(t, "bad-format.yaml", "logging:\n  level: info\n  format: toml\n")

		err := ApplyLogLevel(path, Logging{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "logging.format")
	})
}

func TestConcurrentConfigureApplyAndLog(t *testing.T) {
	snapshotConsoleArgs(t)
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("LOG_FORMAT", "")

	// Ensure console logger is registered before concurrent logging reads multilog.Loggers.
	require.NoError(t, Configure(Logging{Level: "error", Format: multilog.FormatText}))

	yamlPath := writeTempFile(t, "concurrent.yaml", "logging:\n  level: warn\n  format: json\n")

	const iterations = 100
	var wg sync.WaitGroup

	wg.Add(3)
	go func() {
		defer wg.Done()
		levels := []string{"trace", "debug", "info", "warn", "error", "fatal"}
		formats := []multilog.Format{multilog.FormatText, multilog.FormatJSON}
		for i := 0; i < iterations; i++ {
			err := Configure(Logging{
				Level:  levels[i%len(levels)],
				Format: formats[i%len(formats)],
			})
			assert.NoError(t, err)
		}
	}()

	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			override := Logging{}
			if i%2 == 0 {
				override = Logging{Level: "error", Format: multilog.FormatText}
			}
			err := ApplyLogLevel(yamlPath, override)
			assert.NoError(t, err)
		}
	}()

	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			multilog.Debug("logging.test", "concurrent debug message", map[string]any{
				"iter": i,
			})
		}
	}()

	wg.Wait()
}

func TestLoggingStructValidation(t *testing.T) {
	validLevels := []string{"trace", "debug", "info", "warn", "error", "fatal"}
	validFormats := []multilog.Format{multilog.FormatText, multilog.FormatJSON}

	for _, level := range validLevels {
		for _, format := range validFormats {
			t.Run("valid/"+level+"/"+string(format), func(t *testing.T) {
				cfg := Logging{
					Level:  level,
					Format: format,
				}
				assert.NoError(t, govalidation.Struct(cfg))
			})
		}
	}

	invalidCases := []struct {
		name string
		cfg  Logging
	}{
		{name: "invalid level verbose", cfg: Logging{Level: "verbose", Format: multilog.FormatText}},
		{name: "invalid level pipe", cfg: Logging{Level: "debug|info", Format: multilog.FormatText}},
		{name: "invalid level uppercase", cfg: Logging{Level: "INFO", Format: multilog.FormatText}},
		{name: "invalid format yaml", cfg: Logging{Level: "info", Format: "yaml"}},
		{name: "invalid format pipe", cfg: Logging{Level: "info", Format: "text|json"}},
		{name: "invalid format xml", cfg: Logging{Level: "info", Format: "xml"}},
	}

	for _, tt := range invalidCases {
		t.Run("invalid/"+tt.name, func(t *testing.T) {
			assert.Error(t, govalidation.Struct(tt.cfg))
		})
	}
}
