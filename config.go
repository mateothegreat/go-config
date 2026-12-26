// Package goconfig loads layered YAML configuration into your own struct types and tells you, by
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
package goconfig

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/ilyakaznacheev/cleanenv"
	"gopkg.in/yaml.v3"
)

// EnvPlaceholder is the token in a file pattern that is replaced with the environment name.
const EnvPlaceholder = "{env}"

// Default file patterns, used unless WithFilePattern or WithBaseFilePattern says otherwise.
const (
	// DefaultFilePattern names the service file for an environment.
	DefaultFilePattern = ".env." + EnvPlaceholder + ".yaml"

	// DefaultBaseFilePattern names the shared base file for an environment.
	DefaultBaseFilePattern = ".env." + EnvPlaceholder + ".base.yaml"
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
type Option func(*settings)

// settings holds the resolved file lookup rules for a single load.
type settings struct {
	searchPaths     []string
	filePattern     string
	baseFilePattern string
}

// newSettings applies opts over the package defaults.
func newSettings(opts []Option) settings {
	resolved := settings{
		searchPaths:     defaultSearchPaths,
		filePattern:     DefaultFilePattern,
		baseFilePattern: DefaultBaseFilePattern,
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
	return func(s *settings) {
		if len(paths) > 0 {
			s.searchPaths = append([]string(nil), paths...)
		}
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
	return func(s *settings) { s.filePattern = pattern }
}

// WithBaseFilePattern replaces the name of the shared base file read by LoadWithBase. It follows
// the same placeholder rules as WithFilePattern, and Load ignores it because Load reads no base
// file.
func WithBaseFilePattern(pattern string) Option {
	return func(s *settings) { s.baseFilePattern = pattern }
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
	lookup := newSettings(opts)

	cfg := new(T)

	sources, err := layer(cfg, lookup.find(lookup.filePattern, path))
	if err != nil {
		return nil, err
	}

	if err := validate(cfg, path, sources); err != nil {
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
	lookup := newSettings(opts)

	basePath := lookup.find(lookup.baseFilePattern, path)
	cfgPath := lookup.find(lookup.filePattern, path)

	base := new(B)
	cfg := new(T)

	baseSources, err := layer(base, basePath, cfgPath)
	if err != nil {
		return nil, err
	}

	cfgSources, err := layer(cfg, cfgPath)
	if err != nil {
		return nil, err
	}

	if err := merge(cfg, base); err != nil {
		return nil, err
	}

	if err := validate(base, path, baseSources); err != nil {
		return nil, err
	}

	if err := validate(cfg, path, cfgSources); err != nil {
		return nil, err
	}

	return cfg, nil
}

// find resolves a file pattern for an environment and returns the first existing path, searching
// the configured directories in order. It returns an empty string when the file does not exist
// anywhere.
func (s settings) find(pattern, filename string) string {
	name := strings.ReplaceAll(pattern, EnvPlaceholder, filename)

	for _, dir := range s.searchPaths {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}

	return ""
}

// layer decodes each path into target in the order given, then applies environment variables, and
// returns the sources that contributed so an error can name them.
//
// Order is the whole point: a later document only overwrites the properties it actually contains,
// so passing the base file before the service file gives the service file the final say, and
// environment variables come last because they outrank every file. Empty paths are skipped, which
// is how a missing file becomes a no-op rather than a special case at the call site.
//
// target must be a pointer to a struct. Passing a pointer to a pointer silently disables every env
// tag, because cleanenv dereferences exactly one level and then rejects the value, so keep the
// single level of indirection.
func layer(target any, paths ...string) ([]string, error) {
	sources := make([]string, 0, len(paths)+1)

	for _, path := range paths {
		if path == "" {
			continue
		}

		if err := decodeFile(path, target); err != nil {
			return nil, &ParseError{Filename: path, Err: err}
		}

		sources = append(sources, path)
	}

	if err := cleanenv.ReadEnv(target); err != nil {
		return nil, &ParseError{Filename: EnvSource, Err: err}
	}

	return append(sources, EnvSource), nil
}

// decodeFile decodes a YAML document into target.
//
// The decode happens here rather than through cleanenv.ReadConfig for two reasons. First, cleanenv
// reformats the decoder error with %s, which breaks errors.Is and errors.As on the underlying YAML
// error. Second, cleanenv reports an empty file as a failure, while an empty service file is a
// perfectly reasonable way to say "no overrides", so io.EOF is treated as an empty document.
//
// Unknown keys are ignored, matching gopkg.in/yaml.v3 defaults. A property that exists in the file
// but not in the struct is therefore dropped silently, so double check spelling when a value does
// not arrive.
func decodeFile(path string, target any) error {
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

// validate turns missing required properties into a ValidationError that names them, along with
// every source that was consulted so you know where you can set them.
func validate(target any, filename string, sources []string) error {
	missing, err := MissingProperties(target)
	if err != nil {
		return fmt.Errorf("cannot validate config from %s: %w", strings.Join(sources, ", "), err)
	}

	if len(missing) > 0 {
		return &ValidationError{Filename: filename, Sources: sources, Fields: missing}
	}

	return nil
}

// merge copies base values into cfg for every property cfg left empty, matching properties by Go
// field name and type so promoted fields of an embedded base struct are filled too.
//
// The walk is recursive rather than top level, so overriding one property in a section keeps the
// remaining base values for that section instead of discarding them.
//
// Precedence does not depend on the emptiness rules used here, which matters because a false bool
// and a zero number both look empty. By the time this runs, base already has the service file
// layered onto it, so the value being copied is the winning value rather than a stale base default.
func merge(cfg, base any) error {
	cfgVal, err := structValue(reflect.ValueOf(cfg))
	if err != nil {
		return fmt.Errorf("cannot merge base config: %w", err)
	}

	baseVal, err := structValue(reflect.ValueOf(base))
	if err != nil {
		return fmt.Errorf("cannot merge base config: %w", err)
	}

	mergeMissing(cfgVal, baseVal)

	return nil
}

// mergeMissing is the recursive worker behind merge. Both values must be structs, though they need
// not be the same type: only fields that exist on both sides with an identical type are considered.
func mergeMissing(dst, src reflect.Value) {
	srcType := src.Type()
	for i := 0; i < srcType.NumField(); i++ {
		field := srcType.Field(i)
		if field.PkgPath != "" {
			continue
		}

		srcField := src.Field(i)
		dstField := dst.FieldByName(field.Name)
		if !dstField.IsValid() || !dstField.CanSet() || dstField.Type() != srcField.Type() {
			continue
		}

		if srcField.Kind() == reflect.Struct {
			mergeMissing(dstField, srcField)
			continue
		}

		if isEmpty(dstField) && !isEmpty(srcField) {
			dstField.Set(srcField)
		}
	}
}
