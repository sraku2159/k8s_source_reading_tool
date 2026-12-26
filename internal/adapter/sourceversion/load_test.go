package sourceversion_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 形の正しくない定義のファイルは、黙って捨てずにエラーにする。表の形の確かめは domain のテストにある。
func TestLoadRejectsInvalidFiles(t *testing.T) {
	loadGo := func(b string) error { _, err := sourceversion.LoadGoVersionRules([]byte(b)); return err }
	loadKube := func(b string) error { _, err := sourceversion.LoadKubeVersionRules([]byte(b)); return err }
	for _, tc := range []struct {
		name string
		load func(string) error
		file string
	}{
		{"go: empty", loadGo, "files: []\n"},
		{"go: unknown field", loadGo, "files:\n  - {path: go.mod, format: gomod, command: ls}\n"},
		{"go: unknown format", loadGo, "files:\n  - {path: go.mod, format: shell}\n"},
		{"go: replacement without a reason", loadGo, "files:\n  - {path: go.mod, format: gomod}\nreplacements:\n  - {before: 1.8.5, use: 1.8.7}\n"},
		{"go: replacement with a command", loadGo, "files:\n  - {path: go.mod, format: gomod}\nreplacements:\n  - {before: 1.8.5, use: 1.8.7, reason: r, command: ls}\n"},
		{"kube: empty", loadKube, "rules: []\n"},
		{"kube: unknown field", loadKube, "rules:\n  - {name: a, reader: file-text, path: a, pattern: '(.)', command: ls}\n"},
		{"kube: unknown reader", loadKube, "rules:\n  - {name: a, reader: shell, path: a, pattern: '(.)'}\n"},
		{"kube: no pattern", loadKube, "rules:\n  - {name: a, reader: file-text, path: a}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.load(tc.file); err == nil {
				t.Error("load returned no error")
			}
		})
	}
	if err := loadGo("files:\n  - {path: ../go.mod, format: gomod}\n"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("load with a path outside the source = %v, want ErrInvalidArgument", err)
	}
}
