package cli

import (
	"context"
	"errors"

	"github.com/LeonBerner/tsune/internal/identity"
)

func ensureCommandsToken(ctx context.Context, people *identity.Store, configPath string) (name string, err error) {
	return "", errors.New("not implemented")
}
