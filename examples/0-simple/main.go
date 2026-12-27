package main

import (
	"log"

	"github.com/mateothegreat/go-config/config"
	"github.com/mateothegreat/go-config/plugins/sources"
)

func main() {
	cfg := &AppConfig{}

	err := config.LoadWithPlugins(
		config.FromYAML(sources.YAMLOpts{
			Paths:    []string{".", "..", "../..", "~/", "~/.config"},
			Filename: "config.yaml",
		}),
		config.FromEnv(sources.EnvOpts{}),
	).Build(cfg)
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}
}
