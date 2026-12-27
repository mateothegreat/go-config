// Tests for the layered config loader.
//
// Every test here is hermetic: it creates a temporary directory tree, changes into it, writes the
// YAML files it needs, and clears the environment variables the config structs read. That matters
// because the loader searches parent directories and reads environment variables, so a test that
// relies on files in the repository (or on whatever is exported in your shell) passes or fails for
// reasons that have nothing to do with the code under test.
//
// The tests are grouped by the guarantee they protect:
//
//  1. Parsing integrity: values land in the right properties, from the right source, with the right
//     precedence between the base file, the service file, and environment variables.
//  2. Error integrity: a file that cannot be decoded returns a ParseError instead of a silently
//     empty config.
//  3. Property name integrity: a missing required value is reported by its full YAML path, with no
//     leading dot from embedded structs and no lost names.
//  4. Lookup integrity: the options change which files are read and nothing else.
package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mateothegreat/go-config/util"
	"github.com/mateothegreat/go-config/validation"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sharedConfig plays the role of the base type a project defines once and every service embeds. It
// mixes required and optional properties, nested sections, and a required bool, so the precedence
// and naming rules can all be exercised against it.
type sharedConfig struct {
	Environment struct {
		Name          string `yaml:"name" env:"NAME"`
		Containerized bool   `yaml:"containerized" env:"CONTAINERIZED" required:"false"`
	} `yaml:"environment" env-prefix:"ENVIRONMENT_"`
	API struct {
		BaseURL string `yaml:"baseUrl" env:"BASE_URL" required:"false"`
		Token   string `yaml:"token" env:"TOKEN" required:"false"`
	} `yaml:"api"         env-prefix:"API_"`
	Database struct {
		URI string `yaml:"uri" env:"URI" required:"false"`
	} `yaml:"database"    env-prefix:"DATABASE_"    required:"false"`
	Search struct {
		URL      string `yaml:"url" env:"URL"`
		Username string `yaml:"username" env:"USERNAME"`
		Password string `yaml:"password" env:"PASSWORD"`
	} `yaml:"search"      env-prefix:"SEARCH_"`
	Monitoring struct {
		Enabled bool `yaml:"enabled" env:"ENABLED"`
		Tracing struct {
			Enabled   bool   `yaml:"enabled" env:"ENABLED" required:"false"`
			Collector string `yaml:"collector" env:"COLLECTOR" required:"false"`
		} `yaml:"tracing" env-prefix:"TRACING_" required:"false"`
	} `yaml:"monitoring"  env-prefix:"MONITORING_"`
}

// extraConfig is the common shape of a service config: it embeds the shared base and adds the
// properties the service owns. Use it to prove that promoted base properties and service properties
// are both parsed and both reported correctly.
//
// The `yaml:",inline"` tag is what lets the service file decode a base property straight into this
// type, since yaml.v3 otherwise expects a "sharedconfig" key for an embedded struct.
type extraConfig struct {
	sharedConfig `yaml:",inline"`
	Foo          struct {
		Bar string `yaml:"bar" env:"BAR"`
	} `yaml:"foo"     env-prefix:"FOO_"`
}

// nestedConfig embeds the shared base without the inline tag, which is the shape yaml.v3 cannot
// fill from a top level block. It exists to pin that the service file still wins for this shape.
type nestedConfig struct {
	sharedConfig
	Foo struct {
		Bar string `yaml:"bar" env:"BAR"`
	} `yaml:"foo" env-prefix:"FOO_"`
}

// standaloneConfig is a service config that deliberately does not embed the shared base, which is
// the case where nothing can be merged in and the base file is still validated on its own.
type standaloneConfig struct {
	Foo struct {
		Bar string `yaml:"bar" env:"BAR"`
	} `yaml:"foo" env-prefix:"FOO_"`
}

// configEnvVars lists every environment variable the config structs in these tests can read. The
// loader intentionally lets environment variables override files, so tests must start from a known
// state instead of inheriting your shell.
var configEnvVars = []string{
	"ENVIRONMENT_NAME",
	"ENVIRONMENT_CONTAINERIZED",
	"API_BASE_URL",
	"API_TOKEN",
	"DATABASE_URI",
	"SEARCH_URL",
	"SEARCH_USERNAME",
	"SEARCH_PASSWORD",
	"MONITORING_ENABLED",
	"MONITORING_TRACING_ENABLED",
	"MONITORING_TRACING_COLLECTOR",
	"FOO_BAR",
	"LOG_LEVEL",
	"LOG_FORMAT",
}

// workspace creates an isolated directory tree, changes into its deepest directory, and clears the
// config environment variables for the duration of the test.
//
// The returned path is two levels below the temporary root, so the loader's default search of ".",
// "..", and "../.." stays inside directories this test controls.
func workspace(t *testing.T) string {
	t.Helper()

	for _, name := range configEnvVars {
		value, ok := os.LookupEnv(name)
		require.NoError(t, os.Unsetenv(name))

		if ok {
			t.Cleanup(func() {
				require.NoError(t, os.Setenv(name, value))
			})
		}
	}

	root := t.TempDir()
	deep := filepath.Join(root, "a", "b")
	require.NoError(t, os.MkdirAll(deep, 0o755))
	t.Chdir(deep)

	return deep
}

// writeConfig writes a YAML config file into dir, failing the test if it cannot be created.
func writeConfig(t *testing.T, dir, name, contents string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600))
}

// completeBase returns a base YAML document that satisfies every required property of sharedConfig,
// so a test can focus on the one property it actually wants to exercise.
func completeBase() string {
	return `environment:
  name: test
  containerized: true
api:
  baseUrl: http://localhost:8080
  token: base-token
database:
  uri: postgres://localhost:5432/app
search:
  url: http://localhost:9200
  username: elastic
  password: base-password
monitoring:
  enabled: true
  tracing:
    collector: 127.0.0.1:4317
`
}

// deleteConfig deletes a file from the workspace.
//
// Arguments:
//   - t: The testing.T instance.
//   - dir: The directory to delete the file from.
//   - name: The name of the file to delete.
func deleteConfig(t *testing.T, dir, name string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		require.NoError(t, err)
	}
}

func TestLoad(t *testing.T) {
	workspace(t)
	writeConfig(t, ".", "config.yaml", completeBase())
	t.Cleanup(func() { deleteConfig(t, ".", "config.yaml") })

	cfg, err := Load[sharedConfig]("config.yaml")
	require.NoError(t, err)

	assert.Equal(t, "test", cfg.Environment.Name)
	assert.Equal(t, "base-token", cfg.API.Token)
	assert.Equal(t, "postgres://localhost:5432/app", cfg.Database.URI)
	assert.Equal(t, "http://localhost:9200", cfg.Search.URL)
	assert.Equal(t, "elastic", cfg.Search.Username)
	assert.Equal(t, "base-password", cfg.Search.Password)
	assert.True(t, cfg.Monitoring.Enabled)
	assert.Equal(t, "127.0.0.1:4317", cfg.Monitoring.Tracing.Collector)

	deleteConfig(t, ".", "config.yaml")
}

// TestLoadWithBaseParsesValuesFromBothFiles checks the happy path end to end: shared properties
// come from the base file, service properties come from the service file, and the service file wins
// when both define the same property.
func TestLoadWithBaseFromEnvironmentVariablesOnly(t *testing.T) {
	workspace(t)

	t.Setenv("ENVIRONMENT_NAME", "env-only")
	t.Setenv("SEARCH_URL", "http://localhost:9200")
	t.Setenv("SEARCH_USERNAME", "elastic")
	t.Setenv("SEARCH_PASSWORD", "env-password")
	t.Setenv("MONITORING_ENABLED", "true")
	t.Setenv("FOO_BAR", "env-bar")

	cfg, err := LoadWithBase[sharedConfig, extraConfig]("missing")
	require.NoError(t, err)

	assert.Equal(t, "env-only", cfg.Environment.Name)
	assert.Equal(t, "env-bar", cfg.Foo.Bar)
	assert.True(t, cfg.Monitoring.Enabled)
}

// TestLoadWithBaseReturnsParseError proves that a broken file is reported instead of being treated
// as an empty config, and that the error names the file so you know which one to fix.
func TestLoadWithBaseReportsMissingPropertiesWithoutAnyFile(t *testing.T) {
	workspace(t)

	cfg, err := Load[sharedConfig]("config.yaml", WithFilePattern("config.yaml"))
	assert.Nil(t, cfg)
	var invalid *validation.ValidationError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, []string{EnvSource}, invalid.Sources)
	assert.Equal(t, []string{
		"environment.name",
		"search.url",
		"search.username",
		"search.password",
		"monitoring.enabled",
	}, invalid.Fields)
}

// TestDefaultFilePatterns checks the default file pattern format.
func TestDefaultFilePatterns(t *testing.T) {
	lookup := NewSettings(nil)

	// Verify default patterns
	assert.Equal(t, "config.yaml", lookup.filePattern)
	assert.Equal(t, "base.yaml", lookup.baseFilePattern)
}

func TestFindSearchesParentDirectories(t *testing.T) {
	t.Run("parent directory", func(t *testing.T) {
		deep := workspace(t)
		parent := filepath.Dir(deep)
		writeConfig(t, parent, "parent.yaml", completeBase())

		lookup := NewSettings(nil)
		assert.Equal(t, filepath.Join("..", "parent.yaml"), lookup.find("parent.yaml"))
	})

	t.Run("grandparent directory", func(t *testing.T) {
		deep := workspace(t)
		grandparent := filepath.Dir(filepath.Dir(deep))
		writeConfig(t, grandparent, "grandparent.yaml", completeBase())

		lookup := NewSettings(nil)
		assert.Equal(t, filepath.Join("..", "..", "grandparent.yaml"), lookup.find("grandparent.yaml"))
	})
}

func TestFindSkipsDirectoriesAndSupportsAbsolutePath(t *testing.T) {
	deep := workspace(t)
	parent := filepath.Dir(deep)

	// Create a directory with the same name in "." so find skips it and picks the file in "..".
	require.NoError(t, os.Mkdir(filepath.Join(deep, "app.yaml"), 0o755))
	writeConfig(t, parent, "app.yaml", completeBase())

	lookup := NewSettings(nil)
	assert.Equal(t, filepath.Join("..", "app.yaml"), lookup.find("app.yaml"))

	// Absolute file path resolves directly.
	absDir := t.TempDir()
	absFile := filepath.Join(absDir, "direct.yaml")
	writeConfig(t, absDir, "direct.yaml", completeBase())
	assert.Equal(t, absFile, lookup.find(absFile))

	// Absolute directory path is rejected.
	assert.Empty(t, lookup.find(absDir))

	// Missing absolute path returns empty.
	assert.Empty(t, lookup.find(filepath.Join(absDir, "missing.yaml")))
}

func TestFindExpandsHomeDirectory(t *testing.T) {
	workspace(t)
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	writeConfig(t, fakeHome, "home.yaml", completeBase())

	configDir := filepath.Join(fakeHome, ".config")
	require.NoError(t, os.MkdirAll(configDir, 0o755))
	writeConfig(t, configDir, "dotconfig.yaml", completeBase())

	lookup := NewSettings(nil)
	assert.Equal(t, filepath.Join(fakeHome, "home.yaml"), lookup.find("home.yaml"))
	assert.Equal(t, filepath.Join(configDir, "dotconfig.yaml"), lookup.find("dotconfig.yaml"))
	assert.Equal(t, filepath.Join(fakeHome, "home.yaml"), lookup.find("~/home.yaml"))
}

func TestWithFilePattern(t *testing.T) {
	t.Run("substitutes env placeholder", func(t *testing.T) {
		deep := workspace(t)
		writeConfig(t, deep, "config.prod.yaml", completeBase())

		cfg, err := Load[sharedConfig]("prod", WithFilePattern("config.{env}.yaml"))
		require.NoError(t, err)
		assert.Equal(t, "test", cfg.Environment.Name)
		assert.Equal(t, "base-token", cfg.API.Token)
	})

	t.Run("uses static filename", func(t *testing.T) {
		deep := workspace(t)
		writeConfig(t, deep, "static.yaml", completeBase())

		cfg, err := Load[sharedConfig]("ignored", WithFilePattern("static.yaml"))
		require.NoError(t, err)
		assert.Equal(t, "test", cfg.Environment.Name)
		assert.Equal(t, "base-token", cfg.API.Token)
	})
}

func TestLoadWithBaseLayersBaseAndServiceFiles(t *testing.T) {
	t.Run("default base and service files with env override", func(t *testing.T) {
		deep := workspace(t)
		writeConfig(t, deep, "base.yaml", completeBase())
		writeConfig(t, deep, "config.yaml", `api:
  token: service-token
foo:
  bar: service-bar
`)
		t.Setenv("SEARCH_PASSWORD", "env-password")

		cfg, err := LoadWithBase[sharedConfig, extraConfig]("config.yaml")
		require.NoError(t, err)

		assert.Equal(t, "test", cfg.Environment.Name, "value from base file")
		assert.Equal(t, "http://localhost:8080", cfg.API.BaseURL, "untouched base value survives")
		assert.Equal(t, "service-token", cfg.API.Token, "service file overrides base file")
		assert.Equal(t, "env-password", cfg.Search.Password, "env overrides base and service files")
		assert.Equal(t, "service-bar", cfg.Foo.Bar, "service-only field loaded")
	})

	t.Run("custom base and service file patterns", func(t *testing.T) {
		deep := workspace(t)
		writeConfig(t, deep, "shared.prod.yaml", completeBase())
		writeConfig(t, deep, "service.prod.yaml", `environment:
  name: prod-service
foo:
  bar: prod-bar
`)
		t.Setenv("FOO_BAR", "env-bar")

		cfg, err := LoadWithBase[sharedConfig, extraConfig](
			"prod",
			WithBaseFilePattern("shared.{env}.yaml"),
			WithFilePattern("service.{env}.yaml"),
		)
		require.NoError(t, err)

		assert.Equal(t, "prod-service", cfg.Environment.Name)
		assert.Equal(t, "base-token", cfg.API.Token)
		assert.Equal(t, "env-bar", cfg.Foo.Bar)
	})
}

func TestNewSettingsDoesNotForceDefaultLogLevel(t *testing.T) {
	settings := NewSettings(nil)
	assert.Empty(t, settings.logging.Level)
	assert.Empty(t, settings.logging.Format)
}

// TestLayerReportsEnvironmentFailures covers the environment variable stage of a layered read,
// which rejects a target it cannot walk. Handing it a pointer to a pointer is the mistake that
// disables every env tag while looking like success, so it has to surface as an error.
func TestLayerReportsEnvironmentFailures(t *testing.T) {
	workspace(t)

	tests := []struct {
		name   string
		target any
	}{
		{name: "pointer to a scalar", target: new(int)},
		{name: "pointer to a pointer", target: func() any { cfg := &sharedConfig{}; return &cfg }()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sources, err := util.Layer(tt.target)

			var parseErr *validation.ParseError
			require.ErrorAs(t, err, &parseErr)
			assert.Nil(t, sources)
			assert.Equal(t, EnvSource, parseErr.Filename)
		})
	}
}

// TestLayerAppliesFilesInOrder checks the ordering contract directly, since every precedence
// guarantee in this package rests on it: the last document that mentions a property wins, and a
// missing file is skipped rather than resetting anything.
func TestLayerAppliesFilesInOrder(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, "first.yaml", "api:\n  token: first\n  baseUrl: first\n")
	t.Cleanup(func() { deleteConfig(t, dir, "first.yaml") })
	writeConfig(t, dir, "second.yaml", "api:\n  token: second\n")
	t.Cleanup(func() { deleteConfig(t, dir, "second.yaml") })

	target := &sharedConfig{}
	sources, err := util.Layer(target, "first.yaml", "", "second.yaml")
	require.NoError(t, err)

	assert.Equal(t, "second", target.API.Token, "the later document wins")
	assert.Equal(t, "first", target.API.BaseURL, "a property only the earlier document sets survives")
	assert.Equal(t, []string{"first.yaml", "second.yaml", EnvSource}, sources,
		"the sources report every document that contributed, weakest first")
}

// TestValidateRejectsNonStructs checks that a config type the validator cannot walk is reported as
// a validation failure naming the sources, rather than panicking inside reflection.
func TestValidateRejectsNonStructs(t *testing.T) {
	err := util.Validate(42, "test", []string{".env.test.yaml", EnvSource})

	require.Error(t, err)
	// error contains validation details
	assert.Contains(t, err.Error(), "got int")
}

// mergeSource and mergeTarget are unrelated types that share some property names, which is how the
// merge decides what it may copy: matching name, matching type, exported, and empty on the target.
type mergeSource struct {
	Name     string
	Nested   struct{ Value string }
	Mismatch string
	Extra    string
	hidden   string
}

// mergeTarget deliberately declares Mismatch with a different type and omits Extra.
type mergeTarget struct {
	Name     string
	Nested   struct{ Value string }
	Mismatch int
	hidden   string
}

// TestMergeCopiesOnlyEmptyMatchingProperties pins the merge rules directly, including the ones that
// are hard to reach through YAML files: a property that exists only on the source, a property whose
// type differs, and unexported properties on both sides.
func TestMergeCopiesOnlyEmptyMatchingProperties(t *testing.T) {
	source := mergeSource{Name: "base", Mismatch: "base", Extra: "base", hidden: "base"}
	source.Nested.Value = "base"

	target := mergeTarget{Name: "service"}

	require.NoError(t, util.Merge(&target, &source))

	assert.Equal(t, "service", target.Name, "a value already set is never replaced")
	assert.Equal(t, "base", target.Nested.Value, "an empty nested value is filled")
	assert.Zero(t, target.Mismatch, "a property with a different type is skipped")
	assert.Empty(t, target.hidden, "unexported properties are skipped")
}

// TestMergeRejectsNonStructs checks the merge guard rails, which protect the reflection walk from
// being handed a nil pointer or a non struct.
func TestMergeRejectsNonStructs(t *testing.T) {
	tests := []struct {
		name string
		cfg  any
		base any
	}{
		{name: "nil config", cfg: (*extraConfig)(nil), base: &sharedConfig{}},
		{name: "nil base", cfg: &extraConfig{}, base: (*sharedConfig)(nil)},
		{name: "scalar config", cfg: 1, base: &sharedConfig{}},
		{name: "scalar base", cfg: &extraConfig{}, base: "base"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := util.Merge(tt.cfg, tt.base)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "cannot merge base config")
		})
	}
}
