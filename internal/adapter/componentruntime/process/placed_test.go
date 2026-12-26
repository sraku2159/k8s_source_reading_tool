package process_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// New は PlacedCertificates を証明書のディレクトリ（{{certs}}）に、所有者だけが読める権限で置く（0014）。
func TestNewPlacesTheGivenCertificates(t *testing.T) {
	catalog, err := catalogfake.New()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	placed := map[string][]byte{"ca.crt": []byte("ca"), "ca.key": []byte("key")}
	if _, err := process.New(process.Config{Dir: dir, Catalog: catalog, PlacedCertificates: placed}); err != nil {
		t.Fatalf("New: %v", err)
	}
	for name, want := range placed {
		path := filepath.Join(dir, "certs", name)
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("%s has mode %o, want 600", name, perm)
		}
	}
}

func TestNewRejectsAPlacedCertificateOutsideItsDirectory(t *testing.T) {
	catalog, err := catalogfake.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "..", "../ca.key", "sub/ca.key"} {
		dir := t.TempDir()
		_, err := process.New(process.Config{Dir: dir, Catalog: catalog, PlacedCertificates: map[string][]byte{name: []byte("x")}})
		if !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("New(%q) = %v, want ErrInvalidArgument", name, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "certs")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("New(%q) created the certificate directory", name)
		}
	}
}
