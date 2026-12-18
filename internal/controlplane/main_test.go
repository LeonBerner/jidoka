package controlplane

import (
	"os"
	"testing"

	"github.com/LeonBerner/jidoka/internal/splittest"
)

func TestMain(m *testing.M) {
	os.Exit(splittest.Main(m))
}
