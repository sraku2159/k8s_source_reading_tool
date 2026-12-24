package releasetags_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/releasetags"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

func TestFileKeepsTheLastTags(t *testing.T) {
	f := releasetags.File(filepath.Join(t.TempDir(), "release-tags.json"))
	if got, err := f.Load(); err != nil || got != nil {
		t.Fatalf("Load before the first Save = %+v, %v, want nothing", got, err)
	}
	at := time.Date(2026, 12, 24, 4, 0, 0, 0, time.UTC)
	want := []usecase.ReleaseTags{
		{Location: "https://github.com/etcd-io/etcd", CheckedAt: at, Tags: []domain.SourceTag{{Name: "v3.7.3", Commit: "e"}}},
		{Location: "https://github.com/kubernetes/kubernetes", CheckedAt: at.Add(time.Hour), Tags: []domain.SourceTag{}},
	}
	for _, all := range [][]usecase.ReleaseTags{want[:1], want} {
		if err := f.Save(all); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := f.Load(); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Load = %+v, %v, want %+v", got, err, want)
	}
}

func TestLoadRejectsWhatItCannotRead(t *testing.T) {
	for name, data := range map[string]string{"broken": "{", "newer": `{"version": 2}`} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "release-tags.json")
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := releasetags.File(path).Load(); err == nil {
				t.Errorf("Load = %+v, want an error", got)
			}
		})
	}
}
