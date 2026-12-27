package sources

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mateothegreat/go-multilog/multilog"
	"gopkg.in/yaml.v3"
)

// YAMLOpts are the options for the YAML plugin
type YAMLOpts struct {
	// Paths are the directories searched in order for Filename.
	Paths []string
	// Filename is the file name to look for inside each of Paths. When Paths
	// is empty, Filename is used as a path as-is.
	Filename string
}

// YAMLSource is the YAML file configuration source
type YAMLSource struct {
	Path string
	// searched lists the candidate paths checked when no file was found, so
	// Load can report them instead of a misleading bare-filename error.
	searched []string
}

// YAMLFactory creates YAML source plugins
type YAMLFactory struct{}

// expandHome expands a leading "~" or "~/" to the current user's home directory.
func expandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}

	if p == "~" {
		return home
	}

	return filepath.Join(home, p[2:])
}

// Create creates a new YAML plugin instance.
//
// When Paths and Filename are set, the first existing candidate
// filepath.Join(dir, Filename) is used. If none exists, Create still succeeds
// and Load returns an error listing every candidate that was searched.
func (f *YAMLFactory) Create(opts any) (Plugin, error) {
	o, ok := opts.(YAMLOpts)
	if !ok {
		return nil, fmt.Errorf("yaml: invalid options type %T, expected sources.YAMLOpts", opts)
	}

	expandedFilename := expandHome(o.Filename)

	if len(o.Paths) == 0 || o.Filename == "" {
		return &YAMLSource{Path: expandedFilename}, nil
	}

	if filepath.IsAbs(expandedFilename) {
		if fi, err := os.Stat(expandedFilename); err == nil && !fi.IsDir() {
			multilog.Debug("yaml.go:YAMLFactory.Create", "found YAML file", map[string]any{
				"path": expandedFilename,
			})
			return &YAMLSource{Path: expandedFilename}, nil
		}
		return &YAMLSource{searched: []string{expandedFilename}}, nil
	}

	src := &YAMLSource{}
	for _, dir := range o.Paths {
		candidate := filepath.Join(expandHome(dir), expandedFilename)
		src.searched = append(src.searched, candidate)
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
			src.Path = candidate
			multilog.Debug("yaml.go:YAMLFactory.Create", "found YAML file", map[string]any{
				"path": candidate,
			})
			break
		}
	}
	return src, nil
}

// Metadata returns YAML plugin metadata
func (f *YAMLFactory) Metadata() PluginMetadata {
	return PluginMetadata{
		Name:        "yaml",
		Version:     "1.0.0",
		Description: "YAML file configuration source",
		Author:      "go-config",
		Type:        "source",
		Features:    []string{"file-based", "structured"},
	}
}

// Name returns the plugin name
func (y *YAMLSource) Name() string {
	return "yaml"
}

// Load loads configuration from a YAML file.
//
// If no file was found during Create, the returned error wraps
// os.ErrNotExist and names every searched path.
func (y *YAMLSource) Load(ctx context.Context) (map[string]any, error) {
	if y.Path == "" {
		return nil, fmt.Errorf("yaml: no config file found, searched %v: %w", y.searched, os.ErrNotExist)
	}

	raw, err := os.ReadFile(y.Path)
	if err != nil {
		multilog.Error("go-config.sources.yaml", "failed to read YAML file", map[string]any{
			"error": err,
			"path":  y.Path,
		})
		return nil, err
	}

	var data map[string]any

	err = yaml.Unmarshal(raw, &data)
	if err != nil {
		multilog.Error("go-config.sources.yaml", "failed to unmarshal YAML file", map[string]any{
			"error": err,
			"path":  y.Path,
		})
		return nil, err
	}
	return data, err
}
