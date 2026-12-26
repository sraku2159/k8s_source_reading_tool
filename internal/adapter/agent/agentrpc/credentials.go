package agentrpc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Box に渡す証明書と鍵のファイルの名前（どれも PEM）。Box の提供者は WriteCredentials でこの形に書き、エージェントは
// ReadCredentials で読む。クライアントの証明書と鍵は、バックエンドを置いた Box にだけある。
const (
	CAFile         = "ca.crt"
	CertFile       = "tls.crt"
	KeyFile        = "tls.key"
	ClientCertFile = "client.crt"
	ClientKeyFile  = "client.key"
	// KubernetesDir は、コンポーネントとバックエンドの Box に置く Kubernetes の認証局と鍵（domain.AgentCredentials の
	// Kubernetes）のディレクトリ。中のファイルは、どれも所有者だけが読める権限（0600）で書く。
	KubernetesDir = "kubernetes"
)

// WriteCredentials は creds を dir に書く。秘密鍵は所有者だけが読める権限（0600）で書く。dir はなければ作る。
// 空の項目（ほかの Box のクライアントの証明書と鍵、ビルドの Box の Kubernetes のファイル）は書かない。
func WriteCredentials(dir string, creds domain.AgentCredentials) error {
	if len(creds.CA) == 0 || len(creds.Cert) == 0 || len(creds.Key) == 0 {
		return fmt.Errorf("write agent credentials: no CA, certificate or key: %w", domain.ErrInvalidArgument)
	}
	if (len(creds.ClientCert) == 0) != (len(creds.ClientKey) == 0) {
		return fmt.Errorf("write agent credentials: a client certificate without its key or the reverse: %w", domain.ErrInvalidArgument)
	}
	for name := range creds.Kubernetes {
		if !plainFileName(name) {
			return fmt.Errorf("write agent credentials: Kubernetes file %q is not a plain file name: %w", name, domain.ErrInvalidArgument)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("write agent credentials: %w", err)
	}
	files := []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{CAFile, creds.CA, 0o644},
		{CertFile, creds.Cert, 0o644},
		{KeyFile, creds.Key, 0o600},
		{ClientCertFile, creds.ClientCert, 0o644},
		{ClientKeyFile, creds.ClientKey, 0o600},
	}
	for _, f := range files {
		if len(f.data) == 0 {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, f.name), f.data, f.mode); err != nil {
			return fmt.Errorf("write agent credentials: %w", err)
		}
	}
	return writeKubernetes(filepath.Join(dir, KubernetesDir), creds.Kubernetes)
}

func writeKubernetes(dir string, files map[string][]byte) error {
	if len(files) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("write agent credentials: %w", err)
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			return fmt.Errorf("write agent credentials: %w", err)
		}
	}
	return nil
}

// plainFileName は、name がディレクトリをまたがないファイルの名前かを返す。
func plainFileName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

// ReadCredentials は WriteCredentials が書いた dir を読む。認証局の証明書と、Box の証明書と鍵がなければエラーを返す。
// クライアントの証明書と鍵は、どちらもないか、どちらもあるかのどちらかでなければならない。KubernetesDir がなければ
// Kubernetes は nil。
func ReadCredentials(dir string) (domain.AgentCredentials, error) {
	read := func(name string, required bool) ([]byte, error) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if !required && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read agent credentials: %w", err)
		}
		return b, nil
	}
	var creds domain.AgentCredentials
	var err error
	for _, f := range []struct {
		name     string
		dst      *[]byte
		required bool
	}{
		{CAFile, &creds.CA, true},
		{CertFile, &creds.Cert, true},
		{KeyFile, &creds.Key, true},
		{ClientCertFile, &creds.ClientCert, false},
		{ClientKeyFile, &creds.ClientKey, false},
	} {
		if *f.dst, err = read(f.name, f.required); err != nil {
			return domain.AgentCredentials{}, err
		}
	}
	if (len(creds.ClientCert) == 0) != (len(creds.ClientKey) == 0) {
		return domain.AgentCredentials{}, fmt.Errorf("read agent credentials: %s and %s must come together: %w", ClientCertFile, ClientKeyFile, domain.ErrInvalidArgument)
	}
	if creds.Kubernetes, err = readKubernetes(filepath.Join(dir, KubernetesDir)); err != nil {
		return domain.AgentCredentials{}, err
	}
	return creds, nil
}

func readKubernetes(dir string) (map[string][]byte, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read agent credentials: %w", err)
	}
	files := make(map[string][]byte, len(entries))
	for _, e := range entries {
		if !e.Type().IsRegular() {
			return nil, fmt.Errorf("read agent credentials: %s is not a regular file: %w", filepath.Join(dir, e.Name()), domain.ErrInvalidArgument)
		}
		if files[e.Name()], err = os.ReadFile(filepath.Join(dir, e.Name())); err != nil {
			return nil, fmt.Errorf("read agent credentials: %w", err)
		}
	}
	return files, nil
}
