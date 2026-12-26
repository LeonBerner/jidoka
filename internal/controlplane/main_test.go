package controlplane

import (
	"os"
	"testing"

	"github.com/LeonBerner/tsune/internal/splittest"
)

func TestMain(m *testing.M) {
	os.Exit(splittest.Main(m))
}
