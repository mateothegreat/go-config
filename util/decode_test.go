package util

import (
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsEmpty(t *testing.T) {
	t.Parallel()

	var (
		nilSlice  []string
		nilMap    map[string]int
		nilChan   chan int
		nilFunc   func()
		nilPtr    *int
		nonNilInt = 42
		zeroInt   = 0
	)

	type inner struct {
		A string
		B int
	}

	type outer struct {
		Inner inner
		Tags  [2]string
	}

	now := time.Date(2026, time.December, 27, 1, 2, 3, 0, time.UTC)

	tests := []struct {
		name string
		val  reflect.Value
		want bool
	}{
		{name: "invalid reflect.Value", val: reflect.Value{}, want: true},

		// Arrays
		{name: "zero [2]string array", val: reflect.ValueOf([2]string{}), want: true},
		{name: "non-zero [2]string array first elem", val: reflect.ValueOf([2]string{"a", ""}), want: false},
		{name: "non-zero [2]string array second elem", val: reflect.ValueOf([2]string{"", "b"}), want: false},
		{name: "zero-length [0]string array", val: reflect.ValueOf([0]string{}), want: true},

		// Complex numbers
		{name: "zero complex64", val: reflect.ValueOf(complex64(0)), want: true},
		{name: "non-zero complex64 real", val: reflect.ValueOf(complex64(1 + 0i)), want: false},
		{name: "non-zero complex64 imag", val: reflect.ValueOf(complex64(0 + 2i)), want: false},
		{name: "zero complex128", val: reflect.ValueOf(complex128(0)), want: true},
		{name: "non-zero complex128", val: reflect.ValueOf(complex128(3 + 4i)), want: false},

		// Channels
		{name: "nil chan", val: reflect.ValueOf(nilChan), want: true},
		{name: "non-nil chan", val: reflect.ValueOf(make(chan int)), want: false},

		// Functions
		{name: "nil func", val: reflect.ValueOf(nilFunc), want: true},
		{name: "non-nil func", val: reflect.ValueOf(func() {}), want: false},

		// Slices
		{name: "nil slice", val: reflect.ValueOf(nilSlice), want: true},
		{name: "empty slice", val: reflect.ValueOf([]string{}), want: true},
		{name: "non-empty slice", val: reflect.ValueOf([]string{"x"}), want: false},

		// Maps
		{name: "nil map", val: reflect.ValueOf(nilMap), want: true},
		{name: "empty map", val: reflect.ValueOf(map[string]int{}), want: true},
		{name: "non-empty map", val: reflect.ValueOf(map[string]int{"k": 1}), want: false},

		// Structs & time.Time
		{name: "zero struct", val: reflect.ValueOf(outer{}), want: true},
		{name: "non-zero nested struct", val: reflect.ValueOf(outer{Inner: inner{A: "hi"}}), want: false},
		{name: "non-zero array field in struct", val: reflect.ValueOf(outer{Tags: [2]string{"x", ""}}), want: false},
		{name: "zero time.Time", val: reflect.ValueOf(time.Time{}), want: true},
		{name: "non-zero time.Time", val: reflect.ValueOf(now), want: false},

		// Primitives and pointers
		{name: "empty string", val: reflect.ValueOf(""), want: true},
		{name: "non-empty string", val: reflect.ValueOf("ok"), want: false},
		{name: "false bool", val: reflect.ValueOf(false), want: true},
		{name: "true bool", val: reflect.ValueOf(true), want: false},
		{name: "zero int", val: reflect.ValueOf(0), want: true},
		{name: "non-zero int", val: reflect.ValueOf(7), want: false},
		{name: "zero uint", val: reflect.ValueOf(uint(0)), want: true},
		{name: "non-zero uint", val: reflect.ValueOf(uint(7)), want: false},
		{name: "zero float64", val: reflect.ValueOf(0.0), want: true},
		{name: "non-zero float64", val: reflect.ValueOf(1.5), want: false},
		{name: "nil pointer", val: reflect.ValueOf(nilPtr), want: true},
		{name: "non-nil pointer to zero", val: reflect.ValueOf(&zeroInt), want: false},
		{name: "non-nil pointer", val: reflect.ValueOf(&nonNilInt), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsEmpty(tc.val))
		})
	}
}

func TestMergeMissing_InvalidAndNonStructDoNotPanic(t *testing.T) {
	t.Parallel()

	type sample struct {
		Name string
	}

	validStruct := reflect.ValueOf(&sample{}).Elem()
	intVal := reflect.ValueOf(123)
	sliceVal := reflect.ValueOf([]string{"a"})

	assert.NotPanics(t, func() {
		MergeMissing(reflect.Value{}, reflect.Value{})
		MergeMissing(reflect.Value{}, validStruct)
		MergeMissing(validStruct, reflect.Value{})
		MergeMissing(intVal, validStruct)
		MergeMissing(validStruct, intVal)
		MergeMissing(sliceVal, sliceVal)
	})
}

func TestMerge_FixedSizeArray(t *testing.T) {
	t.Parallel()

	type cfg struct {
		EmptyTags [2]string
		SetTags   [2]string
	}

	dst := &cfg{
		SetTags: [2]string{"keep", ""},
	}
	src := &cfg{
		EmptyTags: [2]string{"from-src-1", "from-src-2"},
		SetTags:   [2]string{"override-1", "override-2"},
	}

	require.NoError(t, Merge(dst, src))
	assert.Equal(t, [2]string{"from-src-1", "from-src-2"}, dst.EmptyTags)
	assert.Equal(t, [2]string{"keep", ""}, dst.SetTags)
}

func TestMerge_OpaqueStructTime(t *testing.T) {
	t.Parallel()

	type cfg struct {
		CreatedAt time.Time
		UpdatedAt time.Time
	}

	tSrc1 := time.Date(2026, time.January, 1, 10, 0, 0, 0, time.UTC)
	tSrc2 := time.Date(2026, time.February, 2, 12, 0, 0, 0, time.UTC)
	tDst := time.Date(2026, time.March, 3, 15, 0, 0, 0, time.UTC)

	dst := &cfg{
		UpdatedAt: tDst,
	}
	src := &cfg{
		CreatedAt: tSrc1,
		UpdatedAt: tSrc2,
	}

	require.NoError(t, Merge(dst, src))
	assert.True(t, dst.CreatedAt.Equal(tSrc1), "zero time.Time should be copied from src")
	assert.True(t, dst.UpdatedAt.Equal(tDst), "non-zero time.Time on dst should be preserved")
}

type unexportedBase struct {
	Host string
	Port int
}

func TestMerge_EmbeddedUnexportedStruct(t *testing.T) {
	t.Parallel()

	type cfg struct {
		unexportedBase
		Name string
	}

	dst := &cfg{
		unexportedBase: unexportedBase{
			Host: "dst-host",
		},
	}
	src := &cfg{
		unexportedBase: unexportedBase{
			Host: "src-host",
			Port: 6379,
		},
		Name: "service",
	}

	require.NoError(t, Merge(dst, src))
	assert.Equal(t, "dst-host", dst.Host, "existing promoted field should be preserved")
	assert.Equal(t, 6379, dst.Port, "missing promoted field from embedded unexported struct should be copied")
	assert.Equal(t, "service", dst.Name)
}

func TestMerge_NilEmbeddedStructPointerDoesNotPanic(t *testing.T) {
	t.Parallel()

	type Base struct {
		Host string
		Port int
	}

	type dstCfg struct {
		*Base
		Name string
	}

	type srcCfg struct {
		Host string
		Port int
		Name string
	}

	t.Run("nil embedded pointer skipped safely", func(t *testing.T) {
		t.Parallel()

		dst := &dstCfg{} // dst.Base is nil
		src := &srcCfg{
			Host: "localhost",
			Port: 8080,
			Name: "app",
		}

		require.NotPanics(t, func() {
			err := Merge(dst, src)
			require.NoError(t, err)
		})
		assert.Nil(t, dst.Base)
		assert.Equal(t, "app", dst.Name)
	})

	t.Run("non-nil embedded pointer receives promoted fields", func(t *testing.T) {
		t.Parallel()

		dst := &dstCfg{
			Base: &Base{Host: "existing"},
		}
		src := &srcCfg{
			Host: "localhost",
			Port: 8080,
			Name: "app",
		}

		require.NoError(t, Merge(dst, src))
		assert.Equal(t, "existing", dst.Base.Host)
		assert.Equal(t, 8080, dst.Base.Port)
		assert.Equal(t, "app", dst.Name)
	})
}
