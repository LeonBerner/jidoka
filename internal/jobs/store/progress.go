package jobstore

import (
	"context"
	"database/sql"
	"errors"
)

// RequestKey is the source key of the request that made a ticket, or empty when
// it has none.
func (s *Store) RequestKey(ctx context.Context, ticketID string) (string, error) {
	var key string
	err := s.q().QueryRowContext(ctx, `SELECT source_key FROM ticket_entries WHERE ticket_id=? AND kind=? AND source_key IS NOT NULL ORDER BY id LIMIT 1`, ticketID, EntryRequest).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return key, err
}
