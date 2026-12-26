package database

import (
	"context"
	"fmt"
)

func (d *DB) ServerID(ctx context.Context) (string, error) {
	id, err := bind(d.engine)(d.sql).ServerID(ctx)
	if err != nil {
		return "", fmt.Errorf("read the server ID: %w", err)
	}
	return id, nil
}
