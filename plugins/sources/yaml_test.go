package sources

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestYAMLFactory_SearchOrderAcrossMultiplePaths(t *testing.T) {
	t.Parallel()

	dir1 := t.TempDir()
	dir2 := t.TempDir()
	dir3 := t.TempDir()

	require.NoError(t, os.WriteFile(filepath.Join(dir2, "config.yaml"), []byte("source: second\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir3, "config.yaml"), []byte("source: third\n"), 0o600))

	factory := &YAMLFactory{}
	plugin, err := factory.Create(YAMLOpts{
		Paths:    []string{dir1, dir2, dir3},
		Filename: "config.yaml",
	})
	require.NoError(t, err)

	src, ok := plugin.(*YAMLSource)
	require.True(t, ok)
	assert.Equal(t, filepath.Join(dir2, "config.yaml"), src.Path)

	data, err := plugin.Load(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "second", data["source"])
}

func TestYAMLFactory_HomeExpansion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	t.Run("expands tilde in Paths", func(t *testing.T) {
		require.NoError(t, os.WriteFile(filepath.Join(home, "home.yaml"), []byte("loc: home\n"), 0o600))

		factory := &YAMLFactory{}
		plugin, err := factory.Create(YAMLOpts{
			Paths:    []string{"~"},
			Filename: "home.yaml",
		})
		require.NoError(t, err)

		data, err := plugin.Load(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "home", data["loc"])
	})

	t.Run("expands tilde slash config dir in Paths", func(t *testing.T) {
		cfgDir := filepath.Join(home, ".config")
		require.NoError(t, os.MkdirAll(cfgDir, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "app.yaml"), []byte("loc: dotconfig\n"), 0o600))

		factory := &YAMLFactory{}
		plugin, err := factory.Create(YAMLOpts{
			Paths:    []string{t.TempDir(), "~/.config"},
			Filename: "app.yaml",
		})
		require.NoError(t, err)

		data, err := plugin.Load(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "dotconfig", data["loc"])
	})

	t.Run("expands tilde in Filename", func(t *testing.T) {
		cfgDir := filepath.Join(home, ".config")
		require.NoError(t, os.MkdirAll(cfgDir, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "direct.yaml"), []byte("loc: direct\n"), 0o600))

		factory := &YAMLFactory{}
		plugin, err := factory.Create(YAMLOpts{
			Paths:    []string{t.TempDir()},
			Filename: "~/.config/direct.yaml",
		})
		require.NoError(t, err)

		data, err := plugin.Load(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "direct", data["loc"])
	})
}

func TestYAMLFactory_AbsoluteFilenameWithNonEmptyPaths(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	absFile := filepath.Join(dir, "explicit.yaml")
	require.NoError(t, os.WriteFile(absFile, []byte("mode: absolute\n"), 0o600))

	factory := &YAMLFactory{}

	t.Run("existing absolute filename ignores Paths", func(t *testing.T) {
		t.Parallel()

		plugin, err := factory.Create(YAMLOpts{
			Paths:    []string{t.TempDir(), t.TempDir()},
			Filename: absFile,
		})
		require.NoError(t, err)

		src, ok := plugin.(*YAMLSource)
		require.True(t, ok)
		assert.Equal(t, absFile, src.Path)

		data, err := plugin.Load(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "absolute", data["mode"])
	})

	t.Run("missing absolute filename does not join onto Paths", func(t *testing.T) {
		t.Parallel()

		missingAbs := filepath.Join(dir, "missing.yaml")
		otherDir := t.TempDir()

		plugin, err := factory.Create(YAMLOpts{
			Paths:    []string{otherDir},
			Filename: missingAbs,
		})
		require.NoError(t, err)

		src, ok := plugin.(*YAMLSource)
		require.True(t, ok)
		assert.Empty(t, src.Path)
		assert.Equal(t, []string{missingAbs}, src.searched)

		_, err = plugin.Load(context.Background())
		require.ErrorIs(t, err, os.ErrNotExist)
		assert.Contains(t, err.Error(), missingAbs)
		assert.NotContains(t, err.Error(), otherDir)
	})
}

func TestYAMLFactory_SkipsDirectoryMatchingFilename(t *testing.T) {
	t.Parallel()

	dirWithSubdir := t.TempDir()
	dirWithFile := t.TempDir()

	// Create a directory named "config.yaml" in the first search path.
	require.NoError(t, os.Mkdir(filepath.Join(dirWithSubdir, "config.yaml"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dirWithFile, "config.yaml"), []byte("picked: file\n"), 0o600))

	factory := &YAMLFactory{}
	plugin, err := factory.Create(YAMLOpts{
		Paths:    []string{dirWithSubdir, dirWithFile},
		Filename: "config.yaml",
	})
	require.NoError(t, err)

	src, ok := plugin.(*YAMLSource)
	require.True(t, ok)
	assert.Equal(t, filepath.Join(dirWithFile, "config.yaml"), src.Path)

	data, err := plugin.Load(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "file", data["picked"])
}

func TestYAMLSource_MissingFileLoadWrapsErrNotExistAndListsSearched(t *testing.T) {
	t.Parallel()

	dir1 := t.TempDir()
	dir2 := t.TempDir()

	factory := &YAMLFactory{}
	plugin, err := factory.Create(YAMLOpts{
		Paths:    []string{dir1, dir2},
		Filename: "nope.yaml",
	})
	require.NoError(t, err)

	_, err = plugin.Load(context.Background())
	require.Error(t, err)
	assert.ErrorIs(t, err, os.ErrNotExist)
	assert.Contains(t, err.Error(), filepath.Join(dir1, "nope.yaml"))
	assert.Contains(t, err.Error(), filepath.Join(dir2, "nope.yaml"))
}

func TestYAMLFactory_CreateWrongOptsReturnsError(t *testing.T) {
	t.Parallel()

	factory := &YAMLFactory{}

	for _, badOpts := range []any{nil, "config.yaml", EnvOpts{}, 42} {
		var plugin Plugin
		var err error
		require.NotPanics(t, func() {
			plugin, err = factory.Create(badOpts)
		})
		assert.Nil(t, plugin)
		assert.Error(t, err)
	}
}
