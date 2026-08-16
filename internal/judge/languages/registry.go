// Package languages is the registry of supported programming languages. Each
// entry fully describes how to compile and run that language inside the sandbox.
// Adding a language is a data change here, not a change to the judge engine.
package languages

import (
	"rce/internal/config"
	"rce/internal/models"
)

// Go compiles a single-file main package to /build/solution and runs it.
// The source is mounted read-only at /app; the binary is written to the writable
// /build mount so it persists from the compile container to the run containers.
var Go = models.Language{
	Name:       "go",
	Image:      config.SandboxImage,
	SourceFile: "main.go",
	CompileCmd: []string{"sh", "-c", "cd /app && go build -o /build/solution main.go"},
	RunCmd:     []string{"/build/solution"},
}

// registry maps a canonical language id to its definition.
// Phase 2 adds C++ and Python here.
var registry = map[string]models.Language{
	Go.Name: Go,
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
	return out
}
