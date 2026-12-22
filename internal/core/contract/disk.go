package contract

import (
	"context"
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DiskInventoryFixture は DiskInventory の契約テストの入力。
type DiskInventoryFixture struct {
	Inventory port.DiskInventory
	// Versions は、置き場に取り出してあるソースのバージョン。1つ以上。
	Versions []DiskVersion
}

// DiskVersion は、取り出したソースのバージョン。
type DiskVersion struct {
	Source domain.SourceName
	Commit string
	// Built は、ビルドの出力があること。
	Built bool
}

// RunDiskInventory は DiskInventory の契約テスト。
func RunDiskInventory(t *testing.T, newFixture func(t *testing.T) DiskInventoryFixture) {
	t.Run("Space", func(t *testing.T) {
		got, err := newFixture(t).Inventory.Space(testContext(t))
		must(t, err, "Space")
		if got.Total <= 0 || got.Free < 0 || got.Free > got.Total {
			t.Errorf("Space = %+v, want 0 <= Free <= Total and Total > 0", got)
		}
	})

	t.Run("Entries", func(t *testing.T) {
		f := newFixture(t)
		entries, err := f.Inventory.Entries(testContext(t))
		must(t, err, "Entries")
		var got []DiskVersion
		for i, e := range entries {
			if e.Bytes < 0 {
				t.Errorf("entry %+v has a negative size", e)
			}
			if versioned := e.Kind == domain.DiskSource || e.Kind == domain.DiskBuildCache; versioned != (e.Source != "" && e.Commit != "") {
				t.Errorf("entry %+v: only sources and build caches have a source and a commit", e)
			}
			if e.Kind != domain.DiskSource {
				continue
			}
			if i+1 == len(entries) || entries[i+1].Kind != domain.DiskBuildCache || entries[i+1].Source != e.Source || entries[i+1].Commit != e.Commit {
				t.Fatalf("source %s@%s is not followed by its build cache", e.Source, e.Commit)
			}
			got = append(got, DiskVersion{Source: e.Source, Commit: e.Commit, Built: entries[i+1].Bytes > 0})
		}
		if !reflect.DeepEqual(got, f.Versions) {
			t.Errorf("versions = %+v, want %+v", got, f.Versions)
		}
	})

	t.Run("Canceled", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(testContext(t))
		cancel()
		_, err := f.Inventory.Entries(ctx)
		expectErrorIs(t, err, context.Canceled, "Entries after the context ended")
	})
}
