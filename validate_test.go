// Tests for property name resolution, required detection, and the error types.
//
// These tests drive the validator directly with Go structs instead of going through YAML files.
// That is deliberate: the naming rules are the contract you rely on when a service refuses to
// start, so each rule gets an explicit expectation you can read without reconstructing a file
// layout in your head. The loader level tests in config_test.go then confirm the same paths come
// out of Load and LoadWithBase.
package goconfig

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// inlineSection is embedded without a yaml tag, so its properties are inlined into the parent and
// must be reported without an extra path segment. Its type is unexported on purpose, because an
// embedded unexported type still promotes exported properties and must not be skipped.
type inlineSection struct {
	Token string `yaml:"token"`
}

// namedPort is used as a slice element and as a map value, so element paths can be checked.
type namedPort struct {
	Name string `yaml:"name"`
	Port int    `yaml:"port"`
}

// section exercises the interaction between an explicitly named property and an optional sibling.
type section struct {
	Value    string `yaml:"value"`
	Optional string `yaml:"optional" required:"false"`
}

// validationTarget collects every naming and optionality rule the validator implements, so one
// table test can cover them together.
type validationTarget struct {
	inlineSection
	Renamed   string `yaml:"renamed,omitempty"`
	Ignored   string `yaml:"-"`
	NoTag     string
	Section   section `yaml:"section"`
	Optional  section `yaml:"optional" required:"false"`
	ForcedOpt struct {
		Needed string `yaml:"needed" required:"true"`
		Other  string `yaml:"other"`
	} `yaml:"forcedOpt" required:"false"`
	Pointer  *section             `yaml:"pointer"`
	OptPtr   *section             `yaml:"optPtr" required:"false"`
	Ports    []namedPort          `yaml:"ports"`
	Images   map[string]namedPort `yaml:"images"`
	Tags     []string             `yaml:"tags" required:"false"`
	Endpoint string               `yaml:"endpoint" required:"false"`
	hidden   string
}

// TestMissingProperties exercises the validator directly, which is easier to read than driving
// every naming rule through YAML files and keeps the rules documented in one place.
func TestMissingProperties(t *testing.T) {
	tests := []struct {
		name   string
		target func() validationTarget
		fields []string
	}{
		{
			name:   "zero value reports every required path",
			target: func() validationTarget { return validationTarget{} },
			fields: []string{
				"token",
				"renamed",
				"notag",
				"section.value",
				"forcedOpt.needed",
				"pointer",
				"ports",
				"images",
			},
		},
		{
			name: "containers report element and key paths",
			target: func() validationTarget {
				target := validationTarget{}
				target.Ports = []namedPort{{Name: "http"}}
				target.Images = map[string]namedPort{"worker": {Port: 8080}}
				target.Pointer = &section{}
				return target
			},
			fields: []string{
				"token",
				"renamed",
				"notag",
				"section.value",
				"forcedOpt.needed",
				"pointer.value",
				"ports[0].port",
				"images.worker.name",
			},
		},
		{
			name: "every element of a container is reported",
			target: func() validationTarget {
				target := validationTarget{}
				target.Ports = []namedPort{{Name: "http", Port: 80}, {Name: "ssh"}, {Port: 443}}
				return target
			},
			fields: []string{
				"token",
				"renamed",
				"notag",
				"section.value",
				"forcedOpt.needed",
				"pointer",
				"ports[1].port",
				"ports[2].name",
				"images",
			},
		},
		{
			name: "fully populated reports nothing",
			target: func() validationTarget {
				target := validationTarget{}
				target.Token = "token"
				target.Renamed = "renamed"
				target.NoTag = "notag"
				target.Section.Value = "value"
				target.ForcedOpt.Needed = "needed"
				target.Pointer = &section{Value: "value"}
				target.Ports = []namedPort{{Name: "http", Port: 80}}
				target.Images = map[string]namedPort{"worker": {Name: "http", Port: 8080}}
				return target
			},
			fields: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := tt.target()

			missing, err := MissingProperties(&target)
			require.NoError(t, err)
			assert.Equal(t, tt.fields, missing)

			byValue, err := MissingProperties(target)
			require.NoError(t, err)
			assert.Equal(t, missing, byValue, "a struct and a pointer to it validate the same")
		})
	}
}

// TestMissingPropertiesIgnoresSkippedFields spells out the two fields that must never be reported,
// because neither can be set from a config file.
func TestMissingPropertiesIgnoresSkippedFields(t *testing.T) {
	missing, err := MissingProperties(validationTarget{})
	require.NoError(t, err)

	assert.NotContains(t, missing, "ignored", `yaml:"-" is never reported`)
	assert.NotContains(t, missing, "hidden", "unexported fields are never reported")
	assert.NotContains(t, missing, "optional.value", "an optional section makes its subtree optional")
	assert.NotContains(t, missing, "forcedOpt.other", "optionality is inherited by siblings")
	assert.NotContains(t, missing, "tags", "an optional container is not reported when empty")
}

// containerTarget covers the container element types the validator has to decide about: scalars it
// cannot name, pointers it must follow, and structs with nothing exported to report.
type containerTarget struct {
	Tags      []string          `yaml:"tags"`
	Pointers  []*section        `yaml:"pointers"`
	Opaque    []opaqueElement   `yaml:"opaque"`
	Lookup    map[string]string `yaml:"lookup"`
	OptLookup map[string]string `yaml:"optLookup" required:"false"`
	Fixed     [2]namedPort      `yaml:"fixed"`
}

// opaqueElement has no exported properties, so there is nothing the validator could name inside it.
type opaqueElement struct {
	hidden string
}

// TestMissingPropertiesInContainers checks that the validator only descends where it can produce a
// meaningful property name, and reports the container itself otherwise.
func TestMissingPropertiesInContainers(t *testing.T) {
	target := containerTarget{
		Tags:     []string{"a", ""},
		Pointers: []*section{{Value: "set"}, nil, {}},
		Opaque:   []opaqueElement{{}},
		Lookup:   map[string]string{"key": "value"},
	}

	missing, err := MissingProperties(&target)
	require.NoError(t, err)

	assert.Equal(t, []string{
		"pointers[1]",
		"pointers[2].value",
		"fixed[0].name",
		"fixed[0].port",
		"fixed[1].name",
		"fixed[1].port",
	}, missing)

	assert.NotContains(t, missing, "tags[1]", "scalar elements are not named individually")
	assert.NotContains(t, missing, "opaque[0]", "elements without properties are not descended into")
	assert.NotContains(t, missing, "lookup.key", "scalar map values are not named individually")
	assert.NotContains(t, missing, "optLookup", "an optional empty map is not reported")
}

// dynamicTarget covers interface valued properties, which carry no static type to inspect, and an
// empty struct, which has nothing to walk.
type dynamicTarget struct {
	Any     any       `yaml:"any"`
	Filled  any       `yaml:"filled"`
	Nothing struct{}  `yaml:"nothing"`
	OptAny  any       `yaml:"optAny" required:"false"`
	Handler func()    `yaml:"-"`
	Signal  chan int  `yaml:"signal" required:"false"`
	Number  complex64 `yaml:"number" required:"false"`
}

// TestMissingPropertiesWithDynamicValues checks the paths taken for interfaces and empty structs.
func TestMissingPropertiesWithDynamicValues(t *testing.T) {
	target := dynamicTarget{Filled: section{}}

	missing, err := MissingProperties(&target)
	require.NoError(t, err)

	assert.Equal(t, []string{"any", "filled.value"}, missing,
		"a nil interface is reported by name and a filled one is descended into")
}

// TestMissingPropertiesRejectsNonStructs checks the guard rails. Passing something that is not a
// struct is a programming error, and the returned message says so instead of panicking.
func TestMissingPropertiesRejectsNonStructs(t *testing.T) {
	tests := []struct {
		name    string
		target  any
		message string
	}{
		{name: "nil interface", target: nil, message: "got nil"},
		{name: "nil pointer", target: (*validationTarget)(nil), message: "non-nil"},
		{name: "scalar", target: 42, message: "got int"},
		{name: "slice", target: []string{"a"}, message: "got slice"},
		{name: "map", target: map[string]string{}, message: "got map"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			missing, err := MissingProperties(tt.target)
			assert.Nil(t, missing)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.message)
		})
	}
}

// TestPropertyName documents the name resolution rules one field at a time, including the embedded
// struct case that must not produce a leading separator such as ".environment.name".
func TestPropertyName(t *testing.T) {
	type embedded struct{ Value string }
	type named struct {
		Tagged     string `yaml:"tagged"`
		WithOption string `yaml:"withOption,omitempty"`
		Spaced     string `yaml:" spaced , omitempty"`
		Skipped    string `yaml:"-"`
		Untagged   string
		OnlyOption string `yaml:",omitempty"`
		embedded
		Inlined embedded `yaml:",inline"`
		Renamed embedded `yaml:"renamed"`
	}

	tests := []struct {
		field string
		name  string
		skip  bool
	}{
		{field: "Tagged", name: "tagged"},
		{field: "WithOption", name: "withOption"},
		{field: "Spaced", name: "spaced"},
		{field: "Skipped", name: "", skip: true},
		{field: "Untagged", name: "untagged"},
		{field: "OnlyOption", name: "onlyoption"},
		{field: "embedded", name: ""},
		{field: "Inlined", name: "inlined"},
		{field: "Renamed", name: "renamed"},
	}

	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			field, ok := reflect.TypeOf(named{}).FieldByName(tt.field)
			require.True(t, ok)

			name, skip := propertyName(field)
			assert.Equal(t, tt.name, name)
			assert.Equal(t, tt.skip, skip)
		})
	}
}

// TestJoinProperty covers path assembly, including the empty segment an inlined embedded struct
// produces and the empty prefix used at the root of the walk.
func TestJoinProperty(t *testing.T) {
	tests := []struct {
		path string
		name string
		want string
	}{
		{path: "", name: "api", want: "api"},
		{path: "api", name: "token", want: "api.token"},
		{path: "api", name: "", want: "api"},
		{path: "", name: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			assert.Equal(t, tt.want, joinProperty(tt.path, tt.name))
		})
	}
}

// everyKind holds one property per reflect kind the emptiness rules care about, so isEmpty can be
// checked against a zero and a set value for each of them.
type everyKind struct {
	String  string
	Bool    bool
	Int     int
	Int8    int8
	Int16   int16
	Int32   int32
	Int64   int64
	Uint    uint
	Uint8   uint8
	Uint16  uint16
	Uint32  uint32
	Uint64  uint64
	Uintptr uintptr
	Float32 float32
	Float64 float64
	Complex complex128
	Iface   any
	Pointer *string
	Func    func()
	Chan    chan int
	Array   [1]string
	Slice   []string
	Map     map[string]string
	Struct  section
}

// TestIsEmpty pins the emptiness rules that drive both validation and merging.
//
// Read the bool and number rows carefully: false and zero count as empty, which is why a
// meaningfully false property needs `required:"false"` and cannot be overridden with false.
func TestIsEmpty(t *testing.T) {
	text := "value"
	set := everyKind{
		String:  "value",
		Bool:    true,
		Int:     1,
		Int8:    1,
		Int16:   1,
		Int32:   1,
		Int64:   1,
		Uint:    1,
		Uint8:   1,
		Uint16:  1,
		Uint32:  1,
		Uint64:  1,
		Uintptr: 1,
		Float32: 1,
		Float64: 1,
		Complex: 1i,
		Iface:   text,
		Pointer: &text,
		Func:    func() {},
		Chan:    make(chan int),
		Array:   [1]string{"value"},
		Slice:   []string{"value"},
		Map:     map[string]string{"key": "value"},
		Struct:  section{Value: "value"},
	}

	zeroValue := reflect.ValueOf(everyKind{})
	setValue := reflect.ValueOf(set)

	for i := 0; i < zeroValue.NumField(); i++ {
		name := zeroValue.Type().Field(i).Name

		t.Run(name, func(t *testing.T) {
			assert.True(t, isEmpty(zeroValue.Field(i)), "the zero value of %s is empty", name)
			assert.False(t, isEmpty(setValue.Field(i)), "a set %s is not empty", name)
		})
	}

	t.Run("invalid value", func(t *testing.T) {
		assert.False(t, isEmpty(reflect.ValueOf(nil)),
			"an invalid value has no emptiness rule and must not be reported")
	})
}

// TestMapKeyName covers the three ways a map key can be rendered into a property path, including
// the read only key you get when the map lives inside an embedded unexported struct.
func TestMapKeyName(t *testing.T) {
	t.Run("string key", func(t *testing.T) {
		keys := reflect.ValueOf(map[string]string{"worker": ""}).MapKeys()
		assert.Equal(t, "worker", mapKeyName(keys[0]))
	})

	t.Run("non string key", func(t *testing.T) {
		keys := reflect.ValueOf(map[int]string{8080: ""}).MapKeys()
		assert.Equal(t, "8080", mapKeyName(keys[0]))
	})

	t.Run("read only key", func(t *testing.T) {
		type holder struct {
			hidden map[int]string
		}

		field := reflect.ValueOf(holder{hidden: map[int]string{22: ""}}).Field(0)
		keys := field.MapKeys()
		require.False(t, keys[0].CanInterface(), "the key must be read only for this case to apply")
		assert.NotEmpty(t, mapKeyName(keys[0]))
	})
}

// TestHasNamedProperties checks the decision to descend into a container element, which is what
// keeps "tags[0]" out of the report for a slice of strings.
func TestHasNamedProperties(t *testing.T) {
	tests := []struct {
		name string
		elem any
		want bool
	}{
		{name: "struct", elem: namedPort{}, want: true},
		{name: "pointer to struct", elem: &namedPort{}, want: true},
		{name: "scalar", elem: "", want: false},
		{name: "struct without exported fields", elem: opaqueElement{}, want: false},
		{name: "embedded unexported type", elem: validationTarget{}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, hasNamedProperties(reflect.TypeOf(tt.elem)))
		})
	}
}

// TestIsVisible documents which fields take part in decoding, including the embedded unexported
// type whose exported properties are still promoted.
func TestIsVisible(t *testing.T) {
	targetType := reflect.TypeOf(validationTarget{})

	tests := []struct {
		field string
		want  bool
	}{
		{field: "Renamed", want: true},
		{field: "inlineSection", want: true},
		{field: "hidden", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			field, ok := targetType.FieldByName(tt.field)
			require.True(t, ok)
			assert.Equal(t, tt.want, isVisible(field))
		})
	}
}

// TestValidationErrorMessage checks that the rendered message carries the environment, the source,
// and every property path, since that string is what ends up in a startup log.
func TestValidationErrorMessage(t *testing.T) {
	err := &ValidationError{
		Filename:    "prod",
		Sources:     []string{".env.prod.base.yaml", ".env.prod.yaml", EnvSource},
		Fields:      []string{"database.uri", "monitoring.enabled"},
	}

	message := err.Error()
	assert.Contains(t, message, `"prod"`)
	assert.Contains(t, message, ".env.prod.base.yaml, .env.prod.yaml, "+EnvSource)
	assert.Contains(t, message, "database.uri, monitoring.enabled")
}

// TestParseErrorUnwrap checks that the decoder error stays reachable, so callers can match on it
// with errors.Is rather than comparing strings.
func TestParseErrorUnwrap(t *testing.T) {
	decoded := errors.New("yaml: line 2: mapping values are not allowed")
	err := fmt.Errorf("wrapped: %w", &ParseError{Filename: ".env.test.yaml", Err: decoded})

	assert.ErrorIs(t, err, decoded)
	assert.Contains(t, err.Error(), ".env.test.yaml")

	var parseErr *ParseError
	require.ErrorAs(t, err, &parseErr)
	assert.Equal(t, decoded, parseErr.Unwrap())
}
