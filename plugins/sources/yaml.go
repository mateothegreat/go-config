package sources

import (
	"context"
	"os"
	"path/filepath"

	"github.com/mateothegreat/go-multilog/multilog"
	"gopkg.in/yaml.v3"
)

// YAMLOpts are the options for the YAML plugin
type YAMLOpts struct {
	Paths    []string
	Filename string
}

// YAMLSource is the YAML file configuration source
type YAMLSource struct {
	Path string
}

// YAMLFactory creates YAML source plugins
type YAMLFactory struct{}

// Create creates a new YAML plugin instance
func (f *YAMLFactory) Create(opts any) (Plugin, error) {
	o := opts.(YAMLOpts)
	multilog.Info("yaml.go:YAMLFactory.Create", "creating YAML plugin", map[string]any{
		"paths":    o.Paths,
		"filename": o.Filename,
	})
	// If Paths and Filename are provided, search for the file
	var path string
	if len(o.Paths) > 0 && o.Filename != "" {
		for _, dir := range o.Paths {
			candidate := filepath.Join(dir, o.Filename)
			multilog.Info("yaml.go:YAMLFactory.Create", "checking YAML file", map[string]any{
				"path": candidate,
			})
			if _, err := os.Stat(candidate); err == nil {
				path = candidate
				multilog.Info("yaml.go:YAMLFactory.Create", "found YAML file", map[string]any{
					"path": path,
				})
				break
			}
		}
		// If not found in search paths, use the filename as-is
		if path == "" {
			path = o.Filename
		}
	} else if o.Filename != "" {
		path = o.Filename
	}

	return &YAMLSource{Path: path}, nil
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

// Load loads configuration from a YAML file
func (y *YAMLSource) Load(ctx context.Context) (map[string]any, error) {
	raw, err := os.ReadFile(y.Path)
	if err != nil {
		multilog.Debug("go-config.sources.yaml", "failed to read YAML file", map[string]any{
			"error": err,
			"path":  y.Path,
		})
		return nil, err
	}

	var data map[string]any

	err = yaml.Unmarshal(raw, &data)
	if err != nil {
		multilog.Debug("go-config.sources.yaml", "failed to unmarshal YAML file", map[string]any{
			"error": err,
			"path":  y.Path,
		})
		return nil, err
	}
	return data, err
}
