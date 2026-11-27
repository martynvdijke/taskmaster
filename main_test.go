package main

import "testing"

func TestDefaultAddr(t *testing.T) {
	t.Run("defaults to 8080", func(t *testing.T) {
		t.Setenv("PORT", "")
		if got := defaultAddr(); got != ":8080" {
			t.Errorf("defaultAddr() = %q, want :8080", got)
		}
	})

	t.Run("uses PORT", func(t *testing.T) {
		t.Setenv("PORT", "9090")
		if got := defaultAddr(); got != ":9090" {
			t.Errorf("defaultAddr() = %q, want :9090", got)
		}
	})
}

func TestDefaultDBPath(t *testing.T) {
	t.Run("built-in default", func(t *testing.T) {
		t.Setenv("TM_DB", "")
		t.Setenv("DATABASE_PATH", "")
		if got := defaultDBPath(); got != "./taskmaster.db" {
			t.Errorf("defaultDBPath() = %q, want ./taskmaster.db", got)
		}
	})

	t.Run("DATABASE_PATH alias", func(t *testing.T) {
		t.Setenv("TM_DB", "")
		t.Setenv("DATABASE_PATH", "/data/alias.db")
		if got := defaultDBPath(); got != "/data/alias.db" {
			t.Errorf("defaultDBPath() = %q, want /data/alias.db", got)
		}
	})

	t.Run("TM_DB wins over DATABASE_PATH", func(t *testing.T) {
		t.Setenv("TM_DB", "/data/tm.db")
		t.Setenv("DATABASE_PATH", "/data/alias.db")
		if got := defaultDBPath(); got != "/data/tm.db" {
			t.Errorf("defaultDBPath() = %q, want /data/tm.db", got)
		}
	})
}
