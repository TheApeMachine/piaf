# piaf

A high-performance Neovim clone built in Go with aggressive performance optimizations.

## Features

- **Blazing fast performance**: Sub-millisecond response times
- **Modal editing**: Full Vim-style normal, insert, and visual modes
- **Performance-first architecture**: Every component optimized for speed
- **Cross-platform**: Built with TCell v2 for terminal compatibility

## Performance Targets

- Editor startup: <10ms for files up to 1MB
- File loading: <5ms for files up to 10MB
- Input response: <1ms for character rendering
- Mode transitions: <0.1ms between modes

## Build System

### Quick Start

```bash
# Build optimized binary
make build

# Run the editor
./piaf
```

### Development Commands

```bash
# Build with debug info
make build-dev

# Run tests
make test

# Run benchmarks
make bench

# Run GoConvey tests
make convey

# Performance profiling
make profile
```

### Build Flags

The build system uses aggressive compiler optimizations:
- `-gcflags="-B -C"`: Aggressive compiler optimizations
- `-ldflags="-s -w"`: Strip debug info for smaller binaries

## Dependencies

- **Cobra CLI**: Command-line interface framework
- **Viper**: Configuration management with YAML support
- **TCell v2**: Cross-platform terminal interface
- **GoConvey**: BDD-style testing framework

## Project Structure

```
piaf/
├── cmd/                    # CLI entry points
├── internal/
│   ├── core/              # Core engine
│   ├── buffer/            # Buffer management and rope data structure
│   ├── input/             # Input handling and key mapping
│   ├── render/            # Terminal and GPU rendering
│   ├── mode/              # Modal editing system
│   └── config/            # Configuration management
├── pkg/                   # Public APIs
└── test/                  # Integration and performance tests
```

## License

MIT License