package contract

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// DiskInventoryFixture は DiskInventory の契約テストの入力。
type DiskInventoryFixture struct {
	Inventory port.DiskInventory
	// Versions は、ディレクトリに取り出してあるソースのバージョン。Built のものを含む2つ以上。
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

	// versionsOf は、いま一覧にある、取り出したソースのバージョン。
	versionsOf := func(t *testing.T, i port.DiskInventory) []DiskVersion {
		t.Helper()
		entries, err := i.Entries(testContext(t))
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
		return got
	}

	t.Run("Entries", func(t *testing.T) {
		f := newFixture(t)
		if got := versionsOf(t, f.Inventory); !reflect.DeepEqual(got, f.Versions) {
			t.Errorf("versions = %+v, want %+v", got, f.Versions)
		}
	})

	t.Run("RemoveBuildCache", func(t *testing.T) {
		f := newFixture(t)
		want := slices.Clone(f.Versions)
		built := slices.IndexFunc(want, func(v DiskVersion) bool { return v.Built })
		if built < 0 || len(want) < 2 {
			t.Fatal("the fixture needs a built version and another one")
		}
		want[built].Built = false
		// 2回目は消すものがないが、成功する。
		for range 2 {
			must(t, f.Inventory.Remove(testContext(t), domain.DiskBuildCache, want[built].Source, want[built].Commit), "Remove the build cache")
			if got := versionsOf(t, f.Inventory); !reflect.DeepEqual(got, want) {
				t.Errorf("versions = %+v, want %+v", got, want)
			}
		}
	})

	t.Run("RemoveSource", func(t *testing.T) {
		f := newFixture(t)
		built := slices.IndexFunc(f.Versions, func(v DiskVersion) bool { return v.Built })
		v := f.Versions[built]
		must(t, f.Inventory.Remove(testContext(t), domain.DiskSource, v.Source, v.Commit), "Remove the source")
		want := slices.Delete(slices.Clone(f.Versions), built, built+1)
		if got := versionsOf(t, f.Inventory); !reflect.DeepEqual(got, want) {
			t.Errorf("versions = %+v, want %+v", got, want)
		}
		expectErrorIs(t, f.Inventory.Remove(testContext(t), domain.DiskSource, v.Source, v.Commit), domain.ErrNotFound, "Remove a version twice")
	})

	t.Run("RemoveNothingElse", func(t *testing.T) {
		f := newFixture(t)
		v := f.Versions[0]
		for _, c := range []struct {
			kind   domain.DiskKind
			source domain.SourceName
			commit string
			want   error
		}{
			{domain.DiskTraces, v.Source, v.Commit, domain.ErrInvalidArgument},
			{domain.DiskRepository, v.Source, v.Commit, domain.ErrInvalidArgument},
			{domain.DiskSource, "", v.Commit, domain.ErrInvalidArgument},
			{domain.DiskSource, v.Source, "", domain.ErrInvalidArgument},
			{domain.DiskSource, v.Source, ".", domain.ErrInvalidArgument},
			{domain.DiskSource, "..", v.Commit, domain.ErrInvalidArgument},
			{domain.DiskBuildCache, v.Source, "../" + v.Commit, domain.ErrInvalidArgument},
			{domain.DiskSource, v.Source, "unknown", domain.ErrNotFound},
			{domain.DiskBuildCache, v.Source, "unknown", domain.ErrNotFound},
		} {
			expectErrorIs(t, f.Inventory.Remove(testContext(t), c.kind, c.source, c.commit), c.want, "Remove "+string(c.kind)+" of "+string(c.source)+"@"+c.commit)
		}
		if got := versionsOf(t, f.Inventory); !reflect.DeepEqual(got, f.Versions) {
			t.Errorf("versions = %+v, want %+v", got, f.Versions)
		}
	})

	t.Run("Canceled", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(testContext(t))
		cancel()
		_, err := f.Inventory.Entries(ctx)
		expectErrorIs(t, err, context.Canceled, "Entries after the context ended")
		v := f.Versions[0]
		expectErrorIs(t, f.Inventory.Remove(ctx, domain.DiskSource, v.Source, v.Commit), context.Canceled, "Remove after the context ended")
		if got := versionsOf(t, f.Inventory); !reflect.DeepEqual(got, f.Versions) {
			t.Errorf("versions = %+v, want %+v", got, f.Versions)
		}
	})
}
