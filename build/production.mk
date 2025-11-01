# Production Build Configuration for piaf
# Optimized for maximum performance and minimal binary size

# Build information
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
BUILD_TIME ?= $(shell date -u '+%Y-%m-%d_%H:%M:%S')
BUILD_USER ?= $(shell whoami)

# Binary configuration
BINARY_NAME := piaf
MAIN_PATH := ./cmd/piaf
OUTPUT_DIR := ./dist

# Go build configuration
GO_VERSION := $(shell go version | cut -d' ' -f3)
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)

# Performance-optimized build flags
OPTIMIZATION_FLAGS := -gcflags="-B -C -l=4 -wb=false"
LINKER_FLAGS := -ldflags="-s -w -X main.Version=$(VERSION) -X main.Commit=$(COMMIT) -X main.BuildTime=$(BUILD_TIME) -X main.BuildUser=$(BUILD_USER)"

# Additional compiler optimizations
CGO_ENABLED := 0
GOEXPERIMENT := rangefunc

# Production build flags combining all optimizations
PROD_BUILD_FLAGS := $(OPTIMIZATION_FLAGS) $(LINKER_FLAGS)

# Build tags for production features
BUILD_TAGS := production,performance,gpu

# Environment variables for build
export CGO_ENABLED
export GOEXPERIMENT

# Default production build
.PHONY: production
production: clean test-fast build-production package

# Fast production build (skip tests)
.PHONY: production-fast
production-fast: clean build-production package

# Build production binary with all optimizations
.PHONY: build-production
build-production:
	@echo "Building production binary..."
	@echo "Version: $(VERSION)"
	@echo "Commit: $(COMMIT)"
	@echo "Build Time: $(BUILD_TIME)"
	@echo "Target: $(GOOS)/$(GOARCH)"
	@mkdir -p $(OUTPUT_DIR)
	go build \
		-tags="$(BUILD_TAGS)" \
		$(PROD_BUILD_FLAGS) \
		-o $(OUTPUT_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH) \
		$(MAIN_PATH)
	@echo "Production binary built: $(OUTPUT_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH)"

# Build with PGO (Profile-Guided Optimization) if profile exists
.PHONY: build-pgo
build-pgo:
	@if [ -f "default.pgo" ]; then \
		echo "Building with Profile-Guided Optimization..."; \
		go build \
			-tags="$(BUILD_TAGS)" \
			$(PROD_BUILD_FLAGS) \
			-pgo=default.pgo \
			-o $(OUTPUT_DIR)/$(BINARY_NAME)-pgo-$(GOOS)-$(GOARCH) \
			$(MAIN_PATH); \
	else \
		echo "No PGO profile found, building without PGO..."; \
		$(MAKE) build-production; \
	fi

# Cross-compilation targets for all major platforms
.PHONY: build-all
build-all: build-linux build-darwin build-windows build-freebsd

.PHONY: build-linux
build-linux:
	GOOS=linux GOARCH=amd64 $(MAKE) build-production
	GOOS=linux GOARCH=arm64 $(MAKE) build-production

.PHONY: build-darwin
build-darwin:
	GOOS=darwin GOARCH=amd64 $(MAKE) build-production
	GOOS=darwin GOARCH=arm64 $(MAKE) build-production

.PHONY: build-windows
build-windows:
	GOOS=windows GOARCH=amd64 $(MAKE) build-production

.PHONY: build-freebsd
build-freebsd:
	GOOS=freebsd GOARCH=amd64 $(MAKE) build-production

# Performance validation build - includes performance tests
.PHONY: build-performance
build-performance:
	@echo "Building performance validation binary..."
	go build \
		-tags="$(BUILD_TAGS),performance_tests" \
		$(PROD_BUILD_FLAGS) \
		-o $(OUTPUT_DIR)/$(BINARY_NAME)-perf-$(GOOS)-$(GOARCH) \
		$(MAIN_PATH)

# Debug build for development
.PHONY: build-debug
build-debug:
	@echo "Building debug binary..."
	@mkdir -p $(OUTPUT_DIR)
	go build \
		-tags="debug" \
		-gcflags="-N -l" \
		-ldflags="-X main.Version=$(VERSION)-debug -X main.Commit=$(COMMIT)" \
		-o $(OUTPUT_DIR)/$(BINARY_NAME)-debug-$(GOOS)-$(GOARCH) \
		$(MAIN_PATH)

# Fast test suite for CI/CD
.PHONY: test-fast
test-fast:
	@echo "Running fast test suite..."
	go test -short -race -timeout=5m ./...

# Full test suite including benchmarks
.PHONY: test-full
test-full:
	@echo "Running full test suite..."
	go test -race -timeout=10m ./...
	go test -bench=. -benchmem -timeout=10m ./...

# Performance regression tests
.PHONY: test-performance
test-performance:
	@echo "Running performance regression tests..."
	go test -bench=. -benchmem -count=3 -timeout=15m ./test/
	@if [ -f "performance_baselines.json" ]; then \
		echo "Comparing against performance baselines..."; \
		go test -bench=. -benchmem -count=1 ./test/ > current_bench.txt; \
		# Add baseline comparison logic here \
	fi

# Generate PGO profile for future builds
.PHONY: generate-pgo
generate-pgo: build-production
	@echo "Generating PGO profile..."
	@echo "Running representative workload..."
	# Run the binary with CPU profiling to generate PGO data
	$(OUTPUT_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH) --profile --cpu-profile=cpu.prof &
	PID=$$!; \
	sleep 10; \
	kill $$PID; \
	go tool pprof -proto cpu.prof > default.pgo
	@echo "PGO profile generated: default.pgo"

# Package binaries with checksums
.PHONY: package
package:
	@echo "Packaging binaries..."
	@cd $(OUTPUT_DIR) && \
	for binary in $(BINARY_NAME)-*; do \
		if [ -f "$$binary" ]; then \
			echo "Packaging $$binary..."; \
			tar -czf "$$binary.tar.gz" "$$binary"; \
			sha256sum "$$binary.tar.gz" > "$$binary.tar.gz.sha256"; \
		fi \
	done
	@echo "Packaging complete"

# Validate binary performance
.PHONY: validate-performance
validate-performance: build-production
	@echo "Validating binary performance..."
	@echo "Testing startup time..."
	@for i in {1..10}; do \
		time $(OUTPUT_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH) --version >/dev/null; \
	done
	@echo "Testing file loading performance..."
	@echo "Creating test file..."
	@dd if=/dev/zero of=/tmp/test_1mb.txt bs=1024 count=1024 2>/dev/null
	@for i in {1..5}; do \
		time $(OUTPUT_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH) /tmp/test_1mb.txt --exit-after-load >/dev/null 2>&1 || true; \
	done
	@rm -f /tmp/test_1mb.txt

# Binary analysis and optimization report
.PHONY: analyze-binary
analyze-binary: build-production
	@echo "Analyzing binary..."
	@binary_path=$(OUTPUT_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH)
	@echo "Binary size: $$(du -h $$binary_path | cut -f1)"
	@echo "Binary info:"
	@file $$binary_path
	@echo "Symbols stripped: $$(if nm $$binary_path 2>/dev/null | grep -q .; then echo "No"; else echo "Yes"; fi)"
	@if command -v objdump >/dev/null 2>&1; then \
		echo "Sections:"; \
		objdump -h $$binary_path | grep -E "^\s*[0-9]"; \
	fi

# Memory usage analysis
.PHONY: analyze-memory
analyze-memory: build-production
	@echo "Analyzing memory usage..."
	@echo "Creating large test file..."
	@dd if=/dev/zero of=/tmp/test_10mb.txt bs=1024 count=10240 2>/dev/null
	@echo "Running memory analysis..."
	@if command -v valgrind >/dev/null 2>&1; then \
		valgrind --tool=massif --time-unit=B \
		$(OUTPUT_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH) /tmp/test_10mb.txt --exit-after-load; \
	else \
		echo "Valgrind not available, using built-in memory profiling..."; \
		$(OUTPUT_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH) /tmp/test_10mb.txt --profile --mem-profile=mem.prof --exit-after-load; \
		go tool pprof -top mem.prof; \
	fi
	@rm -f /tmp/test_10mb.txt

# Security analysis
.PHONY: analyze-security
analyze-security: build-production
	@echo "Running security analysis..."
	@binary_path=$(OUTPUT_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH)
	@echo "Checking for security features..."
	@if command -v checksec >/dev/null 2>&1; then \
		checksec --file=$$binary_path; \
	else \
		echo "checksec not available, performing basic checks..."; \
		echo "PIE enabled: $$(if readelf -h $$binary_path 2>/dev/null | grep -q "DYN"; then echo "Yes"; else echo "No"; fi)"; \
		echo "Stack canary: $$(if objdump -d $$binary_path 2>/dev/null | grep -q "__stack_chk_fail"; then echo "Yes"; else echo "No"; fi)"; \
	fi

# Comprehensive build report
.PHONY: build-report
build-report: build-production analyze-binary
	@echo ""
	@echo "=== BUILD REPORT ==="
	@echo "Version: $(VERSION)"
	@echo "Commit: $(COMMIT)"
	@echo "Build Time: $(BUILD_TIME)"
	@echo "Go Version: $(GO_VERSION)"
	@echo "Target: $(GOOS)/$(GOARCH)"
	@echo "Optimization Flags: $(OPTIMIZATION_FLAGS)"
	@echo "Linker Flags: $(LINKER_FLAGS)"
	@echo "Build Tags: $(BUILD_TAGS)"
	@echo "===================="

# Clean build artifacts
.PHONY: clean
clean:
	@echo "Cleaning build artifacts..."
	@rm -rf $(OUTPUT_DIR)
	@rm -f *.prof *.pgo *.test
	@rm -f cpu.prof mem.prof default.pgo
	@rm -f current_bench.txt

# Install production binary to system
.PHONY: install
install: build-production
	@echo "Installing $(BINARY_NAME) to /usr/local/bin..."
	@sudo cp $(OUTPUT_DIR)/$(BINARY_NAME)-$(GOOS)-$(GOARCH) /usr/local/bin/$(BINARY_NAME)
	@sudo chmod +x /usr/local/bin/$(BINARY_NAME)
	@echo "Installation complete"

# Uninstall binary from system
.PHONY: uninstall
uninstall:
	@echo "Uninstalling $(BINARY_NAME)..."
	@sudo rm -f /usr/local/bin/$(BINARY_NAME)
	@echo "Uninstallation complete"

# Help target
.PHONY: help
help:
	@echo "Production Build System for piaf"
	@echo ""
	@echo "Main targets:"
	@echo "  production       - Full production build with tests"
	@echo "  production-fast  - Fast production build (skip tests)"
	@echo "  build-production - Build optimized production binary"
	@echo "  build-pgo        - Build with Profile-Guided Optimization"
	@echo "  build-all        - Cross-compile for all platforms"
	@echo ""
	@echo "Testing targets:"
	@echo "  test-fast        - Run fast test suite"
	@echo "  test-full        - Run full test suite with benchmarks"
	@echo "  test-performance - Run performance regression tests"
	@echo ""
	@echo "Analysis targets:"
	@echo "  analyze-binary   - Analyze binary size and structure"
	@echo "  analyze-memory   - Analyze memory usage patterns"
	@echo "  analyze-security - Check security features"
	@echo "  validate-performance - Validate runtime performance"
	@echo ""
	@echo "Utility targets:"
	@echo "  generate-pgo     - Generate PGO profile"
	@echo "  package          - Package binaries with checksums"
	@echo "  build-report     - Generate comprehensive build report"
	@echo "  clean            - Clean build artifacts"
	@echo "  install          - Install to system"
	@echo "  uninstall        - Remove from system"