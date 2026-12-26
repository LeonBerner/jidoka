package cli

import (
	"context"
	"os"
	"testing"

	"github.com/LeonBerner/tsune/internal/splittest"
)

const asTsuneEnv = "TSUNE_TEST_AS_TSUNE"

func TestMain(m *testing.M) {
	if os.Getenv(asTsuneEnv) != "" {
		os.Exit(Execute(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, "test"))
	}
	os.Exit(splittest.Main(m))
}
