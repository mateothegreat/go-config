package config

import (
	"testing"

	"github.com/mateothegreat/go-config/logging"
	"github.com/mateothegreat/go-multilog/multilog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type builderTestConfig struct {
	Name string `yaml:"name" env:"BUILDER_TEST_NAME"`
}

func TestPluginBuilderWithLoggingIdempotent(t *testing.T) {
	t.Setenv("BUILDER_TEST_NAME", "ok")

	require.NotPanics(t, func() {
		for _, level := range []string{"debug", "info", "warn"} {
			cfg := &builderTestConfig{}
			err := LoadWithPlugins().
				WithLogging(logging.Logging{
					Level:  level,
					Format: multilog.FormatText,
				}).
				WithLogging(logging.Logging{
					Level:  level,
					Format: multilog.FormatJSON,
				}).
				Build(cfg)
			require.NoError(t, err)
		}
	})
}

func TestPluginBuilderWithLoggingInvalidLevelReturnsError(t *testing.T) {
	cfg := &builderTestConfig{}

	var err error
	require.NotPanics(t, func() {
		err = LoadWithPlugins().
			WithLogging(logging.Logging{
				Level:  "not-a-valid-level",
				Format: multilog.FormatText,
			}).
			Build(cfg)
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not-a-valid-level")
}

func TestPluginBuilderWithOptionsAppliesLogging(t *testing.T) {
	t.Run("invalid level returns error", func(t *testing.T) {
		cfg := &builderTestConfig{}
		err := LoadWithPlugins().
			WithOptions(WithLogging(logging.Logging{
				Level:  "bogus",
				Format: multilog.FormatText,
			})).
			Build(cfg)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bogus")
	})

	t.Run("valid level succeeds", func(t *testing.T) {
		cfg := &builderTestConfig{}
		err := LoadWithPlugins().
			WithOptions(WithLogging(logging.Logging{
				Level:  "info",
				Format: multilog.FormatText,
			})).
			Build(cfg)
		require.NoError(t, err)
	})
}
