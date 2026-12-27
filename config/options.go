package config

import (
	goconfig "github.com/mateothegreat/go-config"
)

// WithSearchPaths returns an Option that sets the search paths for config files
func WithSearchPaths(paths ...string) goconfig.Option {
	return goconfig.WithSearchPaths(paths...)
}

// WithFilePattern returns an Option that sets the file pattern for config files
func WithFilePattern(pattern string) goconfig.Option {
	return goconfig.WithFilePattern(pattern)
}
