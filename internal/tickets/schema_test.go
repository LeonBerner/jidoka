package tickets

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// schemaShape is what both engines must agree on: every column with its type,
// nullability and default, every primary key, index and foreign key.
type schemaShape struct {
	Columns     map[string]schemaColumn // table.column
	PrimaryKeys map[string]string       // table: columns
	Indexes     map[string]string       // name: definition
	ForeignKeys map[string]string       // table.column: table.column
}

type schemaColumn struct {
	Type    string
	NotNull bool
	Default string
	// Numbered is a column the database numbers on insert: an identity
	// column on Postgres, an AUTOINCREMENT rowid or a number_<table>_<column>
	// trigger on SQLite.
	Numbered bool
}

func TestEnginesShareOneMigrationHistory(t *testing.T) {
	names := func(dir string) []string {
		entries, err := fs.ReadDir(migrations, dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}
	sqlite, postgres := names("migrations/sqlite"), names("migrations/postgres")
	if len(sqlite) == 0 || !slices.Equal(sqlite, postgres) {
		t.Fatalf("migrations differ between engines:\nsqlite:   %v\npostgres: %v", sqlite, postgres)
	}
}

func TestStoreEnforcesForeignKeys(t *testing.T) {
	store := openStore(t)
	_, err := store.q().ExecContext(t.Context(), `INSERT INTO sessions(id,token_hash,auth_method,user_id,created_at,last_seen_at,idle_expires_at,expires_at)
  VALUES('s','h','github','nobody','t','t','t','t')`)
	if err == nil {
		t.Fatal("a session for a user that does not exist was stored")
	}
}

func TestEnginesShareOneSchema(t *testing.T) {
	pgURL := strings.TrimSpace(os.Getenv("TEST_POSTGRES_URL"))
	if pgURL == "" {
		t.Skip("TEST_POSTGRES_URL not set")
	}
	sqlite, err := Open(filepath.Join(t.TempDir(), "tickets.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlite.Close() })
	postgres := openPostgresTestStore(t, pgURL)

	want, got := sqliteShape(t, sqlite), postgresShape(t, postgres)
	if len(want.Columns) == 0 {
		t.Fatal("found no columns in the SQLite schema")
	}
	for _, diff := range diffShapes(want, got) {
		t.Error(diff)
	}
}

// diffShapes lists every way postgres differs from sqlite, one line each.
func diffShapes(sqlite, postgres schemaShape) []string {
	return slices.Concat(
		diffMaps("column", sqlite.Columns, postgres.Columns),
		diffMaps("primary key", sqlite.PrimaryKeys, postgres.PrimaryKeys),
		diffMaps("index", sqlite.Indexes, postgres.Indexes),
		diffMaps("foreign key", sqlite.ForeignKeys, postgres.ForeignKeys),
	)
}

func diffMaps[V comparable](kind string, sqlite, postgres map[string]V) []string {
	keys := slices.Sorted(maps.Keys(sqlite))
	for key := range postgres {
		if _, ok := sqlite[key]; !ok {
			keys = append(keys, key)
		}
	}
	var diffs []string
	for _, key := range keys {
		left, onSQLite := sqlite[key]
		right, onPostgres := postgres[key]
		switch {
		case !onSQLite:
			diffs = append(diffs, fmt.Sprintf("%s %s: only on postgres: %+v", kind, key, right))
		case !onPostgres:
			diffs = append(diffs, fmt.Sprintf("%s %s: only on sqlite: %+v", kind, key, left))
		case left != right:
			diffs = append(diffs, fmt.Sprintf("%s %s: sqlite %+v, postgres %+v", kind, key, left, right))
		}
	}
	return diffs
}

// columnTypes maps each engine's spelling of a type to one name.
var columnTypes = map[string]string{
	"TEXT": "text", "text": "text",
	"INTEGER": "integer", "integer": "integer",
	"BIGINT": "bigint", "bigint": "bigint",
	"DOUBLE PRECISION": "double", "double precision": "double",
	"BLOB": "bytes", "bytea": "bytes",
}

func columnType(t *testing.T, table, column, spelled string) string {
	t.Helper()
	name, ok := columnTypes[spelled]
	if !ok {
		t.Fatalf("%s.%s has type %q, which the schema test does not know", table, column, spelled)
	}
	return name
}

// indexDefinition is how an index reads on either engine.
func indexDefinition(table string, unique, partial bool, columns []string) string {
	definition := table + "(" + strings.Join(columns, ", ") + ")"
	if unique {
		definition = "unique " + definition
	}
	if partial {
		definition += " where …"
	}
	return definition
}

func newShape() schemaShape {
	return schemaShape{Columns: map[string]schemaColumn{}, PrimaryKeys: map[string]string{}, Indexes: map[string]string{}, ForeignKeys: map[string]string{}}
}

func queryStrings(t *testing.T, store *Store, query string, args ...any) []string {
	t.Helper()
	rows, err := store.q().QueryContext(t.Context(), query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return values
}

func sqliteShape(t *testing.T, store *Store) schemaShape {
	t.Helper()
	shape := newShape()
	numbered := map[string]bool{}
	for _, trigger := range queryStrings(t, store, `SELECT name FROM sqlite_schema WHERE type='trigger'`) {
		target, ok := strings.CutPrefix(trigger, "number_")
		if !ok {
			t.Fatalf("SQLite trigger %s has no Postgres counterpart", trigger)
		}
		numbered[target] = true
	}
	tables := queryStrings(t, store, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name<>'goose_db_version'`)
	for _, table := range tables {
		rows, err := store.q().QueryContext(t.Context(), `SELECT name,type,"notnull",COALESCE(dflt_value,''),pk FROM pragma_table_info(?) ORDER BY pk`, table)
		if err != nil {
			t.Fatal(err)
		}
		var key []string
		for rows.Next() {
			var name, spelled, fallback string
			var notNull bool
			var pk int
			if err := rows.Scan(&name, &spelled, &notNull, &fallback, &pk); err != nil {
				t.Fatal(err)
			}
			column := schemaColumn{Type: columnType(t, table, name, spelled), NotNull: notNull || pk > 0, Default: fallback}
			if numbered[table+"_"+name] {
				column.Numbered, column.Default = true, ""
			}
			if pk > 0 {
				key = append(key, name)
			}
			shape.Columns[table+"."+name] = column
		}
		rows.Close()
		// An INTEGER PRIMARY KEY AUTOINCREMENT is the rowid, which SQLite
		// numbers in 64 bits. One without AUTOINCREMENT is not numbered.
		created := queryStrings(t, store, `SELECT sql FROM sqlite_schema WHERE type='table' AND name=?`, table)
		if len(key) == 1 && strings.Contains(created[0], key[0]+" INTEGER PRIMARY KEY AUTOINCREMENT") {
			column := shape.Columns[table+"."+key[0]]
			column.Type, column.Numbered = "bigint", true
			shape.Columns[table+"."+key[0]] = column
		}
		if len(key) > 0 {
			shape.PrimaryKeys[table] = strings.Join(key, ", ")
		}

		rows, err = store.q().QueryContext(t.Context(), `SELECT name,"unique",origin,partial FROM pragma_index_list(?) WHERE origin<>'pk'`, table)
		if err != nil {
			t.Fatal(err)
		}
		type index struct {
			name, origin    string
			unique, partial bool
		}
		var indexes []index
		for rows.Next() {
			var found index
			if err := rows.Scan(&found.name, &found.unique, &found.origin, &found.partial); err != nil {
				t.Fatal(err)
			}
			indexes = append(indexes, found)
		}
		rows.Close()
		for _, found := range indexes {
			var columns []string
			rows, err := store.q().QueryContext(t.Context(), `SELECT cid,COALESCE(name,''),"desc" FROM pragma_index_xinfo(?) WHERE key=1 ORDER BY seqno`, found.name)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var cid int
				var name string
				var desc bool
				if err := rows.Scan(&cid, &name, &desc); err != nil {
					t.Fatal(err)
				}
				if cid == -2 {
					name = "<expression>"
				}
				if desc {
					name += " DESC"
				}
				columns = append(columns, name)
			}
			rows.Close()
			name := found.name
			if found.origin == "u" {
				name = "constraint on " + table + "(" + strings.Join(columns, ", ") + ")"
			}
			shape.Indexes[name] = indexDefinition(table, found.unique, found.partial, columns)
		}

		rows, err = store.q().QueryContext(t.Context(), `SELECT "from","table","to" FROM pragma_foreign_key_list(?)`, table)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var from, target, to string
			if err := rows.Scan(&from, &target, &to); err != nil {
				t.Fatal(err)
			}
			shape.ForeignKeys[table+"."+from] = target + "." + to
		}
		rows.Close()
	}
	return shape
}

// postgresDefault drops the cast Postgres adds to a literal default: ”::text.
var postgresDefault = regexp.MustCompile(`::[a-z ]+$`)

func postgresShape(t *testing.T, store *Store) schemaShape {
	t.Helper()
	shape := newShape()
	rows, err := store.q().QueryContext(t.Context(), `SELECT table_name,column_name,data_type,is_nullable='NO',COALESCE(column_default,''),is_identity='YES'
  FROM information_schema.columns c
  WHERE table_schema=current_schema() AND table_name<>'goose_db_version'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var table, name, spelled, fallback string
		var notNull, identity bool
		if err := rows.Scan(&table, &name, &spelled, &notNull, &fallback, &identity); err != nil {
			t.Fatal(err)
		}
		shape.Columns[table+"."+name] = schemaColumn{
			Type:     columnType(t, table, name, spelled),
			NotNull:  notNull,
			Default:  postgresDefault.ReplaceAllString(fallback, ""),
			Numbered: identity,
		}
	}
	rows.Close()

	rows, err = store.q().QueryContext(t.Context(), `SELECT t.relname,string_agg(a.attname, ', ' ORDER BY array_position(i.indkey::int2[], a.attnum))
  FROM pg_index i
  JOIN pg_class t ON t.oid=i.indrelid
  JOIN pg_attribute a ON a.attrelid=i.indrelid AND a.attnum=ANY(i.indkey)
  WHERE t.relnamespace=current_schema()::regnamespace AND i.indisprimary AND t.relname<>'goose_db_version'
  GROUP BY t.relname`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var table, key string
		if err := rows.Scan(&table, &key); err != nil {
			t.Fatal(err)
		}
		shape.PrimaryKeys[table] = key
	}
	rows.Close()

	rows, err = store.q().QueryContext(t.Context(), `SELECT c.relname,t.relname,i.indisunique,i.indpred IS NOT NULL,con.contype IS NOT NULL,
    string_agg(CASE WHEN i.indkey[k-1]=0 THEN '<expression>' ELSE pg_get_indexdef(i.indexrelid, k, true) END
      || CASE WHEN i.indoption[k-1] & 1 = 1 THEN ' DESC' ELSE '' END, ', ' ORDER BY k)
  FROM pg_index i
  JOIN pg_class c ON c.oid=i.indexrelid
  JOIN pg_class t ON t.oid=i.indrelid
  LEFT JOIN pg_constraint con ON con.conindid=i.indexrelid AND con.contype='u'
  CROSS JOIN generate_series(1, i.indnkeyatts) k
  WHERE t.relnamespace=current_schema()::regnamespace AND NOT i.indisprimary AND t.relname<>'goose_db_version'
  GROUP BY c.relname,t.relname,i.indisunique,i.indpred,con.contype`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name, table, columns string
		var unique, partial, constraint bool
		if err := rows.Scan(&name, &table, &unique, &partial, &constraint, &columns); err != nil {
			t.Fatal(err)
		}
		if constraint {
			name = "constraint on " + table + "(" + columns + ")"
		}
		shape.Indexes[name] = indexDefinition(table, unique, partial, strings.Split(columns, ", "))
	}
	rows.Close()

	rows, err = store.q().QueryContext(t.Context(), `SELECT t.relname,a.attname,f.relname,fa.attname
  FROM pg_constraint con
  JOIN pg_class t ON t.oid=con.conrelid
  JOIN pg_attribute a ON a.attrelid=con.conrelid AND a.attnum=con.conkey[1]
  JOIN pg_class f ON f.oid=con.confrelid
  JOIN pg_attribute fa ON fa.attrelid=con.confrelid AND fa.attnum=con.confkey[1]
  WHERE con.contype='f' AND t.relnamespace=current_schema()::regnamespace`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var table, column, target, targetColumn string
		if err := rows.Scan(&table, &column, &target, &targetColumn); err != nil {
			t.Fatal(err)
		}
		shape.ForeignKeys[table+"."+column] = target + "." + targetColumn
	}
	rows.Close()
	return shape
}
