package controlplane

import (
	"os"
	"testing"

	"github.com/LeonBerner/tsune/internal/porttest"
	"github.com/LeonBerner/tsune/internal/splittest"
)

func TestMain(m *testing.M) {
	porttest.Refuse()
	os.Exit(porttest.Code(splittest.Main(m), ""))
}
