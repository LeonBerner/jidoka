package cli

import (
	"context"
	"os"
	"testing"

	"github.com/LeonBerner/jidoka/internal/splittest"
)

const asJidokaEnv = "JIDOKA_TEST_AS_JIDOKA"

func TestMain(m *testing.M) {
	if os.Getenv(asJidokaEnv) != "" {
		os.Exit(Execute(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, "test"))
	}
	os.Exit(splittest.Main(m))
}
