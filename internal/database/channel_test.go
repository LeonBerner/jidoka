package database_test

import (
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
)

func TestAChannelIsPostgresOnly(t *testing.T) {
	channel, err := databasetest.OpenSQLite(t).Channel(t.Context(), "changes")
	if err != nil || channel != nil {
		t.Fatalf("Channel on SQLite = (%v, %v), want (nil, nil)", channel, err)
	}
}

func TestAChannelCarriesMessagesBetweenConnectionsOfOneSchemaOnly(t *testing.T) {
	pgURL := databasetest.RequirePostgres(t)
	open := func(dsn string) *database.DB {
		db, err := database.Open(dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	dsn := databasetest.PostgresSchema(t, pgURL)
	sender, listener, stranger := open(dsn), open(dsn), open(databasetest.PostgresSchema(t, pgURL))
	channel := func(db *database.DB) *database.Channel {
		c, err := db.Channel(t.Context(), "changes")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	heard := make(chan string, 10)
	listen := func(c *database.Channel, into chan string) {
		if _, err := c.Listen(t.Context(), func(p string) { into <- p }, func(err error) { t.Errorf("lost: %v", err) }); err != nil {
			t.Fatal(err)
		}
	}
	listen(channel(listener), heard)
	overheard := make(chan string, 10)
	listen(channel(stranger), overheard)

	if err := channel(sender).Send(t.Context(), "job_1\t\t"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-heard:
		if got != "job_1\t\t" {
			t.Fatalf("heard %q, want %q", got, "job_1\t\t")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the listener heard nothing")
	}
	select {
	case got := <-overheard:
		t.Fatalf("a listener in another schema heard %q", got)
	case <-time.After(200 * time.Millisecond):
	}
}
