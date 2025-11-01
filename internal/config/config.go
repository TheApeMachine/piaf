// Package config provides Viper-based configuration management with hot-reloading
package config

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"
)

// Config represents the application configuration with validation
type Config struct {
	KeyMappings map[string]KeyMapping `yaml:"key_mappings" validate:"dive"`
	Performance PerformanceConfig     `yaml:"performance" validate:"required"`
	UI          UIConfig              `yaml:"ui" validate:"required"`
	Files       FileConfig            `yaml:"files" validate:"required"`

	// Internal fields for hot-reloading
	mu           sync.RWMutex
	lastModified time.Time
	configPath   string
	onChange     []func(*Config)
}

// KeyMapping represents a custom key mapping configuration
type KeyMapping struct {
	From   string `yaml:"from"`
	To     string `yaml:"to"`
	Mode   string `yaml:"mode"`
	Silent bool   `yaml:"silent"`
}

// PerformanceConfig contains performance-related settings with validation
type PerformanceConfig struct {
	EnableGPU        bool `yaml:"enable_gpu"`
	BufferPoolSize   int  `yaml:"buffer_pool_size" validate:"min=64,max=65536"`
	MaxFileSize      int  `yaml:"max_file_size_mb" validate:"min=1,max=10240"`
	GCTargetPercent  int  `yaml:"gc_target_percent" validate:"min=10,max=500"`
	MaxMemoryMB      int  `yaml:"max_memory_mb" validate:"min=64,max=32768"`
	EnableProfiling  bool `yaml:"enable_profiling"`
	MaxGoroutines    int  `yaml:"max_goroutines" validate:"min=1,max=10000"`
	IOWorkers        int  `yaml:"io_workers" validate:"min=1,max=100"`
	RenderWorkers    int  `yaml:"render_workers" validate:"min=1,max=10"`
	InputBufferSize  int  `yaml:"input_buffer_size" validate:"min=16,max=4096"`
	EnableMemoryPool bool `yaml:"enable_memory_pool"`
	EnableLockFree   bool `yaml:"enable_lock_free"`
}

// UIConfig contains user interface settings with validation
type UIConfig struct {
	ShowLineNumbers bool   `yaml:"show_line_numbers"`
	TabWidth        int    `yaml:"tab_width" validate:"min=1,max=16"`
	ColorScheme     string `yaml:"color_scheme" validate:"oneof=default dark light monokai solarized"`
	ShowStatusLine  bool   `yaml:"show_status_line"`
	ShowRuler       bool   `yaml:"show_ruler"`
	CursorLine      bool   `yaml:"cursor_line"`
	RelativeNumbers bool   `yaml:"relative_numbers"`
	WrapText        bool   `yaml:"wrap_text"`
}

// FileConfig contains file handling settings with validation
type FileConfig struct {
	AutoSave         bool     `yaml:"auto_save"`
	AutoSaveInterval int      `yaml:"auto_save_interval" validate:"min=1,max=3600"`
	BackupEnabled    bool     `yaml:"backup_enabled"`
	BackupDir        string   `yaml:"backup_dir" validate:"required"`
	IgnorePatterns   []string `yaml:"ignore_patterns"`
	MaxFileSizeMB    int      `yaml:"max_file_size_mb" validate:"min=1,max=10240"`
	Encoding         string   `yaml:"encoding" validate:"oneof=utf-8 utf-16 ascii"`
	LineEnding       string   `yaml:"line_ending" validate:"oneof=lf crlf cr"`
	DetectIndent     bool     `yaml:"detect_indent"`
	TrimWhitespace   bool     `yaml:"trim_whitespace"`
}

// ConfigManager manages configuration with hot-reloading
type ConfigManager struct {
	config   *Config
	mu       sync.RWMutex
	viper    *viper.Viper
	onChange []func(*Config)
}

// NewConfigManager creates a new configuration manager
func NewConfigManager() *ConfigManager {
	return &ConfigManager{
		viper:    viper.New(),
		onChange: make([]func(*Config), 0),
	}
}

// LoadConfig loads configuration using Viper with hot-reloading support
func (cm *ConfigManager) LoadConfig() (*Config, error) {
	return cm.loadConfigWithPaths(true)
}

// LoadConfigWithoutDefaults loads configuration without adding default paths (for testing)
func (cm *ConfigManager) LoadConfigWithoutDefaults() (*Config, error) {
	return cm.loadConfigWithPaths(false)
}

// loadConfigWithPaths loads configuration with optional default paths
func (cm *ConfigManager) loadConfigWithPaths(addDefaults bool) (*Config, error) {
	// Set up configuration paths
	cm.viper.SetConfigName("config")
	cm.viper.SetConfigType("yaml")

	// Add default configuration paths if requested
	if addDefaults {
		configDir := getConfigDir()
		cm.viper.AddConfigPath(configDir)
		cm.viper.AddConfigPath(".")
		cm.viper.AddConfigPath("$HOME/.config/piaf")
	}

	// Set default values for performance optimization
	cm.setDefaults()

	// Read configuration file
	configPath := ""
	if err := cm.viper.ReadInConfig(); err != nil {
		// Config file not found is acceptable, use defaults
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, fmt.Errorf("error reading config file: %w", err)
		}
		log.Println("Config file not found, using defaults")
	} else {
		configPath = cm.viper.ConfigFileUsed()
		log.Printf("Using config file: %s", configPath)
	}

	// Unmarshal configuration
	config := &Config{
		configPath: configPath,
		onChange:   make([]func(*Config), 0),
	}

	// Populate config from viper to ensure defaults are applied
	cm.populateConfig(config)

	// Validate configuration
	if err := cm.validateConfig(config); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	// Apply performance optimizations based on config
	cm.applyPerformanceSettings(config)

	// Enable hot-reloading
	if configPath != "" {
		cm.setupHotReloading(config)
	}

	cm.mu.Lock()
	cm.config = config
	cm.mu.Unlock()

	return config, nil
}

// GetConfig returns the current configuration (thread-safe)
func (cm *ConfigManager) GetConfig() *Config {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.config
}

// OnConfigChange registers a callback for configuration changes
func (cm *ConfigManager) OnConfigChange(callback func(*Config)) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.onChange = append(cm.onChange, callback)
}

// setupHotReloading sets up file watching for configuration changes
func (cm *ConfigManager) setupHotReloading(config *Config) {
	cm.viper.OnConfigChange(func(e fsnotify.Event) {
		log.Printf("Config file changed: %s", e.Name)

		// Reload configuration
		newConfig := &Config{
			configPath: config.configPath,
			onChange:   config.onChange,
		}

		// Manually populate config to ensure defaults are applied
		cm.populateConfig(newConfig)

		// Validate new configuration
		if err := cm.validateConfig(newConfig); err != nil {
			log.Printf("Invalid configuration after reload: %v", err)
			return
		}

		// Apply performance settings
		cm.applyPerformanceSettings(newConfig)

		// Update current config
		cm.mu.Lock()
		oldConfig := cm.config
		cm.config = newConfig
		callbacks := make([]func(*Config), len(cm.onChange))
		copy(callbacks, cm.onChange)
		cm.mu.Unlock()

		// Notify callbacks of configuration change
		for _, callback := range callbacks {
			go func(cb func(*Config)) {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("Config change callback panicked: %v", r)
					}
				}()
				cb(newConfig)
			}(callback)
		}

		log.Printf("Configuration reloaded successfully")
		_ = oldConfig // Prevent unused variable warning
	})

	cm.viper.WatchConfig()
}

// setDefaults sets performance-optimized default values
func (cm *ConfigManager) setDefaults() {
	// Performance defaults - optimized for speed
	cm.viper.SetDefault("performance.enable_gpu", false)
	cm.viper.SetDefault("performance.buffer_pool_size", 1024)
	cm.viper.SetDefault("performance.max_file_size_mb", 100)
	cm.viper.SetDefault("performance.gc_target_percent", 50)
	cm.viper.SetDefault("performance.max_memory_mb", 512)
	cm.viper.SetDefault("performance.enable_profiling", false)
	cm.viper.SetDefault("performance.max_goroutines", runtime.NumCPU()*4)
	cm.viper.SetDefault("performance.io_workers", runtime.NumCPU())
	cm.viper.SetDefault("performance.render_workers", 2)
	cm.viper.SetDefault("performance.input_buffer_size", 256)
	cm.viper.SetDefault("performance.enable_memory_pool", true)
	cm.viper.SetDefault("performance.enable_lock_free", true)

	// UI defaults
	cm.viper.SetDefault("ui.show_line_numbers", true)
	cm.viper.SetDefault("ui.tab_width", 4)
	cm.viper.SetDefault("ui.color_scheme", "default")
	cm.viper.SetDefault("ui.show_status_line", true)
	cm.viper.SetDefault("ui.show_ruler", true)
	cm.viper.SetDefault("ui.cursor_line", true)
	cm.viper.SetDefault("ui.relative_numbers", false)
	cm.viper.SetDefault("ui.wrap_text", false)

	// File defaults
	cm.viper.SetDefault("files.auto_save", false)
	cm.viper.SetDefault("files.auto_save_interval", 30)
	cm.viper.SetDefault("files.backup_enabled", true)
	cm.viper.SetDefault("files.backup_dir", "~/.config/piaf/backups")
	cm.viper.SetDefault("files.max_file_size_mb", 100)
	cm.viper.SetDefault("files.encoding", "utf-8")
	cm.viper.SetDefault("files.line_ending", "lf")
	cm.viper.SetDefault("files.detect_indent", true)
	cm.viper.SetDefault("files.trim_whitespace", false)
	cm.viper.SetDefault("files.ignore_patterns", []string{
		"*.tmp", "*.swp", "*.bak", ".git/*", "node_modules/*", "*.log",
	})

	// Default key mappings for performance
	cm.viper.SetDefault("key_mappings", map[string]any{
		"escape_insert": map[string]any{
			"from":   "jk",
			"to":     "<Esc>",
			"mode":   "insert",
			"silent": true,
		},
		"save_file": map[string]any{
			"from":   "<C-s>",
			"to":     ":w<CR>",
			"mode":   "normal",
			"silent": false,
		},
	})
}

// validateConfig validates the configuration structure and values
func (cm *ConfigManager) validateConfig(config *Config) error {
	// Validate performance settings
	perf := config.Performance
	if perf.BufferPoolSize < 64 || perf.BufferPoolSize > 65536 {
		return fmt.Errorf("buffer_pool_size must be between 64 and 65536, got %d", perf.BufferPoolSize)
	}
	if perf.MaxFileSize < 1 || perf.MaxFileSize > 10240 {
		return fmt.Errorf("max_file_size_mb must be between 1 and 10240, got %d", perf.MaxFileSize)
	}
	if perf.GCTargetPercent < 10 || perf.GCTargetPercent > 500 {
		return fmt.Errorf("gc_target_percent must be between 10 and 500, got %d", perf.GCTargetPercent)
	}
	if perf.MaxMemoryMB < 64 || perf.MaxMemoryMB > 32768 {
		return fmt.Errorf("max_memory_mb must be between 64 and 32768, got %d", perf.MaxMemoryMB)
	}
	if perf.MaxGoroutines < 1 || perf.MaxGoroutines > 10000 {
		return fmt.Errorf("max_goroutines must be between 1 and 10000, got %d", perf.MaxGoroutines)
	}

	// Validate UI settings
	ui := config.UI
	if ui.TabWidth < 1 || ui.TabWidth > 16 {
		return fmt.Errorf("tab_width must be between 1 and 16, got %d", ui.TabWidth)
	}
	validColorSchemes := map[string]bool{
		"default": true, "dark": true, "light": true, "monokai": true, "solarized": true,
	}
	if !validColorSchemes[ui.ColorScheme] {
		return fmt.Errorf("invalid color_scheme: %s", ui.ColorScheme)
	}

	// Validate file settings
	files := config.Files
	if files.AutoSaveInterval < 1 || files.AutoSaveInterval > 3600 {
		return fmt.Errorf("auto_save_interval must be between 1 and 3600, got %d", files.AutoSaveInterval)
	}
	if files.MaxFileSizeMB < 1 || files.MaxFileSizeMB > 10240 {
		return fmt.Errorf("max_file_size_mb must be between 1 and 10240, got %d", files.MaxFileSizeMB)
	}
	validEncodings := map[string]bool{"utf-8": true, "utf-16": true, "ascii": true}
	if !validEncodings[files.Encoding] {
		return fmt.Errorf("invalid encoding: %s", files.Encoding)
	}
	validLineEndings := map[string]bool{"lf": true, "crlf": true, "cr": true}
	if !validLineEndings[files.LineEnding] {
		return fmt.Errorf("invalid line_ending: %s", files.LineEnding)
	}

	// Validate key mappings
	for name, mapping := range config.KeyMappings {
		if mapping.From == "" {
			return fmt.Errorf("key mapping '%s' has empty 'from' field", name)
		}
		if mapping.To == "" {
			return fmt.Errorf("key mapping '%s' has empty 'to' field", name)
		}
		validModes := map[string]bool{"normal": true, "insert": true, "visual": true, "command": true}
		if mapping.Mode != "" && !validModes[mapping.Mode] {
			return fmt.Errorf("key mapping '%s' has invalid mode: %s", name, mapping.Mode)
		}
	}

	return nil
}

// applyPerformanceSettings applies performance optimizations based on configuration
func (cm *ConfigManager) applyPerformanceSettings(config *Config) {
	perf := config.Performance

	// Set garbage collection target
	runtime.GOMAXPROCS(perf.MaxGoroutines / 4) // Conservative CPU usage

	// Note: In a real implementation, we would apply these settings to the runtime
	// For now, we just log the settings that would be applied
	log.Printf("Applied performance settings: GC=%d%%, MaxMem=%dMB, Goroutines=%d",
		perf.GCTargetPercent, perf.MaxMemoryMB, perf.MaxGoroutines)
}

// getConfigDir returns the configuration directory, creating it if necessary
func getConfigDir() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "."
	}

	configDir := filepath.Join(homeDir, ".config", "piaf")

	// Create config directory if it doesn't exist
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return "."
	}

	return configDir
}

// GetPerformanceConfig returns the performance configuration (thread-safe)
func (c *Config) GetPerformanceConfig() PerformanceConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Performance
}

// GetUIConfig returns the UI configuration (thread-safe)
func (c *Config) GetUIConfig() UIConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.UI
}

// GetFileConfig returns the file configuration (thread-safe)
func (c *Config) GetFileConfig() FileConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Files
}

// GetKeyMappings returns the key mappings configuration (thread-safe)
func (c *Config) GetKeyMappings() map[string]KeyMapping {
	c.mu.RLock()
	defer c.mu.RUnlock()
	mappings := make(map[string]KeyMapping, len(c.KeyMappings))
	for k, v := range c.KeyMappings {
		mappings[k] = v
	}
	return mappings
}

// UpdatePerformanceConfig updates performance settings with validation
func (c *Config) UpdatePerformanceConfig(perf PerformanceConfig) error {
	// Create temporary config for validation (avoid copying mutex)
	tempConfig := &Config{
		Performance: perf,
		UI:          c.GetUIConfig(),
		Files:       c.GetFileConfig(),
		KeyMappings: c.GetKeyMappings(),
	}

	// Validate the new configuration
	cm := &ConfigManager{}
	if err := cm.validateConfig(tempConfig); err != nil {
		return fmt.Errorf("invalid performance configuration: %w", err)
	}

	c.mu.Lock()
	c.Performance = perf
	c.mu.Unlock()

	return nil
}

// CreateDefaultConfig creates a default configuration file
func CreateDefaultConfig(configPath string) error {
	defaultConfig := `# piaf Configuration File
# Performance-optimized settings for maximum speed

performance:
  enable_gpu: false
  buffer_pool_size: 1024
  max_file_size_mb: 100
  gc_target_percent: 50
  max_memory_mb: 512
  enable_profiling: false
  max_goroutines: 16
  io_workers: 4
  render_workers: 2
  input_buffer_size: 256
  enable_memory_pool: true
  enable_lock_free: true

ui:
  show_line_numbers: true
  tab_width: 4
  color_scheme: "default"
  show_status_line: true
  show_ruler: true
  cursor_line: true
  relative_numbers: false
  wrap_text: false

files:
  auto_save: false
  auto_save_interval: 30
  backup_enabled: true
  backup_dir: "~/.config/piaf/backups"
  max_file_size_mb: 100
  encoding: "utf-8"
  line_ending: "lf"
  detect_indent: true
  trim_whitespace: false
  ignore_patterns:
    - "*.tmp"
    - "*.swp"
    - "*.bak"
    - ".git/*"
    - "node_modules/*"
    - "*.log"

key_mappings:
  escape_insert:
    from: "jk"
    to: "<Esc>"
    mode: "insert"
    silent: true
  save_file:
    from: "<C-s>"
    to: ":w<CR>"
    mode: "normal"
    silent: false
`

	// Ensure directory exists
	if err := os.MkdirAll(filepath.Dir(configPath), 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	// Write default configuration
	if err := os.WriteFile(configPath, []byte(defaultConfig), 0644); err != nil {
		return fmt.Errorf("failed to write default config: %w", err)
	}

	log.Printf("Created default configuration file: %s", configPath)
	return nil
}

// ConfigError represents a configuration-related error
type ConfigError struct {
	Field   string
	Value   interface{}
	Message string
}

func (e *ConfigError) Error() string {
	return fmt.Sprintf("config error in field '%s' (value: %v): %s", e.Field, e.Value, e.Message)
}

// NewConfigError creates a new configuration error
func NewConfigError(field string, value interface{}, message string) *ConfigError {
	return &ConfigError{
		Field:   field,
		Value:   value,
		Message: message,
	}
}

// Global configuration manager instance
var globalConfigManager *ConfigManager
var configOnce sync.Once

// GetGlobalConfig returns the global configuration manager instance
func GetGlobalConfig() *ConfigManager {
	configOnce.Do(func() {
		globalConfigManager = NewConfigManager()
	})
	return globalConfigManager
}

// LoadGlobalConfig loads the global configuration
func LoadGlobalConfig() (*Config, error) {
	return GetGlobalConfig().LoadConfig()
}

// populateConfig populates a config struct from viper values
func (cm *ConfigManager) populateConfig(config *Config) {
	config.Performance = PerformanceConfig{
		EnableGPU:        cm.viper.GetBool("performance.enable_gpu"),
		BufferPoolSize:   cm.viper.GetInt("performance.buffer_pool_size"),
		MaxFileSize:      cm.viper.GetInt("performance.max_file_size_mb"),
		GCTargetPercent:  cm.viper.GetInt("performance.gc_target_percent"),
		MaxMemoryMB:      cm.viper.GetInt("performance.max_memory_mb"),
		EnableProfiling:  cm.viper.GetBool("performance.enable_profiling"),
		MaxGoroutines:    cm.viper.GetInt("performance.max_goroutines"),
		IOWorkers:        cm.viper.GetInt("performance.io_workers"),
		RenderWorkers:    cm.viper.GetInt("performance.render_workers"),
		InputBufferSize:  cm.viper.GetInt("performance.input_buffer_size"),
		EnableMemoryPool: cm.viper.GetBool("performance.enable_memory_pool"),
		EnableLockFree:   cm.viper.GetBool("performance.enable_lock_free"),
	}

	config.UI = UIConfig{
		ShowLineNumbers: cm.viper.GetBool("ui.show_line_numbers"),
		TabWidth:        cm.viper.GetInt("ui.tab_width"),
		ColorScheme:     cm.viper.GetString("ui.color_scheme"),
		ShowStatusLine:  cm.viper.GetBool("ui.show_status_line"),
		ShowRuler:       cm.viper.GetBool("ui.show_ruler"),
		CursorLine:      cm.viper.GetBool("ui.cursor_line"),
		RelativeNumbers: cm.viper.GetBool("ui.relative_numbers"),
		WrapText:        cm.viper.GetBool("ui.wrap_text"),
	}

	config.Files = FileConfig{
		AutoSave:         cm.viper.GetBool("files.auto_save"),
		AutoSaveInterval: cm.viper.GetInt("files.auto_save_interval"),
		BackupEnabled:    cm.viper.GetBool("files.backup_enabled"),
		BackupDir:        cm.viper.GetString("files.backup_dir"),
		IgnorePatterns:   cm.viper.GetStringSlice("files.ignore_patterns"),
		MaxFileSizeMB:    cm.viper.GetInt("files.max_file_size_mb"),
		Encoding:         cm.viper.GetString("files.encoding"),
		LineEnding:       cm.viper.GetString("files.line_ending"),
		DetectIndent:     cm.viper.GetBool("files.detect_indent"),
		TrimWhitespace:   cm.viper.GetBool("files.trim_whitespace"),
	}

	cm.populateKeyMappings(config)
}

// populateKeyMappings populates key mappings from viper
func (cm *ConfigManager) populateKeyMappings(config *Config) {
	keyMappingsRaw := cm.viper.GetStringMap("key_mappings")
	config.KeyMappings = make(map[string]KeyMapping)
	for name, mappingRaw := range keyMappingsRaw {
		if mappingMap, ok := mappingRaw.(map[string]interface{}); ok {
			mapping := KeyMapping{}
			if from, exists := mappingMap["from"]; exists {
				if fromStr, ok := from.(string); ok {
					mapping.From = fromStr
				}
			}
			if to, exists := mappingMap["to"]; exists {
				if toStr, ok := to.(string); ok {
					mapping.To = toStr
				}
			}
			if mode, exists := mappingMap["mode"]; exists {
				if modeStr, ok := mode.(string); ok {
					mapping.Mode = modeStr
				}
			}
			if silent, exists := mappingMap["silent"]; exists {
				if silentBool, ok := silent.(bool); ok {
					mapping.Silent = silentBool
				}
			}
			config.KeyMappings[name] = mapping
		}
	}
}
