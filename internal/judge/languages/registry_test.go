package languages

import (
	"reflect"
	"strings"
	"testing"
)

func TestRegistryContainsSupportedLanguages(t *testing.T) {
	want := []string{"cpp", "go", "python"}
	if got := Supported(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Supported() = %v, want %v", got, want)
	}

	for _, name := range want {
		lang, ok := Lookup(name)
		if !ok {
			t.Fatalf("Lookup(%q) not found", name)
		}
		if lang.Name != name || lang.Image == "" || lang.SourceFile == "" || len(lang.RunCmd) == 0 {
			t.Fatalf("incomplete language definition for %q: %+v", name, lang)
		}
	}
}

func TestCompiledLanguageDefinitions(t *testing.T) {
	for _, lang := range []struct {
		name       string
		sourceFile string
		compiler   string
	}{
		{"go", "main.go", "go"},
		{"cpp", "main.cpp", "g++"},
	} {
		got, _ := Lookup(lang.name)
		if !got.Compiled() {
			t.Fatalf("%s should require compilation", lang.name)
		}
		if got.SourceFile != lang.sourceFile {
			t.Fatalf("%s SourceFile = %q, want %q", lang.name, got.SourceFile, lang.sourceFile)
		}
		if got.CompileCmd[0] != lang.compiler {
			t.Fatalf("%s compiler = %q, want %q", lang.name, got.CompileCmd[0], lang.compiler)
		}
		if got.CompileMemoryMB <= 0 {
			t.Fatalf("%s must have a compiler memory limit", lang.name)
		}
	}
}

func TestPythonDefinitionIsInterpretedAndIsolated(t *testing.T) {
	if Python.Compiled() {
		t.Fatal("python should not have a compile step")
	}
	cmd := strings.Join(Python.RunCmd, " ")
	for _, flag := range []string{"python3", "-I", "-B", "/app/main.py"} {
		if !strings.Contains(cmd, flag) {
			t.Fatalf("python command %q does not contain %q", cmd, flag)
		}
	}
}

func TestLookupRejectsUnknownAndAliases(t *testing.T) {
	for _, name := range []string{"", "c++", "py", "java"} {
		if _, ok := Lookup(name); ok {
			t.Fatalf("Lookup(%q) unexpectedly succeeded; API uses canonical ids", name)
		}
	}
}
