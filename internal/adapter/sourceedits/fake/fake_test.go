package fake_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunSourceEdits(t, func(t *testing.T) contract.SourceEditsFixture {
		e := fake.New()
		return contract.SourceEditsFixture{
			Edits: e,
			Clock: func(now time.Time) { e.Now = func() time.Time { return now } },
			Break: func(_ *testing.T, id domain.EditVersionID) { e.Break(id, errors.New("broken")) },
			Dir:   filepath.Join(t.TempDir(), "export"),
			ReadFile: func(t *testing.T, file string) []byte {
				t.Helper()
				b, err := os.ReadFile(file)
				if err != nil {
					t.Fatalf("read %s: %v", file, err)
				}
				return b
			},
		}
	})
}
