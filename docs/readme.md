# go-config

Layered YAML configuration for Go. It loads files and environment variables into your own struct
types, applies the log level and format before anything else is read, and reports every required
property that is still empty by its YAML path.

## Features

- Layered sources: a shared base file, a service file, then environment variables.
- Property-level precedence: a service file overrides only the properties it contains.
- Missing required properties are returned by YAML path in one error.
- Parse errors name the file that failed and keep the decoder error reachable with `errors.As`.
- Logging level and format are configured from the config file, `LOG_LEVEL`/`LOG_FORMAT`, or code.
- A plugin-based loader (`LoadWithPlugins`) for YAML and environment sources.

## Installation

```bash
go get github.com/mateothegreat/go-config
```

Import the packages you use:

```go
import (
	"github.com/mateothegreat/go-config/config"
	"github.com/mateothegreat/go-config/logging"
	"github.com/mateothegreat/go-config/plugins/sources"
	"github.com/mateothegreat/go-config/validation"
)
```

## Layered Loading

`config.Load` reads one service file and environment variables. `config.LoadWithBase` also reads a
shared base file into a base type `B` and merges it into your type `T`.

```go
// BaseConfig holds the properties every service in a project shares.
type BaseConfig struct {
	API struct {
		BaseURL string `yaml:"baseUrl" env:"BASE_URL"`
		Token   string `yaml:"token"   env:"TOKEN"    required:"false"`
	} `yaml:"api" env-prefix:"API_"`
}

// ServiceConfig embeds the base and adds what one service owns.
type ServiceConfig struct {
	BaseConfig `yaml:",inline"`
	Foo        struct {
		Bar string `yaml:"bar" env:"BAR"`
	} `yaml:"foo" env-prefix:"FOO_"`
}

func main() {
	cfg, err := config.LoadWithBase[BaseConfig, ServiceConfig]("local")
	if err != nil {
		var invalid *validation.ValidationError
		if errors.As(err, &invalid) {
			log.Fatalf("set these in one of %v: %v", invalid.Sources, invalid.Fields)
		}
		log.Fatal(err)
	}

	fmt.Println(cfg.API.BaseURL, cfg.Foo.Bar)
}
```

Sources are applied from weakest to strongest:

1. The base file, decoded into `B`. Only `LoadWithBase` reads it. Default name: `base.yaml`.
2. The service file, decoded into `T` and over the base values. Default name: the `path` argument
   itself (`Load("config.yaml")` reads `config.yaml`).
3. Environment variables, matched through the `env` and `env-prefix` tags.

A service file that sets `false` or `""` wins over a non-empty base value, because only the
properties present in that document are touched.

Files are searched in `.`, `..`, `../..`, `~/`, and `~/.config`. The first match wins. An absolute
`path` is used as-is. If no file exists, values come from environment variables alone.

### Naming the files per environment

Use `{env}` in a pattern and pass the environment name as `path`:

```go
cfg, err := config.Load[ServiceConfig](
	"prod",
	config.WithFilePattern("config.{env}.yaml"), // reads config.prod.yaml
)

cfg, err := config.LoadWithBase[BaseConfig, ServiceConfig](
	"prod",
	config.WithBaseFilePattern("base.{env}.yaml"), // reads base.prod.yaml
)
```

A pattern without `{env}` names the same file for every environment.

### Search paths

```go
cfg, err := config.Load[ServiceConfig](
	"config.yaml",
	config.WithSearchPaths("/etc/myapp", "."),
)
```

Paths are checked in the order given. Calling `WithSearchPaths` with no arguments keeps the
defaults.

### Required properties

Every property is required unless it is tagged `required:"false"`. On a struct, that tag makes the
whole subtree optional. Use `required:"true"` to make a property required again inside an optional
subtree.

A false bool and a zero number count as empty, so a required `enabled: false` is reported as
missing. Tag such fields `required:"false"`.

A required property stays required after layering. A service file that sets `api.token: ""` fails
validation unless `token` is tagged `required:"false"`.

## Errors

Both load functions return one of two typed errors, or a wrapped error for internal failures.

| Type                          | Returned when                                                                                            |
| ----------------------------- | -------------------------------------------------------------------------------------------------------- |
| `*validation.ParseError`      | A config file exists but cannot be decoded. `Filename` names it, and `Unwrap` exposes the decoder error. |
| `*validation.ValidationError` | Required properties are empty. `Fields` holds the YAML paths, and `Sources` lists what was read.         |

```go
cfg, err := config.LoadWithBase[BaseConfig, ServiceConfig]("prod")

var parse *validation.ParseError
var invalid *validation.ValidationError

switch {
case errors.As(err, &parse):
	log.Fatalf("fix the YAML in %s: %v", parse.Filename, parse.Err)
case errors.As(err, &invalid):
	log.Fatalf("missing properties: %v", invalid.Fields)
}
```

Check a struct you built yourself with `validation.MissingProperties(&cfg)`, which returns the same
YAML paths.

## Logging

`logging.Logging` configures the console logger that `multilog` writes to.

| Field    | Env var      | Values                                                            | Default |
| -------- | ------------ | ----------------------------------------------------------------- | ------- |
| `Level`  | `LOG_LEVEL`  | `trace`, `debug`, `info`, `warn` (or `warning`), `error`, `fatal` | `trace` |
| `Format` | `LOG_FORMAT` | `text`, `json`                                                    | `text`  |

Names are case-insensitive. An unknown level or format returns an error that names `logging.level`
or `logging.format`.

The level is applied before any other configuration is read, so messages logged during loading
already respect it. `Load` and `LoadWithBase` read the `logging` section from the service file. If
there is no service file, `LoadWithBase` reads it from the base file.

```yaml
# config.yaml
logging:
  level: debug
  format: json
```

Precedence, strongest first:

1. `config.WithLogging(...)` passed to `Load` or `LoadWithBase`, or `.WithLogging(...)` on the
   plugin builder.
2. `LOG_LEVEL` and `LOG_FORMAT` environment variables.
3. The `logging` section of the file.
4. The default.

```bash
LOG_LEVEL=warn ./app
```

```go
cfg, err := config.Load[ServiceConfig](
	"config.yaml",
	config.WithLogging(logging.Logging{
		Level:  "info",
		Format: "json",
	}),
)
```

Empty fields in an override are ignored, so `WithLogging(logging.Logging{Format: "json"})` changes
only the format.

## Loader API

`LoadWithPlugins` accepts explicit sources and an optional logging override. Sources are added in
the order given and each later source wins.

```go
cfg := &AppConfig{}

err := config.LoadWithPlugins(
	config.FromYAML(sources.YAMLOpts{
		Paths:    []string{".", "..", "../..", "~/", "~/.config"},
		Filename: "config.yaml",
	}),
	config.FromEnv(sources.EnvOpts{Prefix: "APP"}),
).WithLogging(logging.Logging{
		Level:  "debug",
		Format: "text",
	}).Build(cfg)
if err != nil {
	log.Fatalf("config: %v", err)
}
```

`LoadWithPlugins` applies logging only when you call `.WithLogging`. It does not read the `logging`
section of a file or `LOG_LEVEL`. Use `Load` or `LoadWithBase` for that.

`YAMLOpts` takes either `Paths` plus `Filename` (searched in order) or a single `Path` used as-is.
`EnvOpts.Prefix` is prepended to the environment variable names.

## Validation tags

Tags come from `github.com/mateothegreat/go-validation`. Separate multiple values with spaces:

```go
type ServerConfig struct {
	Name        string `yaml:"name"        validate:"required,minlen=3,maxlen=50"`
	Port        int    `yaml:"port"        validate:"min=1,max=65535"`
	Environment string `yaml:"environment" validate:"oneof=dev staging prod"`
	Version     string `yaml:"version"     validate:"required,regex=^v[0-9]+\\.[0-9]+\\.[0-9]+$"`
	Debug       bool   `yaml:"debug"       required:"false"`
}
```

## Examples

See the [`examples/`](../examples) directory:

- [`0-simple/`](../examples/0-simple): plugin loader with YAML and environment sources, and logging
  through `WithLogging`.
- [`1-basic-validation/`](../examples/1-basic-validation): basic loading and validation.
- [`2-embedded-generation/`](../examples/2-embedded-generation): nested structs.
- [`3-cli-usage/`](../examples/3-cli-usage): command-line integration.
- [`4-ast-validation/`](../examples/4-ast-validation): custom error messages and validation groups.
- [`5-optimized-validation/`](../examples/5-optimized-validation): bit-field error tracking.
