package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// バックエンドの箱が Kubernetes に接続する admin の kubeconfig（Issue #326）。箱に分けると、admin.kubeconfig は
// kube-apiserver の箱の中だけにでき、宛先も localhost になる。バックエンドの箱は、Mac が置いた Kubernetes の認証局
// （docs/decisions/0014-cluster-ca-across-boxes.md）で、自分の admin のクライアントの証明書と kubeconfig を作る。
const (
	// adminCertificate は、kube-apiserver の定義が頼む admin のクライアントの証明書の名前。X509Issuer は
	// <名前>.kubeconfig に kubeconfig を書く。
	adminCertificate = "admin"
	// kubeCACert と kubeCAKey は、置かれた Kubernetes の認証局のファイルの名前（process.X509Issuer と
	// kubernetescredentialsource/x509 が使う名前）。
	kubeCACert = "ca.crt"
	kubeCAKey  = "ca.key"
	// defaultAPIServerPort は、kube-apiserver の --secure-port のデフォルト。
	defaultAPIServerPort = 6443
)

// adminKubeconfigPlan は、バックエンドの箱で作る admin の証明書の要求と、kubeconfig に書く server。
type adminKubeconfigPlan struct {
	request domain.CertificateRequest
	server  string
}

// planAdminKubeconfig は、kube-apiserver の定義 def と、それを置いた箱の名前 box から、作る admin の証明書と
// server（https://<箱の名前>:<--secure-port>）を決める。def が admin のクライアントの証明書を頼まなければ、作るものは
// ない（ok が false）。
func planAdminKubeconfig(def domain.ComponentDefinition, box string) (plan adminKubeconfigPlan, ok bool, err error) {
	var req domain.CertificateRequest
	for _, r := range def.Certificates {
		if r.Name == adminCertificate && r.Usage == domain.CertificateClient {
			req, ok = r, true
		}
	}
	if !ok {
		return adminKubeconfigPlan{}, false, nil
	}
	if box == "" {
		return adminKubeconfigPlan{}, false, fmt.Errorf("admin kubeconfig: no box for %s: %w", def.Name, domain.ErrInvalidArgument)
	}
	port, err := securePort(def.Args)
	if err != nil {
		return adminKubeconfigPlan{}, false, fmt.Errorf("admin kubeconfig: %s: %w", def.Name, err)
	}
	return adminKubeconfigPlan{request: req, server: "https://" + net.JoinHostPort(box, strconv.Itoa(port))}, true, nil
}

// securePort は、kube-apiserver の引数の --secure-port の値を返す。なければデフォルトの 6443。
func securePort(args []string) (int, error) {
	port := defaultAPIServerPort
	for _, a := range args {
		v, found := strings.CutPrefix(a, "--secure-port=")
		if !found {
			continue
		}
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			return 0, fmt.Errorf("--secure-port=%s is not a port: %w", v, domain.ErrInvalidArgument)
		}
		port = p
	}
	return port, nil
}

// issueBackendKubeconfig は、catalog の kube-apiserver の定義が admin のクライアントの証明書を頼むとき、placed
// （Mac が置いた Kubernetes の認証局と鍵）の認証局で、dir に admin の証明書と鍵と kubeconfig を作り、kubeconfig の
// パスを返す。server は kube-apiserver を置いた箱（componentBoxes）。作るものがなければ空を返す。dir は箱の中だけの
// 置き場にする（認証局の鍵をコピーするので、共有の置き場に置かない）。
func issueBackendKubeconfig(ctx context.Context, catalog port.ComponentCatalog, componentBoxes map[domain.ComponentName]string, placed map[string][]byte, dir string) (string, error) {
	def, err := catalog.Get(ctx, componentbuiltin.KubeAPIServer)
	if errors.Is(err, domain.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("admin kubeconfig: %w", err)
	}
	plan, ok, err := planAdminKubeconfig(def, componentBoxes[def.Name])
	if err != nil || !ok {
		return "", err
	}
	return issueAdminKubeconfig(ctx, backendBoxCommand, plan, placed, dir)
}

// issueAdminKubeconfig は、placed（Kubernetes の認証局の証明書と鍵）の認証局で、dir に plan の admin の証明書と鍵と
// kubeconfig を作り、kubeconfig のパスを返す。owner は X509Issuer に渡す持ち主の名前。dir には認証局の鍵を書くので、
// 持ち主だけが読める置き場にする。
func issueAdminKubeconfig(ctx context.Context, owner domain.ComponentName, plan adminKubeconfigPlan, placed map[string][]byte, dir string) (string, error) {
	caCert, caKey := placed[kubeCACert], placed[kubeCAKey]
	if len(caCert) == 0 || len(caKey) == 0 {
		return "", fmt.Errorf("admin kubeconfig: no Kubernetes CA was given: %w", domain.ErrInvalidArgument)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("admin kubeconfig: %w", err)
	}
	for name, data := range map[string][]byte{kubeCACert: caCert, kubeCAKey: caKey} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			return "", fmt.Errorf("admin kubeconfig: %w", err)
		}
	}
	issuer, err := process.NewX509Issuer(process.X509IssuerConfig{APIServerURL: plan.server})
	if err != nil {
		return "", fmt.Errorf("admin kubeconfig: %w", err)
	}
	if err := issuer.Issue(ctx, owner, []domain.CertificateRequest{plan.request}, dir); err != nil {
		return "", fmt.Errorf("admin kubeconfig: %w", err)
	}
	// X509Issuer は、認証局が古ければ作り直す。作り直した認証局の証明書は kube-apiserver が信じないので、断る。
	got, err := os.ReadFile(filepath.Join(dir, kubeCACert))
	if err != nil {
		return "", fmt.Errorf("admin kubeconfig: %w", err)
	}
	if !bytes.Equal(got, caCert) {
		return "", fmt.Errorf("admin kubeconfig: the Kubernetes CA was not usable and was replaced: %w", domain.ErrInvalidArgument)
	}
	return filepath.Join(dir, adminCertificate+".kubeconfig"), nil
}
