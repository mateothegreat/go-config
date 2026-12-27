package validation

import (
	"fmt"
	"reflect"
	"strings"
)

// Struct tags read by the validator.
//
// The yaml tag is the source of truth for property names because that is what you actually type in
// a config file. The required tag opts a property (or a whole section) out of
// the emptiness check.
const (
	yamlTag     = "yaml"
	requiredTag = "required"
)

// propertySeparator joins property path segments so a reported name reads exactly like the path you
// would follow in the YAML document, for example "database.password".
const propertySeparator = "."

// ValidationError reports required properties that were left empty after every source (base file,
// service file, and environment variables) has been read and merged.
//
// You get the property paths back in two forms: Fields holds them as machine readable YAML paths so
// you can react to a specific property programmatically, and Error renders them for humans. Always
// prefer Fields over string matching on the message.
type ValidationError struct {
	// Filename is the filename passed to Load or LoadWithBase, for example "config.yaml" or
	// "prod".
	Filename string

	// Sources lists every source that contributed, weakest first, ending with EnvSource. Use it to
	// tell the reader where a missing property can be set.
	Sources []string

	// Fields holds the full YAML property paths that are required but empty, in declaration order.
	Fields []string
}

// Error renders the missing property paths in a single line.
func (e *ValidationError) Error() string {
	return fmt.Sprintf(
		"config %q from %s is missing required properties: %s",
		e.Filename, strings.Join(e.Sources, ", "), strings.Join(e.Fields, ", "),
	)
}

// ParseError reports a config source that exists but could not be decoded, for example malformed
// YAML or a value that does not fit the target Go type.
//
// Wrapping matters here: a loader that drops decode errors turns a typo in a YAML file into a
// silently zero valued config. Unwrap keeps the underlying decoder error reachable through
// errors.Is and errors.As.
type ParseError struct {
	// Source is the file path that failed to decode, or Filename for the filename passed to Load or LoadWithBase.
	Filename string

	// Err is the underlying decoder error.
	Err error
}

// Error renders the failing source together with the decoder error.
func (e *ParseError) Error() string {
	return fmt.Sprintf("failed to read config from %s: %v", e.Filename, e.Err)
}

// Unwrap exposes the underlying decoder error to errors.Is and errors.As.
func (e *ParseError) Unwrap() error { return e.Err }

// MissingProperties walks a config struct and returns the YAML property paths of every required
// property that holds an empty value.
//
// Use it when you want to inspect a config you assembled yourself, or when you want to report
// missing values without aborting. Load and LoadWithBase call it for you and turn a non empty
// result into a ValidationError.
//
// How a property is named:
//
//   - The yaml tag wins, minus its options, so `yaml:"baseUrl,omitempty"` reports as "baseUrl".
//   - A field without a yaml tag falls back to the lowercased field name, which is what gopkg.in
//     yaml.v3 looks for by default.
//   - `yaml:"-"` is skipped, because that property can never be set from a file.
//   - An embedded struct without a yaml tag adds no path segment, so promoted fields of an
//     embedded base config report as "environment.name" rather than ".environment.name".
//   - Slice and array elements report their index, for example "ports[0].port".
//   - Map values report their key, for example "images.worker.image".
//
// How required is decided:
//
//   - Everything is required by default.
//   - `required:"false"` makes a property optional, and on a struct it makes the whole subtree
//     optional so you can mark an entire section as not needed.
//   - `required:"true"` forces a property back to required, even inside an optional subtree.
//
// Watch out for two edge cases. A false bool and a zero number count as empty, so a required
// `enabled: false` is reported as missing. Keep those fields `required:"false"`. Structs with only
// unexported fields, such as time.Time, expose nothing to walk, so they are never reported.
//
// Example, reporting the paths yourself:
//
//	missing, err := goconfig.MissingProperties(&cfg)
//	if err != nil {
//		return err
//	}
//	for _, path := range missing {
//		log.Printf("please set %s", path)
//	}
//
// Example, reacting to a single property:
//
//	missing, _ := goconfig.MissingProperties(&cfg)
//	if slices.Contains(missing, "database.password") {
//		return errors.New("database password is mandatory in this service")
//	}
func MissingProperties(v any) ([]string, error) {
	val, err := StructValue(reflect.ValueOf(v))
	if err != nil {
		return nil, err
	}

	return missingProperties(val, "", true), nil
}

// missingProperties is the recursive worker behind MissingProperties. It carries the property path
// built so far and whether the enclosing section is required, so children can inherit optionality.
func missingProperties(val reflect.Value, path string, required bool) []string {
	var missing []string

	structType := val.Type()
	for i := 0; i < structType.NumField(); i++ {
		field := structType.Field(i)
		if !isVisible(field) {
			continue
		}

		name, skip := propertyName(field)
		if skip {
			continue
		}

		fieldPath := joinProperty(path, name)
		fieldRequired := required
		switch field.Tag.Get(requiredTag) {
		case "true":
			fieldRequired = true
		case "false":
			fieldRequired = false
		}

		missing = append(missing, missingValue(val.Field(i), fieldPath, fieldRequired)...)
	}

	return missing
}

// missingValue reports the paths missing under a single value, descending through pointers, structs,
// slices, arrays, and maps so nested properties are named in full.
func missingValue(val reflect.Value, path string, required bool) []string {
	for val.Kind() == reflect.Ptr || val.Kind() == reflect.Interface {
		if val.IsNil() {
			if required {
				return []string{path}
			}
			return nil
		}
		val = val.Elem()
	}

	switch val.Kind() {
	case reflect.Struct:
		if val.Type().NumField() == 0 {
			return nil
		}
		return missingProperties(val, path, required)

	case reflect.Slice, reflect.Array:
		if val.Len() == 0 {
			if required {
				return []string{path}
			}
			return nil
		}
		if !hasNamedProperties(val.Type().Elem()) {
			return nil
		}
		var missing []string
		for i := 0; i < val.Len(); i++ {
			missing = append(
				missing,
				missingValue(val.Index(i), fmt.Sprintf("%s[%d]", path, i), required)...)
		}
		return missing

	case reflect.Map:
		if val.Len() == 0 {
			if required {
				return []string{path}
			}
			return nil
		}
		if !hasNamedProperties(val.Type().Elem()) {
			return nil
		}
		var missing []string
		for _, key := range val.MapKeys() {
			keyPath := joinProperty(path, mapKeyName(key))
			missing = append(missing, missingValue(val.MapIndex(key), keyPath, required)...)
		}
		return missing
	}

	if required && isEmpty(val) {
		return []string{path}
	}

	return nil
}

// hasNamedProperties reports whether a container element type is worth descending into, which is
// true only for structs (or pointers to structs) that expose at least one named property.
func hasNamedProperties(elem reflect.Type) bool {
	for elem.Kind() == reflect.Ptr {
		elem = elem.Elem()
	}
	if elem.Kind() != reflect.Struct {
		return false
	}

	for i := 0; i < elem.NumField(); i++ {
		if isVisible(elem.Field(i)) {
			return true
		}
	}

	return false
}

// isVisible reports whether a struct field participates in YAML decoding.
//
// An unexported field is invisible, with one exception that matters here: an embedded field whose
// type is unexported still promotes its exported properties, so it must be walked rather than
// skipped. That mirrors how gopkg.in/yaml.v3 decides which fields to fill.
func isVisible(field reflect.StructField) bool {
	return field.PkgPath == "" || field.Anonymous
}

// mapKeyName renders a map key as a property path segment, falling back to reflect's own formatting
// for the rare key that cannot be read through an interface, such as a key inside an embedded
// unexported struct.
func mapKeyName(key reflect.Value) string {
	switch {
	case key.Kind() == reflect.String:
		return key.String()
	case key.CanInterface():
		return fmt.Sprintf("%v", key.Interface())
	default:
		return fmt.Sprint(key)
	}
}

// propertyName resolves the YAML name of a struct field and reports whether to skip the field.
//
// An embedded struct with no yaml tag returns an empty name on purpose: its fields are inlined into
// the parent, so they must not gain an extra path segment.
func propertyName(field reflect.StructField) (string, bool) {
	name := strings.TrimSpace(strings.Split(field.Tag.Get(yamlTag), ",")[0])

	switch {
	case name == "-":
		return "", true
	case name != "":
		return name, false
	case field.Anonymous:
		return "", false
	default:
		return strings.ToLower(field.Name), false
	}
}

// joinProperty appends a segment to a property path, tolerating the empty segment produced by
// inlined embedded structs and the empty prefix used at the root.
func joinProperty(path, name string) string {
	switch {
	case name == "":
		return path
	case path == "":
		return name
	default:
		return path + propertySeparator + name
	}
}

// structValue dereferences pointers until it reaches a struct, returning a descriptive error when
// the input is nil or is not a struct at all.
func StructValue(val reflect.Value) (reflect.Value, error) {
	if !val.IsValid() {
		return reflect.Value{}, fmt.Errorf("expected a struct or a pointer to a struct, got nil")
	}

	for val.Kind() == reflect.Ptr || val.Kind() == reflect.Interface {
		if val.IsNil() {
			return reflect.Value{}, fmt.Errorf("expected a non-nil %s", val.Type())
		}
		val = val.Elem()
	}

	if val.Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("expected a struct, got %s", val.Kind())
	}

	return val, nil
}

// isEmpty reports whether a value counts as unset for validation and for merging.
//
// The rules are deliberately simple: a zero number, a false bool, an empty string, an empty
// container, and a nil pointer are all empty. That means a meaningful `false` or `0` needs
// `required:"false"`, and the merge cannot tell such a value from an unset one, which is why
// LoadWithBase layers the service file onto the base type before merging.
//
// Arrays are the one place the rules differ, and for good reason. A fixed size array always reports
// a non zero length, so length alone would mark `[2]string{}` as populated; comparing against the
// zero value instead treats an untouched array as empty.
func isEmpty(val reflect.Value) bool {
	switch val.Kind() {
	case reflect.String:
		return val.Len() == 0
	case reflect.Bool:
		return !val.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return val.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return val.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return val.Float() == 0
	case reflect.Complex64, reflect.Complex128:
		return val.Complex() == 0
	case reflect.Interface, reflect.Ptr, reflect.Func, reflect.Chan:
		return val.IsNil()
	case reflect.Slice, reflect.Map:
		return val.Len() == 0
	case reflect.Array, reflect.Struct:
		return val.IsZero()
	}

	return false
}
