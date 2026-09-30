// Package languages is the registry of supported programming languages. Each
// entry fully describes how to compile and run that language inside the sandbox.
// Adding a language is a data change here, not a change to the judge engine.
package languages

import (
	"sort"

	"rce/internal/config"
	"rce/internal/models"
)

// Go compiles a single-file main package to /build/solution and runs it.
// The source is mounted read-only at /app; the binary is written to the writable
// /build mount so it persists from the compile container to the run containers.
var Go = models.Language{
	Name:            "go",
	Image:           config.GoSandboxImage,
	SourceFile:      "main.go",
	CompileCmd:      []string{"go", "build", "-o", "/build/solution", "/app/main.go"},
	RunCmd:          []string{"/build/solution"},
	CompileMemoryMB: 512,
	// Without a warm cache every submission rebuilds the standard library
	// (~13s on one CPU). A partial cache is not enough: a read-only cache
	// missing an imported package fails the build, so all of std is cached.
	// GOTMPDIR moves go's scratch files off the 64 MB /tmp tmpfs, which a
	// full std build overflows.
	BuildCacheEnv: "GOCACHE",
	WarmCacheCmd:  []string{"sh", "-c", "mkdir -p /build/tmp && GOTMPDIR=/build/tmp exec go build std"},
}

// Cpp compiles C++20 source with common competitive-programming optimizations.
// The binary is dynamically linked and executed in the same image, avoiding the
// portability and build-cost trade-offs of forcing a static binary.
var Cpp = models.Language{
	Name:            "cpp",
	Image:           config.CppSandboxImage,
	SourceFile:      "main.cpp",
	CompileCmd:      []string{"g++", "-std=c++20", "-O2", "-pipe", "-o", "/build/solution", "/app/main.cpp"},
	RunCmd:          []string{"/build/solution"},
	CompileMemoryMB: 768,
}

// Python is interpreted, so CompileCmd is nil and Job.Compile returns without
// creating a container. -I isolates Python from user/site configuration and -B
// avoids trying to write __pycache__ beside the read-only source file.
var Python = models.Language{
	Name:       "python",
	Image:      config.PythonSandboxImage,
	SourceFile: "main.py",
	RunCmd:     []string{"python3", "-I", "-B", "/app/main.py"},
}

// registry maps each canonical language id to its definition.
var registry = map[string]models.Language{
	Go.Name:     Go,
	Cpp.Name:    Cpp,
	Python.Name: Python,
}

// Lookup returns the language definition for a canonical id (e.g. "go") and
// whether it is supported.
func Lookup(name string) (models.Language, bool) {
	l, ok := registry[name]
	return l, ok
}

// Supported returns the list of supported language ids.
func Supported() []string {
	out := make([]string, 0, len(registry))
	for name := range registry {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
