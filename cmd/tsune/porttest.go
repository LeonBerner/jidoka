//go:build porttest

package main

import (
	"os"
	"path/filepath"

	"github.com/LeonBerner/tsune/internal/porttest"
)

// The end-to-end tests build tsune with this tag, so that no server, runner or step of a test reaches the
// control plane of a person. A step gets few variables, so the report has a fixed place beside the program.
func init() {
	if program, err := os.Executable(); err == nil {
		porttest.RefuseIn(filepath.Join(filepath.Dir(program), "refused"))
	}
}
