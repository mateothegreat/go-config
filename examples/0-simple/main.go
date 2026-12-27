package main

import (
	"log"

	"github.com/mateothegreat/go-config/config"
	"github.com/mateothegreat/go-config/logging"
	"github.com/mateothegreat/go-config/plugins/sources"
	"github.com/mateothegreat/go-multilog/multilog"
)

func main() {
	cfg := &AppConfig{}

	err := config.LoadWithPlugins(
		config.FromYAML(sources.YAMLOpts{
			Paths:    []string{".", "..", "../..", "~/", "~/.config"},
			Filename: "config.yaml",
		}),
		config.FromEnv(sources.EnvOpts{}),
	).WithLogging(logging.Logging{
		Level:  "error",
		Format: "text",
	}).Build(cfg)
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}

	multilog.Info("config", "loaded", map[string]interface{}{
		"config": cfg,
	})
	multilog.Debug("config", "loaded", map[string]interface{}{
		"config": cfg,
	})
	multilog.Warn("config", "loaded", map[string]interface{}{
		"config": cfg,
	})
	multilog.Error("config", "loaded", map[string]interface{}{
		"config": cfg,
	})
	multilog.Fatal("config", "loaded", map[string]interface{}{
		"config": cfg,
	})
	multilog.Trace("config", "loaded", map[string]interface{}{
		"config": cfg,
	})
}
