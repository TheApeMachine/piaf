# piaf Build System
# Performance-optimized build configuration

# Include production build system
include build/production.mk

# Build flags for maximum performance
BUILD_FLAGS := -gcflags="-B -C" -ldflags="-s -w"
BINARY_NAME := piaf
MAIN_PATH := ./cmd/piaf

# Default target - development build
.PHONY: build
build:
	go build $(BUILD_FLAGS) -o $(BINARY_NAME) $(MAIN_PATH)

# Development build (with debug info)
.PHONY: build-dev
build-dev:
	go build -o $(BINARY_NAME)-dev $(MAIN_PATH)

# GPU-enabled build
.PHONY: build-gpu
build-gpu:
	go build -tags="gpu" $(BUILD_FLAGS) -o $(BINARY_NAME)-gpu $(MAIN_PATH)

# Test build for performance validation
.PHONY: build-test
build-test:
	go build -tags="performance_tests" $(BUILD_FLAGS) -o $(BINARY_NAME)-test $(MAIN_PATH)

# Run tests with benchmarks
.PHONY: test
test:
	go test -v ./...

# Run benchmarks
.PHONY: bench
bench:
	go test -bench=. -benchmem ./...

# Run comprehensive performance tests
.PHONY: test-comprehensive
test-comprehensive:
	go test -v -timeout=10m ./test/

# Run GoConvey tests
.PHONY: convey
convey:
	goconvey

# Performance profiling
.PHONY: profile
profile:
	go test -cpuprofile=cpu.prof -memprofile=mem.prof -bench=. ./...
	@echo "Run 'go tool pprof cpu.prof' to analyze CPU profile"
	@echo "Run 'go tool pprof mem.prof' to analyze memory profile"

# Performance validation with dashboard
.PHONY: validate
validate: build-test
	@echo "Running performance validation..."
	./$(BINARY_NAME)-test --validate-performance --dashboard

# Clean build artifacts
.PHONY: clean-dev
clean-dev:
	rm -f $(BINARY_NAME) $(BINARY_NAME)-dev $(BINARY_NAME)-gpu $(BINARY_NAME)-test *.prof

# Install dependencies
.PHONY: deps
deps:
	go mod download
	go mod tidy

# Development cross-compilation targets
.PHONY: build-linux-dev
build-linux-dev:
	GOOS=linux GOARCH=amd64 go build $(BUILD_FLAGS) -o $(BINARY_NAME)-linux $(MAIN_PATH)

.PHONY: build-windows-dev
build-windows-dev:
	GOOS=windows GOARCH=amd64 go build $(BUILD_FLAGS) -o $(BINARY_NAME).exe $(MAIN_PATH)

.PHONY: build-darwin-dev
build-darwin-dev:
	GOOS=darwin GOARCH=amd64 go build $(BUILD_FLAGS) -o $(BINARY_NAME)-darwin $(MAIN_PATH)

# CI/CD targets
.PHONY: ci-test
ci-test:
	go test -race -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html

.PHONY: ci-bench
ci-bench:
	go test -bench=. -benchmem -count=3 ./... | tee benchmark_results.txt

# Help target
.PHONY: help-dev
help-dev:
	@echo "Development Build Targets:"
	@echo "  build           - Build optimized binary"
	@echo "  build-dev       - Build development binary with debug info"
	@echo "  build-gpu       - Build with GPU acceleration support"
	@echo "  build-test      - Build with performance testing features"
	@echo "  test            - Run all tests"
	@echo "  test-comprehensive - Run comprehensive performance tests"
	@echo "  bench           - Run benchmarks"
	@echo "  convey          - Run GoConvey tests"
	@echo "  profile         - Run performance profiling"
	@echo "  validate        - Run performance validation with dashboard"
	@echo "  clean-dev       - Clean development build artifacts"
	@echo "  deps            - Install and tidy dependencies"
	@echo ""
	@echo "Production Build Targets:"
	@echo "  production      - Full production build with tests"
	@echo "  production-fast - Fast production build (skip tests)"
	@echo "  build-all       - Cross-compile for all platforms"
	@echo "  validate-performance - Validate binary performance"
	@echo "  clean           - Clean all build artifacts"
	@echo ""
	@echo "Run 'make help' for full production build system help"