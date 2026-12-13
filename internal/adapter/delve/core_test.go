package delve_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ダンプのファイルかバイナリがなければ、dlv を起動せずに ErrNotFound を返す。
func TestCoreOpenerMissingFiles(t *testing.T) {
	launched := false
	o := delve.NewCoreOpener(delve.Config{Launcher: func(string) []string {
		launched = true
		return []string{"false"}
	}})
	dir := t.TempDir()
	present := filepath.Join(dir, "present")
	if err := os.WriteFile(present, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")
	for _, c := range []struct{ core, binary string }{{missing, present}, {present, missing}} {
		if _, err := o.OpenDump(t.Context(), c.core, c.binary); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("OpenDump(%s, %s) = %v, want ErrNotFound", c.core, c.binary, err)
		}
	}
	if launched {
		t.Error("dlv was launched for missing files")
	}
}
