package agentrpc

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ServerTLSConfig は、Box のエージェントのサーバーの TLS の設定を返す（0010 の案P）。creds の Box のサーバーの証明書で
// 名乗り、同じ認証局が発行した、名前が domain.BackendClientName のクライアントの証明書を持つ相手だけを受け付ける。
func ServerTLSConfig(creds domain.AgentCredentials) (*tls.Config, error) {
	cert, err := tls.X509KeyPair(creds.Cert, creds.Key)
	if err != nil {
		return nil, fmt.Errorf("agent server certificate: %w", err)
	}
	pool, err := caPool(creds.CA)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		// 鎖の検証（認証局とクライアント認証の用途）のあとで呼ばれる。名前でバックエンドに限る。
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || cs.PeerCertificates[0].Subject.CommonName != domain.BackendClientName {
				return errors.New("agent server: the client is not the backend")
			}
			return nil
		},
	}, nil
}

// ClientTLSConfig は、バックエンドが Box box のエージェントにつなぐ TLS の設定を返す。backend はバックエンドを置いた
// Box の証明書と鍵（クライアントの証明書を持つ）。相手のサーバーの証明書が、同じ認証局が発行した box の名前のもので
// あることを確かめる（Box のなりすましを防ぐ）。
func ClientTLSConfig(backend domain.AgentCredentials, box string) (*tls.Config, error) {
	if len(backend.ClientCert) == 0 || len(backend.ClientKey) == 0 {
		return nil, fmt.Errorf("agent client: the credentials have no backend client certificate: %w", domain.ErrInvalidArgument)
	}
	if box == "" {
		return nil, fmt.Errorf("agent client: no box name: %w", domain.ErrInvalidArgument)
	}
	cert, err := tls.X509KeyPair(backend.ClientCert, backend.ClientKey)
	if err != nil {
		return nil, fmt.Errorf("agent client certificate: %w", err)
	}
	pool, err := caPool(backend.CA)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		ServerName:   box,
	}, nil
}

func caPool(caPEM []byte) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("agent CA certificate: no certificate in PEM: %w", domain.ErrInvalidArgument)
	}
	return pool, nil
}
