package fake_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
)

func TestContract(t *testing.T) {
	contract.RunSourceEdits(t, func(t *testing.T) contract.SourceEditsFixture {
		e := fake.New()
		return contract.SourceEditsFixture{
			Edits: e,
			Clock: func(now time.Time) { e.Now = func() time.Time { return now } },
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
