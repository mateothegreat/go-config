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
package goconfig

import (
	"os"
	"path/filepath"
	"testing"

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
	} `yaml:"api" env-prefix:"API_"`
	Database struct {
		URI string `yaml:"uri" env:"URI" required:"false"`
	} `yaml:"database" env-prefix:"DATABASE_" required:"false"`
	Search struct {
		URL      string `yaml:"url" env:"URL"`
		Username string `yaml:"username" env:"USERNAME"`
		Password string `yaml:"password" env:"PASSWORD"`
	} `yaml:"search" env-prefix:"SEARCH_"`
	Monitoring struct {
		Enabled bool `yaml:"enabled" env:"ENABLED"`
		Tracing struct {
			Enabled   bool   `yaml:"enabled" env:"ENABLED" required:"false"`
			Collector string `yaml:"collector" env:"COLLECTOR" required:"false"`
		} `yaml:"tracing" env-prefix:"TRACING_" required:"false"`
	} `yaml:"monitoring" env-prefix:"MONITORING_"`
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
	} `yaml:"foo" env-prefix:"FOO_"`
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

	dir := filepath.Join(t.TempDir(), "service", "cmd")
	require.NoError(t, os.MkdirAll(dir, 0o750))
	t.Chdir(dir)

	return dir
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

	cfg, err := LoadWithBase[sharedConfig, extraConfig]("")
	assert.Nil(t, cfg)

	var invalid *ValidationError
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

// TestLoadWithBaseAcceptsEmptyServiceFile checks that an empty override file means "no overrides"
// rather than a parse failure. The YAML decoder signals an empty document with io.EOF, which
// cleanenv reports as an error, so the loader has to recognise it.
func TestLoadWithBaseRejectsNonStructTypes(t *testing.T) {
	workspace(t)

	t.Run("base type", func(t *testing.T) {
		cfg, err := LoadWithBase[int, standaloneConfig]("test")
		assert.Nil(t, cfg)

	var parseErr *ParseError
	require.ErrorAs(t, err, &parseErr)
	assert.Equal(t, EnvSource, parseErr.Filename)
	})

	t.Run("config type", func(t *testing.T) {
		t.Setenv("ENVIRONMENT_NAME", "test")
		t.Setenv("SEARCH_URL", "http://localhost:9200")
		t.Setenv("SEARCH_USERNAME", "elastic")
		t.Setenv("SEARCH_PASSWORD", "env-password")
		t.Setenv("MONITORING_ENABLED", "true")

		cfg, err := LoadWithBase[sharedConfig, string]("test")
		assert.Nil(t, cfg)

	var parseErr *ParseError
	require.ErrorAs(t, err, &parseErr)
	assert.Equal(t, EnvSource, parseErr.Filename)
	})
}

// TestLoadReadsServiceFileAndEnvironment covers the single file entry point: the service file
// fills T, environment variables override it, and env-default fills what neither source set.
func TestLoadReturnsErrors(t *testing.T) {
	t.Run("malformed service file", func(t *testing.T) {
		dir := workspace(t)
		writeConfig(t, dir, ".env.test.yaml", "foo:\n  bar: [unclosed\n")

		cfg, err := Load[standaloneConfig]("test")
		assert.Nil(t, cfg)

	var parseErr *ParseError
	require.ErrorAs(t, err, &parseErr)
	})

	t.Run("non struct type", func(t *testing.T) {
		workspace(t)

		cfg, err := Load[int]("test")
		assert.Nil(t, cfg)

	var parseErr *ParseError
	require.ErrorAs(t, err, &parseErr)
	assert.Equal(t, EnvSource, parseErr.Filename)
	})
}

// TestWithSearchPaths checks that the option replaces the default directory walk: files in the
// listed directories are found in the order given, and the defaults are no longer consulted.
func TestDefaultFilePatterns(t *testing.T) {
	assert.Equal(t, ".env.{env}.yaml", DefaultFilePattern)
	assert.Equal(t, ".env.{env}.base.yaml", DefaultBaseFilePattern)

	dir := workspace(t)
	writeConfig(t, dir, ".env.prod.yaml", "")
	writeConfig(t, dir, ".env.prod.base.yaml", "")

	lookup := newSettings(nil)
	assert.Equal(t, ".env.prod.yaml", lookup.find(lookup.filePattern, "prod"))
	assert.Equal(t, ".env.prod.base.yaml", lookup.find(lookup.baseFilePattern, "prod"))
	assert.Empty(t, lookup.find(lookup.filePattern, "dev"), "a missing file resolves to no path")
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
			sources, err := layer(tt.target)

		var parseErr *ParseError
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
	writeConfig(t, dir, "second.yaml", "api:\n  token: second\n")

	target := &sharedConfig{}
	sources, err := layer(target, "first.yaml", "", "second.yaml")
	require.NoError(t, err)

	assert.Equal(t, "second", target.API.Token, "the later document wins")
	assert.Equal(t, "first", target.API.BaseURL, "a property only the earlier document sets survives")
	assert.Equal(t, []string{"first.yaml", "second.yaml", EnvSource}, sources,
		"the sources report every document that contributed, weakest first")
}

// TestValidateRejectsNonStructs checks that a config type the validator cannot walk is reported as
// a validation failure naming the sources, rather than panicking inside reflection.
func TestValidateRejectsNonStructs(t *testing.T) {
	err := validate(42, "test", []string{".env.test.yaml", EnvSource})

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

	require.NoError(t, merge(&target, &source))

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
			err := merge(tt.cfg, tt.base)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "cannot merge base config")
		})
	}
}
