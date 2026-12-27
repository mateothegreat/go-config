package main

import (
	"github.com/mateothegreat/go-config/logging"
)

// Embedded struct definitions
type BaseConfig struct {
	Host    string          `yaml:"host"    validate:"required"`
	Port    int             `yaml:"port"    validate:"required,min=1,max=65535"`
	Default string          `yaml:"default" validate:"required"                 default:"default"`
	Logging logging.Logging `yaml:"logging"`
}

type AuthConfig struct {
	Username string `yaml:"username" validate:"required"`
	Password string `yaml:"password" validate:"required"`
}

type AppConfig struct {
	Name        string    `yaml:"name"        env:"NAME"        validate:"required,minlen=3,maxlen=50"`
	Environment string    `yaml:"environment" env:"ENVIRONMENT" validate:"oneof=dev staging prod"`
	Version     string    `yaml:"version"     env:"VERSION"     validate:"required,regex=^v[0-9]+\\.[0-9]+\\.[0-9]+$"`
	Sub         SubConfig `yaml:"sub"         env:"SUB"         validate:"required"`
	// Test embedded structs - this should cause the issue
	Redis RedisConfig `yaml:"redis" env:"REDIS" validate:"required"`
}

type SubConfig struct {
	Foo string `yaml:"foo" env:"FOO" env-prefix:"SUB_" validate:"required,minlen=3"`
}

// RedisConfig with embedded structs
type RedisConfig struct {
	BaseConfig        // Embedded - fields should be flattened
	AuthConfig        // Embedded - fields should be flattened
	Database   int    `yaml:"database" validate:"min=0,max=15"`
	Timeout    string `yaml:"timeout"  validate:"required"     env:"TIMEOUT"`
}
