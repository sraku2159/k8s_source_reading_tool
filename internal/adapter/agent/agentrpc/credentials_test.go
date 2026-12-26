package agentrpc_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 書いたものを読むと同じものが返り、秘密鍵は所有者だけが読める。クライアントの証明書がない Box では、そのファイルを
// 書かない。
func TestCredentialFilesRoundTrip(t *testing.T) {
	box, backend := agentrpctest.Credentials(t)
	for name, creds := range map[string]domain.AgentCredentials{"box": box, "backend": backend} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "creds")
			if err := agentrpc.WriteCredentials(dir, creds); err != nil {
				t.Fatalf("WriteCredentials: %v", err)
			}
			got, err := agentrpc.ReadCredentials(dir)
			if err != nil {
				t.Fatalf("ReadCredentials: %v", err)
			}
			if !reflect.DeepEqual(got, creds) {
				t.Errorf("read %v, want %v", got, creds)
			}
			for _, key := range []string{agentrpc.KeyFile, agentrpc.ClientKeyFile} {
				info, err := os.Stat(filepath.Join(dir, key))
				if errors.Is(err, os.ErrNotExist) && len(creds.ClientKey) == 0 && key == agentrpc.ClientKeyFile {
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if perm := info.Mode().Perm(); perm != 0o600 {
					t.Errorf("%s has mode %o, want 600", key, perm)
				}
			}
			if len(creds.ClientCert) == 0 {
				if _, err := os.Stat(filepath.Join(dir, agentrpc.ClientCertFile)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s exists for a box without a client certificate", agentrpc.ClientCertFile)
				}
			}
		})
	}
}

func TestReadCredentialsRejectsIncompleteFiles(t *testing.T) {
	_, backend := agentrpctest.Credentials(t)
	tests := []struct {
		name   string
		remove string
	}{
		{"no CA", agentrpc.CAFile},
		{"no certificate", agentrpc.CertFile},
		{"no key", agentrpc.KeyFile},
		{"a client certificate without its key", agentrpc.ClientKeyFile},
		{"a client key without its certificate", agentrpc.ClientCertFile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := agentrpc.WriteCredentials(dir, backend); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(dir, tt.remove)); err != nil {
				t.Fatal(err)
			}
			if _, err := agentrpc.ReadCredentials(dir); err == nil {
				t.Error("ReadCredentials succeeded, want an error")
			}
		})
	}
}

func TestWriteCredentialsRejectsIncompleteCredentials(t *testing.T) {
	_, backend := agentrpctest.Credentials(t)
	noKey := backend
	noKey.Key = nil
	halfClient := backend
	halfClient.ClientKey = nil
	for name, creds := range map[string]domain.AgentCredentials{"no key": noKey, "a client certificate without its key": halfClient} {
		t.Run(name, func(t *testing.T) {
			if err := agentrpc.WriteCredentials(t.TempDir(), creds); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("got %v, want ErrInvalidArgument", err)
			}
		})
	}
}

// Kubernetes の認証局と鍵は KubernetesDir に所有者だけが読める権限で書き、読むと同じものが返る（0014）。
func TestKubernetesFilesRoundTrip(t *testing.T) {
	box, _ := agentrpctest.Credentials(t)
	box.Kubernetes = map[string][]byte{"ca.crt": []byte("ca"), "ca.key": []byte("key"), "service-account.key": []byte("sa")}
	dir := filepath.Join(t.TempDir(), "creds")
	if err := agentrpc.WriteCredentials(dir, box); err != nil {
		t.Fatalf("WriteCredentials: %v", err)
	}
	got, err := agentrpc.ReadCredentials(dir)
	if err != nil {
		t.Fatalf("ReadCredentials: %v", err)
	}
	if !reflect.DeepEqual(got, box) {
		t.Errorf("read %v, want %v", got.Kubernetes, box.Kubernetes)
	}
	for name := range box.Kubernetes {
		info, err := os.Stat(filepath.Join(dir, agentrpc.KubernetesDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("%s has mode %o, want 600", name, perm)
		}
	}
}

func TestWriteCredentialsRejectsKubernetesFileOutsideItsDirectory(t *testing.T) {
	box, _ := agentrpctest.Credentials(t)
	for _, name := range []string{"", ".", "..", "../ca.key", `sub\ca.key`} {
		box.Kubernetes = map[string][]byte{name: []byte("x")}
		dir := filepath.Join(t.TempDir(), "creds")
		if err := agentrpc.WriteCredentials(dir, box); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("WriteCredentials(%q) = %v, want ErrInvalidArgument", name, err)
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("WriteCredentials(%q) wrote %s", name, dir)
		}
	}
}

func TestReadCredentialsRejectsADirectoryInTheKubernetesFiles(t *testing.T) {
	box, _ := agentrpctest.Credentials(t)
	dir := t.TempDir()
	if err := agentrpc.WriteCredentials(dir, box); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, agentrpc.KubernetesDir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := agentrpc.ReadCredentials(dir); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("ReadCredentials = %v, want ErrInvalidArgument", err)
	}
}
