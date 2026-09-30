package models

// Language describes how to compile and run a submission in a particular
// programming language. Adding a new language is (mostly) a matter of adding one
// of these values to the registry (see internal/judge/languages).
//
// Container path conventions used by the commands below:
//   - Source is written to /app/<SourceFile> and mounted read-only.
//   - Compiled artifacts are written to /build (writable during compile,
//     read-only during run).
type Language struct {
	Name            string   // Canonical id: "go", "cpp", "python"
	Image           string   // Sandbox container image
	SourceFile      string   // Filename to write the source as, e.g. "main.go"
	CompileCmd      []string // Command to compile; nil/empty for interpreted languages
	RunCmd          []string // Command to execute the solution
	CompileMemoryMB int64    // Compiler memory budget; ignored for interpreted languages

	// Optional warm build cache, built once per worker by running
	// WarmCacheCmd with BuildCacheEnv pointing at a fresh directory, then
	// mounted read-only into every compile (e.g. Go's standard library).
	BuildCacheEnv string   // e.g. "GOCACHE"
	WarmCacheCmd  []string // e.g. go build std
}

// Compiled reports whether the language requires a separate compile step.
func (l Language) Compiled() bool {
	return len(l.CompileCmd) > 0
}
