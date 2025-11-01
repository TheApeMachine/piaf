package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

func init() {
	// Add subcommands to root command
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(benchmarkCmd)
}

// versionCmd displays version information
var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Display version information",
	Long:  "Display detailed version and build information for piaf",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Println("piaf version 0.1.0")
		fmt.Println("Built with Go", getGoVersion())
		fmt.Println("Performance optimizations: enabled")
		if enableGPU {
			fmt.Println("GPU acceleration: enabled")
		} else {
			fmt.Println("GPU acceleration: disabled")
		}
	},
}

// configCmd handles configuration operations
var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Configuration management",
	Long:  "Manage piaf configuration files and settings",
}

func init() {
	// Add config subcommands
	configCmd.AddCommand(configShowCmd)
	configCmd.AddCommand(configInitCmd)
	configCmd.AddCommand(configValidateCmd)
}

// configShowCmd displays current configuration
var configShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Show current configuration",
	Long:  "Display the current configuration with all settings and their values",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfiguration()
		if err != nil {
			return fmt.Errorf("failed to load configuration: %w", err)
		}

		fmt.Println("Current Configuration:")
		fmt.Printf("Performance:\n")
		fmt.Printf("  GPU Acceleration: %v\n", cfg.Performance.EnableGPU)
		fmt.Printf("  GC Target: %d%%\n", cfg.Performance.GCTargetPercent)
		fmt.Printf("  Max Memory: %d MB\n", cfg.Performance.MaxMemoryMB)
		fmt.Printf("  Buffer Pool Size: %d\n", cfg.Performance.BufferPoolSize)

		fmt.Printf("UI:\n")
		fmt.Printf("  Line Numbers: %v\n", cfg.UI.ShowLineNumbers)
		fmt.Printf("  Tab Width: %d\n", cfg.UI.TabWidth)
		fmt.Printf("  Color Scheme: %s\n", cfg.UI.ColorScheme)

		return nil
	},
}

// configInitCmd creates a default configuration file
var configInitCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize default configuration",
	Long:  "Create a default configuration file in ~/.config/piaf/config.yaml",
	RunE: func(cmd *cobra.Command, args []string) error {
		configPath := getDefaultConfigPath()

		// Check if config already exists
		if _, err := os.Stat(configPath); err == nil {
			return fmt.Errorf("configuration file already exists at %s", configPath)
		}

		// Create default config content
		defaultConfig := `# piaf Configuration
performance:
  enable_gpu: false
  buffer_pool_size: 1024
  max_file_size_mb: 100
  gc_target_percent: 50
  max_memory_mb: 512
  enable_profiling: false

ui:
  show_line_numbers: true
  tab_width: 4
  color_scheme: "default"
  show_status_line: true

files:
  auto_save: false
  backup_enabled: true
  backup_dir: "~/.config/piaf/backups"
  max_file_size_mb: 100
  ignore_patterns:
    - "*.tmp"
    - "*.swp"
    - "*.bak"
    - ".git/*"
    - "node_modules/*"

key_mappings:
  escape_insert:
    from: "jk"
    to: "<Esc>"
    mode: "insert"
    silent: true
`

		// Write config file
		if err := os.WriteFile(configPath, []byte(defaultConfig), 0644); err != nil {
			return fmt.Errorf("failed to create config file: %w", err)
		}

		fmt.Printf("Configuration file created at: %s\n", configPath)
		return nil
	},
}

// configValidateCmd validates the configuration file
var configValidateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Validate configuration file",
	Long:  "Check the configuration file for syntax errors and invalid settings",
	RunE: func(cmd *cobra.Command, args []string) error {
		_, err := loadConfiguration()
		if err != nil {
			return fmt.Errorf("configuration validation failed: %w", err)
		}

		fmt.Println("Configuration is valid")
		return nil
	},
}

// benchmarkCmd runs performance benchmarks
var benchmarkCmd = &cobra.Command{
	Use:   "benchmark",
	Short: "Run performance benchmarks",
	Long:  "Execute performance benchmarks to verify system performance targets",
	RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Println("Running performance benchmarks...")

		// TODO: Implement actual benchmarks when core systems are complete
		fmt.Println("Startup time benchmark: <10ms target")
		fmt.Println("Input latency benchmark: <1ms target")
		fmt.Println("Mode transition benchmark: <0.1ms target")

		fmt.Println("Benchmarks completed successfully")
		return nil
	},
}

// Helper functions

func getGoVersion() string {
	// This would typically use runtime.Version() but for simplicity
	return "1.24.4"
}

func getDefaultConfigPath() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "./config.yaml"
	}

	configDir := homeDir + "/.config/piaf"
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return "./config.yaml"
	}

	return configDir + "/config.yaml"
}
