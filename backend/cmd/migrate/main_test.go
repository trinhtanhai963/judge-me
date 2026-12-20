package main

import "testing"

// Guards the embed: a migration added without its .down counterpart, or with a
// malformed filename, breaks `migrate down` only at the moment someone needs to
// roll back. This catches it at test time instead.
func TestLoadMigrationsFromEmbed(t *testing.T) {
	ms, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations: %v", err)
	}
	if len(ms) == 0 {
		t.Fatal("no migrations were embedded — check the //go:embed directive in sql/embed.go")
	}

	for i, m := range ms {
		if m.up == "" {
			t.Errorf("migration %d_%s has no up body", m.version, m.name)
		}
		if m.down == "" {
			t.Errorf("migration %d_%s has no down body", m.version, m.name)
		}
		if i > 0 && ms[i-1].version >= m.version {
			t.Errorf("not sorted ascending: %d came before %d", ms[i-1].version, m.version)
		}
	}

	if ms[0].version != 1 {
		t.Errorf("first migration is version %d, want 1", ms[0].version)
	}
}

func TestParseName(t *testing.T) {
	cases := []struct {
		file      string
		version   int
		name      string
		direction string
		wantErr   bool
	}{
		{file: "000004_problems.up.sql", version: 4, name: "problems", direction: "up"},
		{file: "000011_perf_indexes.down.sql", version: 11, name: "perf_indexes", direction: "down"},
		{file: "1_x.up.sql", version: 1, name: "x", direction: "up"},
		{file: "noversion.up.sql", wantErr: true},
		{file: "000001_users.sideways.sql", wantErr: true},
		{file: "000001_users.sql", wantErr: true},
	}

	for _, c := range cases {
		v, n, d, err := parseName(c.file)
		if c.wantErr {
			if err == nil {
				t.Errorf("%s: expected an error", c.file)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if v != c.version || n != c.name || d != c.direction {
			t.Errorf("%s = (%d, %q, %q), want (%d, %q, %q)",
				c.file, v, n, d, c.version, c.name, c.direction)
		}
	}
}
