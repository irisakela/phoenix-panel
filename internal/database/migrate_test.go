package database

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/jmoiron/sqlx"

	"github.com/sylphiras/phoenix-panel/internal/models"
)

// These tests need a real, disposable MySQL/MariaDB database. They are
// skipped unless PHOENIX_TEST_DSN is set, for example:
//
//	PHOENIX_TEST_DSN='root:root@tcp(127.0.0.1:3306)/phoenix_test?multiStatements=true&parseTime=true'
//
// Every table in that database is dropped.
func testDB(t *testing.T) *sqlx.DB {
	t.Helper()
	dsn := os.Getenv("PHOENIX_TEST_DSN")
	if dsn == "" {
		t.Skip("PHOENIX_TEST_DSN not set")
	}
	db, err := sqlx.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	resetDB(t, db)
	return db
}

func resetDB(t *testing.T, db *sqlx.DB) {
	t.Helper()
	var names []string
	if err := db.Select(&names, "SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE()"); err != nil {
		t.Fatal(err)
	}
	db.MustExec("SET FOREIGN_KEY_CHECKS=0")
	for _, n := range names {
		db.MustExec("DROP TABLE `" + n + "`")
	}
	db.MustExec("SET FOREIGN_KEY_CHECKS=1")
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func countTables(t *testing.T, db *sqlx.DB) int {
	var n int
	if err := db.Get(&n, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE()"); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMigrateFreshDatabase(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	status, err := Migrate(ctx, db, quietLog())
	if err != nil {
		t.Fatal(err)
	}
	if status.ExistingPterodactyl {
		t.Error("fresh database reported as existing Pterodactyl install")
	}
	if len(status.Applied) < 2 || status.Applied[0] != BaselineVersion {
		t.Errorf("applied = %v", status.Applied)
	}
	// 35 Pterodactyl tables + phoenix_migrations + 12 Phoenix feature tables.
	if n := countTables(t, db); n != 48 {
		t.Errorf("tables = %d, want 48", n)
	}
	var laravel int
	if err := db.Get(&laravel, "SELECT COUNT(*) FROM migrations"); err != nil {
		t.Fatal(err)
	}
	if laravel != 195 {
		t.Errorf("laravel migrations rows = %d, want 195", laravel)
	}

	// Running again is a no-op.
	status, err = Migrate(ctx, db, quietLog())
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Applied) != 0 {
		t.Errorf("second run applied %v", status.Applied)
	}
}

func TestMigrateAdoptsExistingPterodactyl(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	// Simulate an existing Pterodactyl install: its schema, without our table.
	ms, err := Migrations()
	if err != nil {
		t.Fatal(err)
	}
	db.MustExec(ms[0].SQL)
	db.MustExec("INSERT INTO locations (short, `long`) VALUES ('us-east', 'Existing location')")

	status, err := Migrate(ctx, db, quietLog())
	if err != nil {
		t.Fatal(err)
	}
	if !status.ExistingPterodactyl || !status.PterodactylUpToDate {
		t.Errorf("status = %+v", status)
	}
	for _, v := range status.Applied {
		if v == BaselineVersion {
			t.Error("baseline was run against an existing database")
		}
	}
	var loc models.Location
	if err := db.Get(&loc, "SELECT * FROM locations WHERE short = 'us-east'"); err != nil {
		t.Fatal(err)
	}
	if loc.Long == nil || *loc.Long != "Existing location" {
		t.Errorf("existing row changed: %+v", loc)
	}
}

func TestMigrateRefusesForeignDatabase(t *testing.T) {
	db := testDB(t)
	db.MustExec("CREATE TABLE users (id int)")
	if _, err := Migrate(context.Background(), db, quietLog()); err == nil {
		t.Error("expected an error for a non-Pterodactyl database")
	}
}

// TestModelsScan inserts a row into each core table the way Pterodactyl
// would and scans it back into the models, catching type mismatches.
func TestModelsScan(t *testing.T) {
	db := testDB(t)
	if _, err := Migrate(context.Background(), db, quietLog()); err != nil {
		t.Fatal(err)
	}
	db.MustExec("INSERT INTO users (uuid, username, email, password, use_totp, root_admin, created_at) VALUES ('11111111-1111-1111-1111-111111111111', 'admin', 'admin@example.com', '$2y$10$abc', 0, 1, NOW())")
	db.MustExec("INSERT INTO locations (short) VALUES ('eu')")
	db.MustExec("INSERT INTO nodes (uuid, public, name, location_id, fqdn, memory, disk, daemon_token_id, daemon_token) VALUES ('22222222-2222-2222-2222-222222222222', 1, 'node1', 1, 'node.example.com', 4096, 10000, 'abcdefghijklmnop', 'enc')")
	db.MustExec("INSERT INTO allocations (node_id, ip, port) VALUES (1, '0.0.0.0', 25565)")
	db.MustExec("INSERT INTO nests (uuid, author, name) VALUES ('33333333-3333-3333-3333-333333333333', 'support@pterodactyl.io', 'Minecraft')")
	db.MustExec(`INSERT INTO eggs (uuid, nest_id, author, name, features, docker_images, file_denylist) VALUES ('44444444-4444-4444-4444-444444444444', 1, 'support@pterodactyl.io', 'Paper', '["eula"]', '{"Java 21":"ghcr.io/pterodactyl/yolks:java_21"}', '[]')`)
	db.MustExec("INSERT INTO servers (uuid, uuidShort, node_id, name, description, owner_id, memory, swap, disk, io, cpu, allocation_id, nest_id, egg_id, startup, image) VALUES ('55555555-5555-5555-5555-555555555555', '55555555', 1, 'Survival', '', 1, 2048, 0, 5000, 500, 100, 1, 1, 1, 'java -jar server.jar', 'ghcr.io/pterodactyl/yolks:java_21')")

	var u models.User
	if err := db.Get(&u, "SELECT * FROM users LIMIT 1"); err != nil {
		t.Fatal(err)
	}
	if !u.RootAdmin || u.Language != "en" || !u.Gravatar {
		t.Errorf("user = %+v", u)
	}
	var n models.Node
	if err := db.Get(&n, "SELECT * FROM nodes LIMIT 1"); err != nil {
		t.Fatal(err)
	}
	if n.DaemonListen != 8080 || n.DaemonSFTP != 2022 || n.Scheme != "https" {
		t.Errorf("node = %+v", n)
	}
	var a models.Allocation
	if err := db.Get(&a, "SELECT * FROM allocations LIMIT 1"); err != nil {
		t.Fatal(err)
	}
	var e models.Egg
	if err := db.Get(&e, "SELECT * FROM eggs LIMIT 1"); err != nil {
		t.Fatal(err)
	}
	var images map[string]string
	if err := e.DockerImages.Decode(&images); err != nil || images["Java 21"] == "" {
		t.Errorf("docker_images = %s (%v)", e.DockerImages, err)
	}
	var s models.Server
	if err := db.Get(&s, "SELECT * FROM servers LIMIT 1"); err != nil {
		t.Fatal(err)
	}
	if s.UUIDShort != "55555555" || s.Status != nil {
		t.Errorf("server = %+v", s)
	}
}
