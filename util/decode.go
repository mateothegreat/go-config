package util

import (
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"

	"github.com/ilyakaznacheev/cleanenv"
	"github.com/mateothegreat/go-config/validation"
	"gopkg.in/yaml.v3"
)

const EnvSource = "env"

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
func Layer(target any, paths ...string) ([]string, error) {
	sources := make([]string, 0, len(paths)+1)

	for _, path := range paths {
		if path == "" {
			continue
		}

		if err := DecodeFile(path, target); err != nil {
			return nil, &validation.ParseError{Filename: path, Err: err}
		}

		sources = append(sources, path)
	}

	if err := cleanenv.ReadEnv(target); err != nil {
		return nil, &validation.ParseError{Filename: EnvSource, Err: err}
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
func DecodeFile(path string, target any) error {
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
func Validate(target any, filename string, sources []string) error {
	missing, err := validation.MissingProperties(target)
	if err != nil {
		return fmt.Errorf("cannot validate config from %s: %w", strings.Join(sources, ", "), err)
	}

	if len(missing) > 0 {
		return &validation.ValidationError{Filename: filename, Sources: sources, Fields: missing}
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
func Merge(cfg, base any) error {
	cfgVal, err := validation.StructValue(reflect.ValueOf(cfg))
	if err != nil {
		return fmt.Errorf("cannot merge base config: %w", err)
	}

	baseVal, err := validation.StructValue(reflect.ValueOf(base))
	if err != nil {
		return fmt.Errorf("cannot merge base config: %w", err)
	}

	MergeMissing(cfgVal, baseVal)

	return nil
}

// IsEmpty reports whether the reflect.Value is a zero/empty value.
func IsEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		return v.Len() == 0
	case reflect.Slice, reflect.Map, reflect.Array:
		return v.Len() == 0
	case reflect.Ptr, reflect.Interface:
		return v.IsNil()
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if !IsEmpty(v.Field(i)) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// mergeMissing is the recursive worker behind merge. Both values must be structs, though they need
// not be the same type: only fields that exist on both sides with an identical type are considered.
func MergeMissing(dst, src reflect.Value) {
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
			MergeMissing(dstField, srcField)
			continue
		}

		if IsEmpty(dstField) && !IsEmpty(srcField) {
			dstField.Set(srcField)
		}
	}
}
