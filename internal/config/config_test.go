package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigManager_LoadConfig(t *testing.T) {
	// Create temporary config directory
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "config.yaml")

	// Create test configuration
	testConfig := `performance:
  buffer_pool_size: 512
  max_file_size_mb: 50
  gc_target_percent: 75
  max_memory_mb: 256
  max_goroutines: 8
  io_workers: 4
  render_workers: 2
  input_buffer_size: 256
  enable_memory_pool: true
  enable_lock_free: true

ui:
  tab_width: 2
  color_scheme: "dark"
  show_line_numbers: false
  show_status_line: true
  show_ruler: true
  cursor_line: true
  relative_numbers: false
  wrap_text: false

files:
  auto_save: true
  auto_save_interval: 60
  backup_enabled: true
  backup_dir: "~/.config/piaf/backups"
  max_file_size_mb: 50
  encoding: "utf-8"
  line_ending: "lf"
  detect_indent: true
  trim_whitespace: false
  ignore_patterns:
    - "*.tmp"
    - "*.swp"

key_mappings:
  test_mapping:
    from: "jj"
    to: "<Esc>"
    mode: "insert"
    silent: true
`

	if err := os.WriteFile(configPath, []byte(testConfig), 0644); err != nil {
		t.Fatalf("Failed to write test config: %v", err)
	}

	// Set up config manager
	cm := NewConfigManager()
	cm.viper.SetConfigName("config")
	cm.viper.SetConfigType("yaml")
	cm.viper.AddConfigPath(tempDir)

	// Load configuration
	config, err := cm.LoadConfig()
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	// Verify performance settings
	perf := config.GetPerformanceConfig()
	if perf.BufferPoolSize != 512 {
		t.Errorf("Expected BufferPoolSize 512, got %d", perf.BufferPoolSize)
	}
	if perf.MaxFileSize != 50 {
		t.Errorf("Expected MaxFileSize 50, got %d", perf.MaxFileSize)
	}
	if perf.GCTargetPercent != 75 {
		t.Errorf("Expected GCTargetPercent 75, got %d", perf.GCTargetPercent)
	}

	// Verify UI settings
	ui := config.GetUIConfig()
	if ui.TabWidth != 2 {
		t.Errorf("Expected TabWidth 2, got %d", ui.TabWidth)
	}
	if ui.ColorScheme != "dark" {
		t.Errorf("Expected ColorScheme 'dark', got '%s'", ui.ColorScheme)
	}
	if ui.ShowLineNumbers != false {
		t.Errorf("Expected ShowLineNumbers false, got %v", ui.ShowLineNumbers)
	}

	// Verify file settings
	files := config.GetFileConfig()
	if files.AutoSave != true {
		t.Errorf("Expected AutoSave true, got %v", files.AutoSave)
	}
	if files.AutoSaveInterval != 60 {
		t.Errorf("Expected AutoSaveInterval 60, got %d", files.AutoSaveInterval)
	}

	// Verify key mappings
	mappings := config.GetKeyMappings()
	if len(mappings) == 0 {
		t.Error("Expected key mappings, got none")
	}
	if mapping, exists := mappings["test_mapping"]; exists {
		if mapping.From != "jj" {
			t.Errorf("Expected mapping from 'jj', got '%s'", mapping.From)
		}
		if mapping.To != "<Esc>" {
			t.Errorf("Expected mapping to '<Esc>', got '%s'", mapping.To)
		}
		if mapping.Mode != "insert" {
			t.Errorf("Expected mapping mode 'insert', got '%s'", mapping.Mode)
		}
	} else {
		t.Error("Expected test_mapping to exist")
	}
}

func TestConfigValidation(t *testing.T) {
	cm := NewConfigManager()

	tests := []struct {
		name        string
		config      *Config
		expectError bool
	}{
		{
			name: "valid config",
			config: &Config{
				Performance: PerformanceConfig{
					BufferPoolSize:  1024,
					MaxFileSize:     100,
					GCTargetPercent: 50,
					MaxMemoryMB:     512,
					MaxGoroutines:   16,
				},
				UI: UIConfig{
					TabWidth:    4,
					ColorScheme: "default",
				},
				Files: FileConfig{
					AutoSaveInterval: 30,
					MaxFileSizeMB:    100,
					Encoding:         "utf-8",
					LineEnding:       "lf",
				},
				KeyMappings: map[string]KeyMapping{
					"test": {From: "a", To: "b", Mode: "normal"},
				},
			},
			expectError: false,
		},
		{
			name: "invalid buffer pool size",
			config: &Config{
				Performance: PerformanceConfig{
					BufferPoolSize:  32, // Too small
					MaxFileSize:     100,
					GCTargetPercent: 50,
					MaxMemoryMB:     512,
					MaxGoroutines:   16,
				},
				UI: UIConfig{
					TabWidth:    4,
					ColorScheme: "default",
				},
				Files: FileConfig{
					AutoSaveInterval: 30,
					MaxFileSizeMB:    100,
					Encoding:         "utf-8",
					LineEnding:       "lf",
				},
			},
			expectError: true,
		},
		{
			name: "invalid color scheme",
			config: &Config{
				Performance: PerformanceConfig{
					BufferPoolSize:  1024,
					MaxFileSize:     100,
					GCTargetPercent: 50,
					MaxMemoryMB:     512,
					MaxGoroutines:   16,
				},
				UI: UIConfig{
					TabWidth:    4,
					ColorScheme: "invalid", // Invalid scheme
				},
				Files: FileConfig{
					AutoSaveInterval: 30,
					MaxFileSizeMB:    100,
					Encoding:         "utf-8",
					LineEnding:       "lf",
				},
			},
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := cm.validateConfig(tt.config)
			if tt.expectError && err == nil {
				t.Error("Expected validation error, got none")
			}
			if !tt.expectError && err != nil {
				t.Errorf("Unexpected validation error: %v", err)
			}
		})
	}
}

func TestLoadDefaultsOnly(t *testing.T) {
	// Test loading configuration with defaults only (no config file)
	tempDir := t.TempDir()

	cm := NewConfigManager()
	cm.viper.SetConfigName("nonexistent") // Use a name that won't exist
	cm.viper.SetConfigType("yaml")
	cm.viper.AddConfigPath(tempDir) // Empty directory, no config file

	config, err := cm.LoadConfigWithoutDefaults()
	if err != nil {
		t.Fatalf("Failed to load config with defaults: %v", err)
	}

	// Verify defaults are applied
	perf := config.GetPerformanceConfig()
	if perf.BufferPoolSize <= 0 {
		t.Errorf("Default buffer pool size should be positive, got %d", perf.BufferPoolSize)
	}
	if perf.MaxFileSize <= 0 {
		t.Errorf("Default max file size should be positive, got %d", perf.MaxFileSize)
	}
}

func TestCreateDefaultConfig(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "config.yaml")

	err := CreateDefaultConfig(configPath)
	if err != nil {
		t.Fatalf("Failed to create default config: %v", err)
	}

	// Verify file was created
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		t.Error("Default config file was not created")
	}

	// Verify we can load the default config
	cm := NewConfigManager()
	cm.viper.SetConfigName("config")
	cm.viper.SetConfigType("yaml")
	cm.viper.AddConfigPath(tempDir)

	config, err := cm.LoadConfig()
	if err != nil {
		t.Fatalf("Failed to load default config: %v", err)
	}

	// Basic validation that defaults are reasonable
	perf := config.GetPerformanceConfig()
	if perf.BufferPoolSize <= 0 {
		t.Error("Default buffer pool size should be positive")
	}
	if perf.MaxFileSize <= 0 {
		t.Error("Default max file size should be positive")
	}
}

func TestConfigHotReloading(t *testing.T) {
	// This test is more complex and would require file system watching
	// For now, we'll test the callback registration mechanism

	cm := NewConfigManager()

	callbackCalled := false
	cm.OnConfigChange(func(config *Config) {
		callbackCalled = true
	})

	// Verify callback was registered
	if len(cm.onChange) != 1 {
		t.Error("Expected one callback to be registered")
	}

	// Use the variable to prevent "declared and not used" error
	_ = callbackCalled
}

func BenchmarkConfigLoad(b *testing.B) {
	tempDir := b.TempDir()
	configPath := filepath.Join(tempDir, "config.yaml")

	// Create a test config file
	if err := CreateDefaultConfig(configPath); err != nil {
		b.Fatalf("Failed to create test config: %v", err)
	}

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		cm := NewConfigManager()
		cm.viper.AddConfigPath(tempDir)

		_, err := cm.LoadConfig()
		if err != nil {
			b.Fatalf("Failed to load config: %v", err)
		}
	}
}

func BenchmarkConfigAccess(b *testing.B) {
	cm := NewConfigManager()
	cm.setDefaults()

	config := &Config{
		Performance: PerformanceConfig{
			BufferPoolSize:  1024,
			MaxFileSize:     100,
			GCTargetPercent: 50,
		},
		UI: UIConfig{
			TabWidth:    4,
			ColorScheme: "default",
		},
	}

	cm.config = config

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_ = cm.GetConfig().GetPerformanceConfig()
		_ = cm.GetConfig().GetUIConfig()
	}
}
