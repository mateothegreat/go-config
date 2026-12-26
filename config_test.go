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
	"strings"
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
func TestLoadWithBaseParsesValuesFromBothFiles(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", completeBase())
	writeConfig(t, dir, ".env.test.yaml", `api:
  token: service-token
foo:
  bar: baz
`)

	cfg, err := LoadWithBase[sharedConfig, extraConfig]("test")
	require.NoError(t, err)
	require.NotNil(t, cfg)

	assert.Equal(t, "test", cfg.Environment.Name, "scalar from the base file")
	assert.True(t, cfg.Environment.Containerized, "bool from the base file")
	assert.Equal(t, "base-password", cfg.Search.Password, "nested property from the base file")
	assert.Equal(t, "127.0.0.1:4317", cfg.Monitoring.Tracing.Collector, "twice nested base property")
	assert.Equal(t, "baz", cfg.Foo.Bar, "property owned by the service")
	assert.Equal(t, "service-token", cfg.API.Token, "service file overrides the base file")
	assert.Equal(t, "http://localhost:8080", cfg.API.BaseURL,
		"sibling base property survives a partial override")
}

// TestLoadWithBaseMergesOnlyEmptyProperties pins the merge direction. A section defined in the
// service file must not wipe out the base values of its sibling properties, and a service value
// must never be replaced by the base value.
func TestLoadWithBaseMergesOnlyEmptyProperties(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", completeBase())
	writeConfig(t, dir, ".env.test.yaml", `environment:
  name: service
search:
  password: service-password
foo:
  bar: baz
`)

	cfg, err := LoadWithBase[sharedConfig, extraConfig]("test")
	require.NoError(t, err)

	assert.Equal(t, "service", cfg.Environment.Name)
	assert.Equal(t, "service-password", cfg.Search.Password)
	assert.Equal(t, "elastic", cfg.Search.Username, "untouched sibling keeps the base value")
	assert.Equal(t, "http://localhost:9200", cfg.Search.URL)
}

// TestLoadWithBaseIntoBaseTypeTarget covers T being the base type itself, where there is no
// embedded struct to promote and the service file maps onto the same type as the base file.
func TestLoadWithBaseIntoBaseTypeTarget(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", completeBase())
	writeConfig(t, dir, ".env.test.yaml", `api:
  token: service-token
`)

	cfg, err := LoadWithBase[sharedConfig, sharedConfig]("test")
	require.NoError(t, err)

	assert.Equal(t, "service-token", cfg.API.Token, "service file still wins for the same type")
	assert.Equal(t, "base-password", cfg.Search.Password)
}

// TestLoadWithBaseWithoutEmbeddedBase checks that a config type unrelated to the base type loads
// its own properties and is not corrupted by the merge attempt.
func TestLoadWithBaseWithoutEmbeddedBase(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", completeBase())
	writeConfig(t, dir, ".env.test.yaml", `foo:
  bar: baz
`)

	cfg, err := LoadWithBase[sharedConfig, standaloneConfig]("test")
	require.NoError(t, err)

	assert.Equal(t, "baz", cfg.Foo.Bar)
}

// TestLoadWithBaseValidatesBaseForUnrelatedTarget checks that the shared properties stay mandatory
// even when T has nowhere to hold them, so a broken base file cannot hide behind a small T.
func TestLoadWithBaseValidatesBaseForUnrelatedTarget(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", "environment:\n  name: test\n")
	writeConfig(t, dir, ".env.test.yaml", "foo:\n  bar: baz\n")

	cfg, err := LoadWithBase[sharedConfig, standaloneConfig]("test")
	assert.Nil(t, cfg)

	var invalid *ValidationError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, []string{"search.url", "search.username", "search.password", "monitoring.enabled"},
		invalid.Fields)
}

// TestLoadWithBaseOverridesBaseWithoutInlineTag checks that the service file wins even when the
// embedded base carries no `yaml:",inline"` tag. yaml.v3 cannot decode a top level `api:` block
// into an untagged embedded struct, so the value arrives through the copy the loader makes onto the
// base type instead.
func TestLoadWithBaseOverridesBaseWithoutInlineTag(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", completeBase())
	writeConfig(t, dir, ".env.test.yaml", `api:
  token: service-token
foo:
  bar: baz
`)

	cfg, err := LoadWithBase[sharedConfig, nestedConfig]("test")
	require.NoError(t, err)

	assert.Equal(t, "baz", cfg.Foo.Bar, "the service owned property still parses")
	assert.Equal(t, "service-token", cfg.API.Token,
		"the service file wins with or without the inline tag")
	assert.Equal(t, "http://localhost:8080", cfg.API.BaseURL,
		"the untouched sibling keeps its base value")
}

// TestLoadWithBaseServiceFileOverridesFalseAndEmptyValues covers the precedence cases that a merge
// based on emptiness cannot express on its own. A service file that sets a property to false or an
// empty string is stating a value, and that value has to survive.
func TestLoadWithBaseServiceFileOverridesFalseAndEmptyValues(t *testing.T) {
	tests := []struct {
		name   string
		assert func(t *testing.T, cfg *extraConfig)
	}{
		{
			name: "false beats a true base value",
			assert: func(t *testing.T, cfg *extraConfig) {
				assert.False(t, cfg.Environment.Containerized)
			},
		},
		{
			name: "empty string beats a populated base value",
			assert: func(t *testing.T, cfg *extraConfig) {
				assert.Empty(t, cfg.API.Token)
			},
		},
	}

	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", completeBase())
	writeConfig(t, dir, ".env.test.yaml", `environment:
  containerized: false
api:
  token: ""
foo:
  bar: baz
`)

	cfg, err := LoadWithBase[sharedConfig, extraConfig]("test")
	require.NoError(t, err)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.assert(t, cfg)
		})
	}

	assert.Equal(t, "test", cfg.Environment.Name, "a property the service file omits keeps its base value")
}

// TestLoadWithBaseServiceFileSatisfiesRequiredBaseProperties checks that a required shared property
// missing from the base file can be supplied by the service file. Validating the base file in
// isolation would reject this even though the value is configured.
func TestLoadWithBaseServiceFileSatisfiesRequiredBaseProperties(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", `environment:
  name: test
search:
  url: http://localhost:9200
  username: elastic
`)
	writeConfig(t, dir, ".env.test.yaml", `search:
  password: service-password
monitoring:
  enabled: true
foo:
  bar: baz
`)

	cfg, err := LoadWithBase[sharedConfig, extraConfig]("test")
	require.NoError(t, err)

	assert.Equal(t, "service-password", cfg.Search.Password)
	assert.True(t, cfg.Monitoring.Enabled)
	assert.Equal(t, "elastic", cfg.Search.Username)
}

// TestLoadWithBaseReportsServiceFileShapeConflicts covers the failure mode that comes with layering
// the service file onto the base type: a service property whose name collides with a base section
// but whose shape differs cannot be decoded, and the error names the file to fix.
func TestLoadWithBaseReportsServiceFileShapeConflicts(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", completeBase())
	writeConfig(t, dir, ".env.test.yaml", `database: postgres://localhost:5432/app
foo:
  bar: baz
`)

	cfg, err := LoadWithBase[sharedConfig, extraConfig]("test")
	assert.Nil(t, cfg)

	var parseErr *ParseError
	require.ErrorAs(t, err, &parseErr)
	assert.Equal(t, ".env.test.yaml", parseErr.Filename)
}

// TestLoadWithBaseSearchesParentDirectories documents the default directory walk. A binary started
// from its own directory and a test started from a package directory must find the same files.
func TestLoadWithBaseSearchesParentDirectories(t *testing.T) {
	dir := workspace(t)

	tests := []struct {
		name     string
		relative string
	}{
		{name: "current directory", relative: "."},
		{name: "parent directory", relative: ".."},
		{name: "grandparent directory", relative: "../.."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := filepath.Join(dir, tt.relative)
			writeConfig(t, target, ".env.test.base.yaml", completeBase())
			writeConfig(t, target, ".env.test.yaml", "foo:\n  bar: "+tt.name+"\n")
			t.Cleanup(func() {
				require.NoError(t, os.Remove(filepath.Join(target, ".env.test.base.yaml")))
				require.NoError(t, os.Remove(filepath.Join(target, ".env.test.yaml")))
			})

			cfg, err := LoadWithBase[sharedConfig, extraConfig]("test")
			require.NoError(t, err)
			assert.Equal(t, tt.name, cfg.Foo.Bar)
		})
	}
}

// TestLoadWithBaseAppliesEnvironmentVariables is the regression test for the env tags. Handing
// cleanenv a pointer to a pointer makes it fail before it reads a single variable, so this pins
// that every layer still sees its environment overrides.
func TestLoadWithBaseAppliesEnvironmentVariables(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", completeBase())
	writeConfig(t, dir, ".env.test.yaml", `foo:
  bar: baz
`)

	t.Setenv("SEARCH_PASSWORD", "env-password")
	t.Setenv("API_TOKEN", "env-token")
	t.Setenv("FOO_BAR", "env-bar")

	cfg, err := LoadWithBase[sharedConfig, extraConfig]("test")
	require.NoError(t, err)

	assert.Equal(t, "env-password", cfg.Search.Password, "env var overrides the base file")
	assert.Equal(t, "env-token", cfg.API.Token, "env var overrides the base file")
	assert.Equal(t, "env-bar", cfg.Foo.Bar, "env var overrides the service file")
	assert.Equal(t, "test", cfg.Environment.Name, "properties without an env var keep the file value")
}

// TestLoadWithBaseFromEnvironmentVariablesOnly covers the fallback path where no file exists for
// the environment, so every value has to come from environment variables.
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
func TestLoadWithBaseReturnsParseError(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
	}{
		{
			name: "malformed base file",
			files: map[string]string{
				".env.test.base.yaml": "environment:\n\tname: [unclosed\n",
			},
		},
		{
			name: "malformed service file",
			files: map[string]string{
				".env.test.base.yaml": completeBase(),
				".env.test.yaml":      "foo:\n  bar: [unclosed\n",
			},
		},
		{
			name: "value that does not fit the target type",
			files: map[string]string{
				".env.test.base.yaml": completeBase(),
				".env.test.yaml":      "foo:\n  bar:\n    nested: value\n",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := workspace(t)
			for name, contents := range tt.files {
				writeConfig(t, dir, name, contents)
			}

			cfg, err := LoadWithBase[sharedConfig, extraConfig]("test")
			assert.Nil(t, cfg, "a config that failed to parse must not be returned")

		var parseErr *ParseError
		require.ErrorAs(t, err, &parseErr)
		assert.Contains(t, parseErr.Filename, ".env.test.", "the failing file is named")
		assert.Error(t, parseErr.Err, "the decoder error stays reachable")
		assert.Contains(t, err.Error(), parseErr.Filename)
		})
	}
}

// TestLoadWithBaseReportsMissingPropertyNames is the core property name test. Each case removes
// values from an otherwise valid pair of files and asserts the exact YAML paths that come back.
//
// Note what the expectations rule out: no leading dot from the embedded base, no bare Go field
// names, no truncated paths for nested sections, and no empty list where names should be.
func TestLoadWithBaseReportsMissingPropertyNames(t *testing.T) {
	bothFiles := []string{".env.test.base.yaml", ".env.test.yaml", EnvSource}
	serviceFile := []string{".env.test.yaml", EnvSource}

	tests := []struct {
		name    string
		base    string
		extra   string
		fields  []string
		sources []string
	}{
		{
			name: "missing nested base properties",
			base: `environment:
  name: test
monitoring:
  enabled: true
`,
			extra:   "foo:\n  bar: baz\n",
			fields:  []string{"search.url", "search.username", "search.password"},
			sources: bothFiles,
		},
		{
			name: "missing required bool",
			base: `environment:
  name: test
search:
  url: http://localhost:9200
  username: elastic
  password: base-password
`,
			extra:   "foo:\n  bar: baz\n",
			fields:  []string{"monitoring.enabled"},
			sources: bothFiles,
		},
		{
			name:    "missing service property only",
			base:    completeBase(),
			extra:   "",
			fields:  []string{"foo.bar"},
			sources: serviceFile,
		},
		{
			name: "missing properties across sections",
			base: `search:
  url: http://localhost:9200
  username: elastic
  password: base-password
`,
			extra:   "foo:\n  bar: baz\n",
			fields:  []string{"environment.name", "monitoring.enabled"},
			sources: bothFiles,
		},
		{
			name: "service file clears a required base property",
			base: completeBase(),
			extra: `search:
  password: ""
foo:
  bar: baz
`,
			fields:  []string{"search.password"},
			sources: bothFiles,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := workspace(t)
			writeConfig(t, dir, ".env.test.base.yaml", tt.base)
			writeConfig(t, dir, ".env.test.yaml", tt.extra)

			cfg, err := LoadWithBase[sharedConfig, extraConfig]("test")
			assert.Nil(t, cfg, "an invalid config must not be returned")

			var invalid *ValidationError
		require.ErrorAs(t, err, &invalid)
		assert.Equal(t, tt.fields, invalid.Fields,
			"exact property paths, in declaration order")
		assert.Equal(t, "test", invalid.Filename)
			assert.Equal(t, tt.sources, invalid.Sources,
				"every source that could supply the property, weakest first")

			for _, field := range invalid.Fields {
				assert.NotEmpty(t, field, "a reported property must have a name")
				assert.False(t, strings.HasPrefix(field, propertySeparator),
					"embedded structs must not add a leading separator to %q", field)
				assert.Contains(t, err.Error(), field,
					"the message repeats every property path")
			}
		})
	}
}

// TestLoadWithBaseReportsMissingPropertiesWithoutAnyFile checks the message you get when nothing is
// configured at all: every required property by name, and environment variables as the one place
// the loader could look.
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
func TestLoadWithBaseAcceptsEmptyServiceFile(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", completeBase())
	writeConfig(t, dir, ".env.test.yaml", "")

	cfg, err := LoadWithBase[sharedConfig, sharedConfig]("test")
	require.NoError(t, err)
	assert.Equal(t, "base-token", cfg.API.Token, "an empty override file keeps every base value")
}

// TestLoadWithBaseReturnsParseErrorForUnreadableFile covers a file that exists but cannot be
// opened, which is a different failure from a file that cannot be decoded.
func TestLoadWithBaseReturnsParseErrorForUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root bypasses file permissions")
	}

	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", completeBase())
	require.NoError(t, os.Chmod(filepath.Join(dir, ".env.test.base.yaml"), 0o000))

	cfg, err := LoadWithBase[sharedConfig, extraConfig]("test")
	assert.Nil(t, cfg)

	var parseErr *ParseError
	require.ErrorAs(t, err, &parseErr)
	assert.ErrorIs(t, err, os.ErrPermission)
}

// TestLoadWithBaseRejectsNonStructTypes checks that a type parameter the loader cannot fill comes
// back as an error for either position, rather than a panic inside reflection.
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
func TestLoadReadsServiceFileAndEnvironment(t *testing.T) {
	type serviceConfig struct {
		Port int `yaml:"port" env:"PORT_FOR_LOAD_TEST" env-default:"8080"`
		Foo  struct {
			Bar string `yaml:"bar" env:"BAR"`
			Baz string `yaml:"baz" env:"BAZ" required:"false"`
		} `yaml:"foo" env-prefix:"FOO_"`
	}

	dir := workspace(t)
	writeConfig(t, dir, ".env.test.yaml", "foo:\n  bar: from-file\n  baz: from-file\n")

	t.Setenv("FOO_BAR", "from-env")

	cfg, err := Load[serviceConfig]("test")
	require.NoError(t, err)

	assert.Equal(t, "from-env", cfg.Foo.Bar, "env var overrides the service file")
	assert.Equal(t, "from-file", cfg.Foo.Baz, "a property without an env override keeps the file value")
	assert.Equal(t, 8080, cfg.Port, "env-default fills a property no source set")
}

// TestLoadIgnoresBaseFile checks that Load never reads the base file, even when one sits next to
// the service file and holds a value T could accept.
func TestLoadIgnoresBaseFile(t *testing.T) {
	dir := workspace(t)
	writeConfig(t, dir, ".env.test.base.yaml", "foo:\n  bar: from-base\n")
	writeConfig(t, dir, ".env.test.yaml", "")

	cfg, err := Load[standaloneConfig]("test")
	assert.Nil(t, cfg)

	var invalid *ValidationError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, []string{"foo.bar"}, invalid.Fields)
	assert.Equal(t, "test", invalid.Filename)
	assert.Equal(t, []string{".env.test.yaml", EnvSource}, invalid.Sources,
		"the base file is not a source for Load")
}

// TestLoadReturnsErrors covers the two failure kinds of the single file entry point.
func TestLoadReturnsErrors(t *testing.T) {
	t.Run("malformed service file", func(t *testing.T) {
		dir := workspace(t)
		writeConfig(t, dir, ".env.test.yaml", "foo:\n  bar: [unclosed\n")

		cfg, err := Load[standaloneConfig]("test")
		assert.Nil(t, cfg)

		var parseErr *ParseError
		require.ErrorAs(t, err, &parseErr)
		assert.Equal(t, ".env.test.yaml", parseErr.Filename)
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
func TestWithSearchPaths(t *testing.T) {
	t.Run("first listed directory wins", func(t *testing.T) {
		dir := workspace(t)
		first := filepath.Join(dir, "first")
		second := filepath.Join(dir, "second")
		require.NoError(t, os.MkdirAll(first, 0o750))
		require.NoError(t, os.MkdirAll(second, 0o750))
		writeConfig(t, first, ".env.test.yaml", "foo:\n  bar: first\n")
		writeConfig(t, second, ".env.test.yaml", "foo:\n  bar: second\n")

		cfg, err := Load[standaloneConfig]("test", WithSearchPaths(first, second))
		require.NoError(t, err)
		assert.Equal(t, "first", cfg.Foo.Bar)

		cfg, err = Load[standaloneConfig]("test", WithSearchPaths(filepath.Join(dir, "absent"), second))
		require.NoError(t, err)
		assert.Equal(t, "second", cfg.Foo.Bar, "a directory without the file is skipped")
	})

	t.Run("default directories are not consulted", func(t *testing.T) {
		dir := workspace(t)
		writeConfig(t, dir, ".env.test.yaml", "foo:\n  bar: from-default\n")

		cfg, err := Load[standaloneConfig]("test", WithSearchPaths(filepath.Join(dir, "elsewhere")))
		assert.Nil(t, cfg)

		var invalid *ValidationError
		require.ErrorAs(t, err, &invalid)
		assert.Equal(t, []string{EnvSource}, invalid.Sources)
	})

	t.Run("no paths keeps the defaults", func(t *testing.T) {
		dir := workspace(t)
		writeConfig(t, filepath.Join(dir, ".."), ".env.test.yaml", "foo:\n  bar: from-parent\n")

		cfg, err := Load[standaloneConfig]("test", WithSearchPaths())
		require.NoError(t, err)
		assert.Equal(t, "from-parent", cfg.Foo.Bar)
	})

	t.Run("applies to both files", func(t *testing.T) {
		dir := workspace(t)
		etc := filepath.Join(dir, "etc")
		require.NoError(t, os.MkdirAll(etc, 0o750))
		writeConfig(t, etc, ".env.test.base.yaml", completeBase())
		writeConfig(t, etc, ".env.test.yaml", "foo:\n  bar: baz\n")

		cfg, err := LoadWithBase[sharedConfig, extraConfig]("test", WithSearchPaths(etc))
		require.NoError(t, err)
		assert.Equal(t, "base-token", cfg.API.Token)
		assert.Equal(t, "baz", cfg.Foo.Bar)
	})
}

// TestWithFilePatterns checks that both file names can be changed, that the placeholder is replaced
// with the environment, and that a pattern without a placeholder names a fixed file.
func TestWithFilePatterns(t *testing.T) {
	t.Run("placeholder is replaced with the environment", func(t *testing.T) {
		dir := workspace(t)
		writeConfig(t, dir, "shared.test.yaml", completeBase())
		writeConfig(t, dir, "service.test.yaml", "foo:\n  bar: baz\n")
		writeConfig(t, dir, "service.other.yaml", "foo:\n  bar: other\n")

		cfg, err := LoadWithBase[sharedConfig, extraConfig]("test",
			WithBaseFilePattern("shared.{env}.yaml"),
			WithFilePattern("service.{env}.yaml"),
		)
		require.NoError(t, err)
		assert.Equal(t, "base-token", cfg.API.Token)
		assert.Equal(t, "baz", cfg.Foo.Bar)
	})

	t.Run("pattern without a placeholder names a fixed file", func(t *testing.T) {
		dir := workspace(t)
		writeConfig(t, dir, "config.yaml", "foo:\n  bar: fixed\n")

		for _, env := range []string{"local", "prod"} {
			cfg, err := Load[standaloneConfig](env, WithFilePattern("config.yaml"))
			require.NoError(t, err)
			assert.Equal(t, "fixed", cfg.Foo.Bar)
		}
	})

	t.Run("default file names are no longer read", func(t *testing.T) {
		dir := workspace(t)
		writeConfig(t, dir, ".env.test.yaml", "foo:\n  bar: default\n")

		cfg, err := Load[standaloneConfig]("test", WithFilePattern("config.{env}.yaml"))
		assert.Nil(t, cfg)

		var invalid *ValidationError
		require.ErrorAs(t, err, &invalid)
		assert.Equal(t, []string{EnvSource}, invalid.Sources)
	})

	t.Run("nil option is ignored", func(t *testing.T) {
		dir := workspace(t)
		writeConfig(t, dir, ".env.test.yaml", "foo:\n  bar: baz\n")

		cfg, err := Load[standaloneConfig]("test", nil)
		require.NoError(t, err)
		assert.Equal(t, "baz", cfg.Foo.Bar)
	})
}

// TestDefaultFilePatterns keeps the default patterns and the file names they produce in sync, so a
// rename cannot quietly break the lookup.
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
	assert.Contains(t, err.Error(), "cannot validate config from .env.test.yaml, "+EnvSource)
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
