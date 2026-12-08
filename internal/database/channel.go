package database

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// channelRetryFloor and channelRetryCeiling bound how long a Channel waits
	// before it opens a lost connection again.
	channelRetryFloor   = 100 * time.Millisecond
	channelRetryCeiling = 10 * time.Second
	// MaxPayload is the longest payload PostgreSQL's NOTIFY takes, less one byte.
	MaxPayload = 7999
)

// Channel carries short messages between the processes that share one
// PostgreSQL database, over NOTIFY and LISTEN. A message is a wake-up: one that
// is sent while no process listens, or while a listener's connection is lost,
// is gone.
type Channel struct {
	db   *DB
	name string
}

// Channel is the channel called name in the schema d works in, so deployments
// and tests that share a database in schemas of their own do not hear each
// other. It is nil on SQLite, where one process uses the database.
func (d *DB) Channel(ctx context.Context, name string) (*Channel, error) {
	if d.engine != Postgres {
		return nil, nil
	}
	var schema string
	if err := d.sql.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		return nil, fmt.Errorf("find the schema of channel %s: %w", name, err)
	}
	return &Channel{db: d, name: "jidoka_" + name + "_" + schema}, nil
}

// Send sends payload, at most MaxPayload bytes, to every listener.
func (c *Channel) Send(ctx context.Context, payload string) error {
	_, err := c.db.sql.ExecContext(ctx, "SELECT pg_notify($1, $2)", c.name, payload)
	return err
}

// Listen calls receive with the payload of each message on the channel until
// ctx ends, then closes stopped. It returns once it listens, so it hears every
// message sent after it returns. It opens a connection of its own, and opens it
// again when it is lost, calling lost with the reason each time.
func (c *Channel) Listen(ctx context.Context, receive func(payload string), lost func(error)) (stopped <-chan struct{}, err error) {
	conn, err := c.listen(ctx)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		wait := channelRetryFloor
		for {
			if conn != nil {
				err := c.receive(ctx, conn, receive)
				_ = conn.Close(context.WithoutCancel(ctx))
				if ctx.Err() != nil {
					return
				}
				lost(err)
				wait = channelRetryFloor
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			if conn, err = c.listen(ctx); err != nil {
				conn = nil
				lost(err)
				wait = min(wait*2, channelRetryCeiling)
			}
		}
	}()
	return done, nil
}

func (c *Channel) listen(ctx context.Context) (*pgx.Conn, error) {
	conn, err := pgx.ConnectConfig(ctx, c.db.postgres.Copy())
	if err != nil {
		return nil, fmt.Errorf("connect to listen on %s: %w", c.name, err)
	}
	if _, err = conn.Exec(ctx, "LISTEN "+pgx.Identifier{c.name}.Sanitize()); err != nil {
		_ = conn.Close(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("listen on %s: %w", c.name, err)
	}
	return conn, nil
}

func (c *Channel) receive(ctx context.Context, conn *pgx.Conn, receive func(string)) error {
	for {
		notification, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		receive(notification.Payload)
	}
}
