// Package config loads layered YAML configuration into your own struct types and tells you, by
// property name, what is missing.
//
// You get up to three sources per environment, applied from weakest to strongest:
//
//  1. A base file, `.env.<environment>.base.yaml` by default, holds shared defaults for every
//     service. It is decoded into a base type B that you define. This source only takes part when
//     you call LoadWithBase.
//  2. A service file, `.env.<environment>.yaml` by default, holds the values for the service you
//     are running. It is decoded into your own config type T, and also over the top of B, so
//     anything it sets beats the base file.
//  3. Environment variables, matched through the `env` and `env-prefix` tags, override anything a
//     file provided.
//
// Layering the service file directly onto the base type is what makes the precedence exact. Only
// the properties present in that document are touched, so setting `monitoring.enabled: false` or
// `api.token: ""` in a service file wins over a non empty base value, and a required base property
// the base file never set can be supplied by the service file instead.
//
// Each file is looked up in the current directory, then the parent, then the grandparent, so a
// service can run from its own directory or from a package directory during tests. If no file
// exists for an environment, values come from environment variables alone. Use WithSearchPaths,
// WithFilePattern, and WithBaseFilePattern when your project follows a different layout.
//
// Errors are always returned, never printed and never swallowed. A file that exists but does not
// decode returns a ParseError naming the file, and required properties that end up empty return a
// ValidationError carrying the YAML property paths in Fields.
//
// Example, loading a single service config:
//
//	type ServiceConfig struct {
//		Port int `yaml:"port" env:"PORT" env-default:"8080"`
//		Foo  struct {
//			Bar string `yaml:"bar" env:"BAR"`
//		} `yaml:"foo" env-prefix:"FOO_"`
//	}
//
//	cfg, err := goconfig.Load[ServiceConfig]("local")
//	if err != nil {
//		log.Fatal(err)
//	}
//	log.Println(cfg.Port, cfg.Foo.Bar)
//
// Example, sharing a base config between services:
//
//	type BaseConfig struct {
//		API struct {
//			BaseURL string `yaml:"baseUrl" env:"BASE_URL"`
//		} `yaml:"api" env-prefix:"API_"`
//	}
//
//	type ServiceConfig struct {
//		BaseConfig `yaml:",inline"`
//		Foo        struct {
//			Bar string `yaml:"bar" env:"BAR"`
//		} `yaml:"foo" env-prefix:"FOO_"`
//	}
//
//	cfg, err := goconfig.LoadWithBase[BaseConfig, ServiceConfig]("local")
//	if err != nil {
//		log.Fatal(err)
//	}
//	log.Println(cfg.API.BaseURL, cfg.Foo.Bar)
//
// Example, reacting to the properties that are missing:
//
//	cfg, err := goconfig.LoadWithBase[BaseConfig, ServiceConfig]("prod")
//	var invalid *goconfig.ValidationError
//	if errors.As(err, &invalid) {
//		log.Printf("set these in one of %v: %v", invalid.Sources, invalid.Fields)
//	}
package config

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/mateothegreat/go-config/logging"
	"github.com/mateothegreat/go-config/util"
)

// Default file patterns, used unless WithFilePattern or WithBaseFilePattern says otherwise.
const (
	// EnvPlaceholder is the token in a file pattern that is replaced with the environment name.
	EnvPlaceholder = "{env}"

	// DefaultFilePattern names the service config file.
	DefaultFilePattern = "config.yaml"

	// DefaultBaseFilePattern names the shared base config file.
	DefaultBaseFilePattern = "base.yaml"
)

// EnvSource labels environment variables in ParseError.Source and ValidationError.Sources. It is
// always the last source, and the only one when no config file is found, so the errors still tell
// you where the loader looked.
const EnvSource = "env"

// defaultSearchPaths lists the directories checked for a config file, in priority order. Walking up
// two levels lets a binary run from its own directory while `go test ./...` runs from a package
// directory one or two levels below the file.
var defaultSearchPaths = []string{".", "..", "../..", "~/", "~/.config"}

// Option adjusts where Load and LoadWithBase look for config files. The zero configuration matches
// the package defaults, so you only pass options for the parts of your layout that differ.
type Option func(*ConfigSettings)

// ConfigSettings holds the resolved file lookup rules for a single load.
type ConfigSettings struct {
	searchPaths        []string
	filePattern        string
	baseFilePattern    string
	filePatternSet     bool
	baseFilePatternSet bool
	logging            logging.Logging
}

// NewSettings applies opts over the package defaults.
func NewSettings(opts []Option) ConfigSettings {
	resolved := ConfigSettings{
		searchPaths:     append([]string(nil), defaultSearchPaths...),
		filePattern:     DefaultFilePattern,
		baseFilePattern: DefaultBaseFilePattern,
		logging:         logging.Logging{},
	}

	for _, opt := range opts {
		if opt != nil {
			opt(&resolved)
		}
	}

	return resolved
}

// WithSearchPaths replaces the directories searched for config files. They are checked in the order
// given and the first directory that holds the file wins. Relative paths resolve against the
// working directory of the process. Calling it without any path keeps the default of ".", "..",
// and "../..".
//
// Example, reading config from a fixed location with a local fallback:
//
//	cfg, err := goconfig.Load[ServiceConfig]("prod", goconfig.WithSearchPaths("/etc/myapp", "."))
func WithSearchPaths(paths ...string) Option {
	return func(s *ConfigSettings) {
		if len(paths) > 0 {
			s.searchPaths = append([]string(nil), paths...)
		}
	}
}

// WithLogging sets the logging settings for a load. The level is applied before the config file is
// layered, so messages logged while loading already use it.
func WithLogging(logging logging.Logging) Option {
	return func(s *ConfigSettings) {
		s.logging = logging
	}
}

// WithFilePattern replaces the name of the service file. Every EnvPlaceholder in the pattern is
// replaced with the environment name, and a pattern without the placeholder names the same file for
// every environment.
//
// Example, loading `config.prod.yaml` instead of `.env.prod.yaml`:
//
//	cfg, err := goconfig.Load[ServiceConfig]("prod", goconfig.WithFilePattern("config.{env}.yaml"))
func WithFilePattern(pattern string) Option {
	return func(s *ConfigSettings) {
		s.filePattern = pattern
		s.filePatternSet = true
	}
}

// WithBaseFilePattern replaces the name of the shared base file used by LoadWithBase. Every
// EnvPlaceholder in the pattern is replaced with the environment name, and a pattern without the
// placeholder names the same file for every environment.
//
// Example, loading `base.prod.yaml` instead of `base.yaml`:
//
//	cfg, err := goconfig.LoadWithBase[BaseConfig, ServiceConfig]("prod", goconfig.WithBaseFilePattern("base.{env}.yaml"))
func WithBaseFilePattern(pattern string) Option {
	return func(s *ConfigSettings) {
		s.baseFilePattern = pattern
		s.baseFilePatternSet = true
	}
}

func (s ConfigSettings) resolveFileName(path string) string {
	if s.filePatternSet {
		return strings.ReplaceAll(s.filePattern, EnvPlaceholder, path)
	}
	if path != "" {
		return path
	}
	return s.filePattern
}

func (s ConfigSettings) resolveBaseFileName(path string) string {
	return strings.ReplaceAll(s.baseFilePattern, EnvPlaceholder, path)
}

// Load reads, overrides, and validates the configuration for an environment and returns it as T.
//
// The service file is decoded into T and environment variables override it. T is then validated,
// and you get a ValidationError whose Fields lists the YAML property paths that are required but
// empty. Use LoadWithBase instead when several services share a base file.
//
// Arguments:
//   - path: The filename to use, for example "config.yaml".
//   - opts: Optional changes to the search paths and the file pattern.
//
// Returns:
//   - A pointer to the config of type T.
//   - A ParseError if the config file exists but cannot be decoded, or a ValidationError listing
//     the required property paths that are empty.
//
// Example, loading and failing fast:
//
//	cfg, err := goconfig.Load[ServiceConfig]("config.yaml")
//	if err != nil {
//		log.Fatalf("config: %v", err)
//	}
func Load[T any](path string, opts ...Option) (*T, error) {
	lookup := NewSettings(opts)

	serviceFile := lookup.resolveFileName(path)
	cfgPath := lookup.find(serviceFile)

	if err := logging.ApplyLogLevel(cfgPath, lookup.logging); err != nil {
		return nil, err
	}

	cfg := new(T)

	sources, err := util.Layer(cfg, cfgPath)
	if err != nil {
		return nil, err
	}

	if err := util.Validate(cfg, path, sources); err != nil {
		return nil, err
	}

	return cfg, nil
}

// LoadWithBase loads, merges, and validates the configuration for an environment and returns it as
// T, using B for the properties every service shares.
//
// The base file is read into B, then the service file is read over the top of it and into T, and
// environment variables override both. A service file therefore wins property by property: it can
// change a single value without restating the section, and it can set a property the base file
// never mentioned. The values of B are then copied into every property of T that is still empty,
// matching properties by Go field name and type.
//
// Both structs are then validated. You get a ValidationError whose Fields lists the YAML property
// paths that are required but empty, which is what you want in a startup log: it names
// "database.password" instead of failing on the first use of an empty string much later.
//
// Embedding B in T with `yaml:",inline"` is recommended but not required to override a base
// property from your service file. gopkg.in/yaml.v3 does not inline embedded structs on its own,
// so without the tag a top level `api:` block in your service file decodes into nothing on T; the
// loader covers that by decoding the service file onto B as well, and the merge then carries the
// value through. Add the tag when you want T to hold those values directly after decoding.
//
// Two things to keep in mind. A required property is still required after layering, so a service
// file that clears a value with `api.token: ""` fails validation unless that property is tagged
// `required:"false"`. And when T does not embed B, the base file is still loaded and validated,
// since the shared properties are expected to exist for every environment.
//
// Arguments:
//   - path: The filename to use, for example "config.yaml".
//   - opts: Optional changes to the search paths and the file patterns.
//
// Returns:
//   - A pointer to the config of type T with base values merged in.
//   - A ParseError if a config file exists but cannot be decoded, or a ValidationError listing the
//     required property paths that are empty.
//
// Example, wrapping it once so services only name their own type:
//
//	func GetConfig[T any](path string) (*T, error) {
//		return goconfig.LoadWithBase[BaseConfig, T](path)
//	}
//
// Example, distinguishing a bad file from missing values:
//
//	cfg, err := goconfig.LoadWithBase[BaseConfig, ServiceConfig]("config.yaml")
//	var parse *goconfig.ParseError
//	var invalid *goconfig.ValidationError
//	switch {
//	case errors.As(err, &parse):
//		log.Fatalf("fix the YAML in %s: %v", parse.Source, parse.Err)
//	case errors.As(err, &invalid):
//		log.Fatalf("missing properties: %v", invalid.Fields)
//	}
func LoadWithBase[B, T any](path string, opts ...Option) (*T, error) {
	lookup := NewSettings(opts)

	baseFile := lookup.resolveBaseFileName(path)
	basePath := lookup.find(baseFile)

	serviceFile := lookup.resolveFileName(path)
	cfgPath := lookup.find(serviceFile)

	if cfgPath == "" && basePath != "" {
		if err := logging.ApplyLogLevel(basePath, lookup.logging); err != nil {
			return nil, err
		}
	} else {
		if basePath != "" && basePath != cfgPath {
			if err := logging.ApplyLogLevel(basePath, logging.Logging{}); err != nil {
				return nil, err
			}
		}
		if err := logging.ApplyLogLevel(cfgPath, lookup.logging); err != nil {
			return nil, err
		}
	}

	base := new(B)
	cfg := new(T)

	baseSources, err := util.Layer(base, basePath, cfgPath)
	if err != nil {
		return nil, err
	}

	cfgSources, err := util.Layer(cfg, cfgPath)
	if err != nil {
		return nil, err
	}

	if err := util.Merge(cfg, base); err != nil {
		return nil, err
	}

	if err := util.Validate(base, path, baseSources); err != nil {
		return nil, err
	}

	if err := util.Validate(cfg, path, cfgSources); err != nil {
		return nil, err
	}

	return cfg, nil
}

// find resolves a file pattern for an environment and returns the first existing path, searching
// the configured directories in order. It returns an empty string when the file does not exist
// anywhere.
func (s ConfigSettings) find(filename string) string {
	if filename == "" {
		return ""
	}

	expandedFilename := expandHome(filename)
	if filepath.IsAbs(expandedFilename) {
		if fi, err := os.Stat(expandedFilename); err == nil && !fi.IsDir() {
			return expandedFilename
		}
		return ""
	}

	for _, dir := range s.searchPaths {
		expandedDir := expandHome(dir)
		candidate := filepath.Join(expandedDir, filename)
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
			return candidate
		}
	}
	return ""
}

func expandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	return filepath.Join(home, p[2:])
}
