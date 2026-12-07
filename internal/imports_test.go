// Package internal_test checks which packages each program is built from.
package internal_test

import (
	"os/exec"
	"strings"
	"testing"
)

const module = "github.com/drew-council/gh-tuis/"

// A program MUST NOT be built from the other's packages.
// Code both need goes in a package neither owns.
func TestProgramsStayApart(t *testing.T) {
	tests := []struct {
		program   string
		forbidden []string
	}{
		{"ghst", []string{
			module + "internal/ghrv",
			module + "internal/demo/reviewdemo",
		}},
		{"ghrv", []string{
			module + "internal/ghst",
			module + "internal/stack",
			module + "internal/demo/stackdemo",
			"github.com/github/gh-stack",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.program, func(t *testing.T) {
			// -test adds what the TUI's tests import.
			out, err := exec.Command(
				"go", "list", "-deps", "-test",
				"../cmd/"+tt.program, "./"+tt.program,
			).CombinedOutput()
			if err != nil {
				t.Fatalf("go list: %v\n%s", err, out)
			}
			for dep := range strings.Lines(string(out)) {
				// A package built for a test is listed as "path [test]".
				path, _, _ := strings.Cut(strings.TrimSpace(dep), " ")
				for _, f := range tt.forbidden {
					if path == f || strings.HasPrefix(path, f+"/") {
						t.Errorf("%s is built from %s", tt.program, path)
					}
				}
			}
		})
	}
}
