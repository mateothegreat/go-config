// Package config provides core configuration loading and validation for the go-config library.
// It orchestrates multiple configuration sources (files, environment variables, etc.),
// merges their data, hydrates target structs, and validates results with pluggable validators.
//
// The ConfigLoader uses a fluent builder pattern to chain configuration options:
//
//	loader := NewConfigLoader(&MyConfig{}).
//	    Use(YAMLPlugin()).
//	    Use(EnvPlugin()).
//	    SetValidator(myValidator).
//	    Load(ctx)
//
// Configuration sources are processed in order; later sources override earlier ones.
// Hydration converts flat key-value maps into nested struct fields.
// Validation occurs after hydration and reports all errors together.
package config

import (
	"context"
	"fmt"
	"sync"

	"github.com/mateothegreat/go-config/errors"
	"github.com/mateothegreat/go-config/plugins"
	"github.com/mateothegreat/go-validation"
)

// ConfigLoader orchestrates loading configuration from multiple sources, merging values,
// hydrating a target struct, and validating the result. It is thread-safe and uses
// a fluent builder pattern for chaining operations.
//
// The loader maintains a merged map of configuration data, a list of sources to load from,
// and a validator to check the final result. All operations are protected by an RWMutex.
type ConfigLoader struct {
	mu               sync.RWMutex
	target           any
	config           LoaderConfig
	sourceManager    SourceManager
	hydrator         Hydrator
	validator        *validation.Validator
	defaultValidator validation.Validator
	loadError        *errors.ConfigLoadError
	merged           map[string]any
}

// NewConfigLoader creates a new loader for the given target struct using default configuration.
// The target must be a pointer to a struct; the loader will hydrate and validate it.
// Returns a Loader interface for fluent configuration chaining.
//
// Example:
//
//	var cfg MyConfig
//	loader := NewConfigLoader(&cfg)
func NewConfigLoader(target any) Loader {
	config := DefaultLoaderConfig()
	return &ConfigLoader{
		target:           target,
		config:           config,
		sourceManager:    NewSourceManager(),
		hydrator:         NewHydrator(config.HydrationStrategy),
		defaultValidator: *validation.New(),
		loadError:        errors.NewConfigLoadError(),
		merged:           make(map[string]any),
	}
}

// NewConfigLoaderWithConfig creates a new loader with custom configuration options.
// Use this when you need non-default hydration strategies, error handling, or field validation settings.
//
// Parameters:
//   - target: Pointer to the struct to hydrate and validate
//   - config: LoaderConfig with custom options (hydration strategy, failure modes, etc.)
//
// Example:
//
//	cfg := DefaultLoaderConfig()
//	cfg.FailOnSourceError = false // Don't fail if a source is unreachable
//	loader := NewConfigLoaderWithConfig(&myConfig, cfg)
func NewConfigLoaderWithConfig(target any, config LoaderConfig) Loader {
	return &ConfigLoader{
		target:           target,
		config:           config,
		sourceManager:    NewSourceManager(),
		hydrator:         NewHydrator(config.HydrationStrategy),
		defaultValidator: *validation.New(),
		loadError:        errors.NewConfigLoadError(),
		merged:           make(map[string]any),
	}
}

// Use adds a configuration source plugin to the loader's source list.
// Sources are processed in order during Load(); later sources override earlier ones.
// Can be called multiple times to chain sources:
//
//	loader.Use(YAMLPlugin()).Use(EnvPlugin()).Use(DefaultsPlugin())
//
// Returns the receiver to enable method chaining.
func (cl *ConfigLoader) Use(plugin plugins.Plugin) Loader {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	cl.sourceManager.AddSource(plugin)
	return cl
}

// SetDefaults sets default values that are applied only if no source provided a value.
// Defaults are merged into the loader state before load sources are processed.
// Only fields that do not conflict with loaded values are kept.
//
// Parameters:
//   - defaults: Struct or map containing default values
//
// Returns the receiver to enable method chaining.
func (cl *ConfigLoader) SetDefaults(defaults any) Loader {
	cl.mu.Lock()
	defer cl.mu.Unlock()

	// Convert defaults to map and merge
	if defaults != nil {
		defaultMap := make(map[string]any)
		if err := cl.hydrator.Hydrate(defaultMap, defaults); err == nil {
			// Reverse hydration - convert struct to map
			if defaultData, err := structToMap(defaults); err == nil {
				for k, v := range defaultData {
					if _, exists := cl.merged[k]; !exists {
						cl.merged[k] = v
					}
				}
			}
		}
	}
	return cl
}

// SetValidator sets a custom validator to use during Load().
// If not set, a default validator is created automatically.
// The validator is called after hydration to check the final struct against validation rules.
//
// Parameters:
//   - validator: Validator instance to use (passed by value, internal copy made)
//
// Returns the receiver to enable method chaining.
func (cl *ConfigLoader) SetValidator(validator validation.Validator) Loader {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	cl.validator = &validator
	return cl
}

// Load processes all configuration sources in order, merges their data, hydrates the target struct,
// and validates the result. Errors from individual steps are collected in a ConfigLoadError.
//
// Processing steps:
//  1. Load all sources in order (later sources override earlier ones)
//  2. Filter keys against valid struct fields (or allow all if AllowUnknownFields is true)
//  3. Hydrate the target struct from merged data
//  4. Validate the hydrated struct
//
// If a source fails and FailOnSourceError is true, loading stops immediately.
// If hydration fails and FailOnValidationError is true, loading stops immediately.
// If validation fails and FailOnValidationError is true, an error is returned.
// Otherwise all errors are accumulated and returned as a ConfigLoadError.
//
// Returns nil only if no errors occurred. Returns ConfigLoadError (which wraps multiple error types)
// containing source, hydration, and validation errors.
//
// Example:
//
//	err := loader.Load(ctx)
//	if err != nil {
//	    if validationErr, ok := err.(*errors.ConfigLoadError); ok {
//	        log.Printf("Validation errors: %v", validationErr.Errors())
//	    }
//	}
func (cl *ConfigLoader) Load(ctx context.Context) error {
	cl.mu.Lock()
	defer cl.mu.Unlock()

	// Reset error tracker
	cl.loadError = errors.NewConfigLoadError()

	// Load from all sources
	sourceData, sourceErrors := cl.sourceManager.LoadAll(ctx)
	if sourceErrors != nil && sourceErrors.HasErrors() {
		// Add source errors
		for source, err := range sourceErrors.GetSourceErrors() {
			cl.loadError.AddSourceError(source, err)
		}

		if cl.config.FailOnSourceError {
			return cl.loadError
		}
	}

	// Merge source data
	validKeys := cl.hydrator.GetValidKeys(cl.target)
	for k, v := range sourceData {
		if validKeys[k] || cl.config.AllowUnknownFields {
			cl.merged[k] = v
		}
	}

	// Hydrate target struct
	if err := cl.hydrator.Hydrate(cl.merged, cl.target); err != nil {
		cl.loadError.AddHydrationError(err.Error())
		if cl.config.FailOnValidationError {
			return cl.loadError
		}
	}

	// Validate
	validator := cl.getValidator()
	if err := validator.Struct(cl.target); err != nil {
		// Add validation errors
		if validationErrs, ok := errors.AsValidationErrors(err); ok {
			for _, validationErr := range validationErrs {
				cl.loadError.AddHydrationError(validationErr.Error())
			}
		} else {
			// Handle other validation error types
			cl.loadError.AddHydrationError(err.Error())
		}

		if cl.config.FailOnValidationError {
			return cl.loadError
		}
	}

	// Return error only if we actually have errors
	if cl.loadError.HasErrors() {
		return cl.loadError
	}

	return nil
}

// Sources returns a copy of the names of all registered configuration sources.
// Useful for debugging to see which sources are active.
//
// Example:
//
//	names := loader.Sources()
//	log.Printf("Active sources: %v", names)
func (cl *ConfigLoader) Sources() []string {
	cl.mu.RLock()
	defer cl.mu.RUnlock()
	return cl.sourceManager.GetSourceNames()
}

// Inspect returns a copy of the merged configuration data after all sources have been loaded.
// This is the intermediate map representation before hydration into the target struct.
// Useful for debugging to see what data was collected before struct population.
// Modifications to the returned map do not affect the loader's internal state.
//
// Example:
//
//	data := loader.Inspect()
//	log.Printf("Merged config data: %+v", data)
func (cl *ConfigLoader) Inspect() map[string]any {
	cl.mu.RLock()
	defer cl.mu.RUnlock()
	// Return a copy to prevent external modification
	result := make(map[string]any)
	for k, v := range cl.merged {
		result[k] = v
	}
	return result
}

// Errors returns the current load error if any errors occurred during the most recent Load() call.
// Returns nil if Load() succeeded or has not been called yet.
// The returned error is a ConfigLoadError which may contain source, hydration, and validation errors.
//
// Example:
//
//	loader.Load(ctx)
//	if err := loader.Errors(); err != nil {
//	    log.Printf("Load errors: %v", err)
//	}
func (cl *ConfigLoader) Errors() error {
	cl.mu.RLock()
	defer cl.mu.RUnlock()
	if cl.loadError != nil && cl.loadError.HasErrors() {
		return cl.loadError
	}
	return nil
}

// getValidator returns the validator to use for the current load operation.
// If a custom validator was set via SetValidator(), it is returned.
// Otherwise a new default validator is created with standard configuration.
func (cl *ConfigLoader) getValidator() *validation.Validator {
	if cl.validator != nil {
		return cl.validator
	}

	// // Auto-detect validation strategy based on the target struct
	// detector := validation.NewValidationDetector()

	// info := detector.GetValidationInfo(cl.target)

	// // If generated validation is available, prioritize it
	// if info.HasGeneratedCode {
	// 	return &GeneratedValidatorAdapter{target: cl.target}
	// }

	// // Configure unified validator with detected strategy
	config := validation.DefaultValidatorConfig()
	return validation.NewWithConfig(config)
}

// GeneratedValidatorAdapter is reserved for future use to adapt code-generated validation
// to the Validator interface. Currently unused but kept for extensibility.
type GeneratedValidatorAdapter struct {
	target any
}

// sourceManager manages the lifecycle and execution of configuration source plugins.
// It is thread-safe and maintains plugins in registration order.
// Sources are processed sequentially during LoadAll(), with later sources overriding earlier ones.
type sourceManager struct {
	mu      sync.RWMutex
	sources []plugins.Plugin
}

// NewSourceManager creates a new empty source manager ready to accept plugins.
// Returns a SourceManager interface implementation.
func NewSourceManager() SourceManager {
	return &sourceManager{
		sources: make([]plugins.Plugin, 0),
	}
}

// AddSource appends a new plugin to the source list.
// Plugins are processed in the order they were added during LoadAll().
func (sm *sourceManager) AddSource(source plugins.Plugin) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.sources = append(sm.sources, source)
}

// LoadAll executes all registered sources in order and merges their data.
// Later sources override earlier ones for duplicate keys.
// All source load errors are accumulated and returned together.
// A nil plugin is treated as an error but does not stop processing.
//
// Returns the merged map and a MultiError containing all source load errors (if any).
// If no errors occurred, the MultiError will be non-nil but report HasErrors() == false.
func (sm *sourceManager) LoadAll(ctx context.Context) (map[string]any, *errors.MultiError) {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	merged := make(map[string]any)
	multiErr := errors.NewMultiError()

	for _, source := range sm.sources {
		if source == nil {
			multiErr.Add("unknown", fmt.Errorf("nil configuration source"))
			continue
		}

		data, err := source.Load(ctx)
		if err != nil {
			multiErr.Add(source.Name(), err)
			continue
		}

		// Merge data (later sources override earlier ones)
		for k, v := range data {
			merged[k] = v
		}
	}

	if multiErr.HasErrors() {
		return merged, multiErr
	}
	return merged, nil
}

// GetSources returns a copy of all registered plugins.
// Modifications to the returned slice do not affect the manager's internal state.
func (sm *sourceManager) GetSources() []plugins.Plugin {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	// Return a copy
	result := make([]plugins.Plugin, len(sm.sources))
	copy(result, sm.sources)
	return result
}

// GetSourceNames returns the names of all registered plugins.
// Nil plugins are skipped (do not contribute a name to the result).
func (sm *sourceManager) GetSourceNames() []string {
	sm.mu.RLock()
	defer sm.mu.RUnlock()

	names := make([]string, 0, len(sm.sources))
	for _, source := range sm.sources {
		if source != nil {
			names = append(names, source.Name())
		}
	}
	return names
}
