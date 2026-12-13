package agentrpc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 箱に渡す証明書と鍵のファイルの名前（どれも PEM）。箱の提供者は WriteCredentials でこの形に書き、エージェントは
// ReadCredentials で読む。クライアントの証明書と鍵は、バックエンドを置いた箱にだけある。
const (
	CAFile         = "ca.crt"
	CertFile       = "tls.crt"
	KeyFile        = "tls.key"
	ClientCertFile = "client.crt"
	ClientKeyFile  = "client.key"
)

// WriteCredentials は creds を dir に書く。秘密鍵は持ち主だけが読める権限（0600）で書く。dir はなければ作る。
// 空の項目（ほかの箱のクライアントの証明書と鍵）は書かない。
func WriteCredentials(dir string, creds domain.AgentCredentials) error {
	if len(creds.CA) == 0 || len(creds.Cert) == 0 || len(creds.Key) == 0 {
		return fmt.Errorf("write agent credentials: no CA, certificate or key: %w", domain.ErrInvalidArgument)
	}
	if (len(creds.ClientCert) == 0) != (len(creds.ClientKey) == 0) {
		return fmt.Errorf("write agent credentials: a client certificate without its key or the reverse: %w", domain.ErrInvalidArgument)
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
	return nil
}

// ReadCredentials は WriteCredentials が書いた dir を読む。認証局の証明書と、箱の証明書と鍵がなければ誤りを返す。
// クライアントの証明書と鍵は、どちらもないか、どちらもあるかのどちらかでなければならない。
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
	return creds, nil
}
