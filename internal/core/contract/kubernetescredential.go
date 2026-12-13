package contract

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// KubernetesCredentialSourceFixture は KubernetesCredentialSource の契約テストの入力。
type KubernetesCredentialSourceFixture struct {
	Source port.KubernetesCredentialSource
	// Definition は、Validate を通る構成の定義。
	Definition domain.RuntimeDefinition
}

// RunKubernetesCredentialSource は KubernetesCredentialSource の契約テスト
// （docs/decisions/0014-cluster-ca-across-boxes.md）。
func RunKubernetesCredentialSource(t *testing.T, newFixture func(t *testing.T) KubernetesCredentialSourceFixture) {
	t.Run("ReturnsTheCAAsPlainFiles", func(t *testing.T) {
		f := newFixture(t)
		files, err := f.Source.Files(testContext(t), f.Definition)
		must(t, err, "Files")
		for _, name := range []string{"ca.crt", "ca.key"} {
			if len(files[name]) == 0 {
				t.Errorf("files %q lack %s", slices.Sorted(maps.Keys(files)), name)
			}
		}
		for name := range files {
			if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
				t.Errorf("file name %q is not a plain file name", name)
			}
		}
	})

	t.Run("ReusesTheSameFiles", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		first, err := f.Source.Files(ctx, f.Definition)
		must(t, err, "Files")
		second, err := f.Source.Files(ctx, f.Definition)
		must(t, err, "second Files")
		if !maps.EqualFunc(first, second, bytes.Equal) {
			t.Errorf("the second Files returned other files: %q, want %q", slices.Sorted(maps.Keys(second)), slices.Sorted(maps.Keys(first)))
		}
	})

	t.Run("RejectsAnInvalidDefinition", func(t *testing.T) {
		f := newFixture(t)
		def := f.Definition
		def.Name = "Not A Label"
		if _, err := f.Source.Files(testContext(t), def); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Files(invalid) = %v, want domain.ErrInvalidArgument", err)
		}
	})
}
