// Package builtin は port.ComponentCatalog の本物の実装。フェーズ1のコントロールプレーン（etcd、kube-apiserver、
// kube-controller-manager、kube-scheduler）を定義する。
//
// # 起動の引数
//
// 起動の引数は、Kubernetes v1.36.0 の hack/local-up-cluster.sh（START_MODE=nokubelet,nokubeproxy）が
// 起動するときの引数を出発点にし（docs/decisions/0001-tech-stack.md の「決めたこと」の6）、次のように変える。
//
//   - 証明書は、local-up-cluster.sh が分けて作る CA（client-ca、server-ca、request-header-ca）を、
//     componentruntime/process の X509Issuer が作る1つの CA（{{certs}}/ca.crt）にまとめる。ファイルの名前は
//     process のパッケージの doc の「証明書」に従う（<Name>.crt、<Name>.key、<Name>.kubeconfig）。
//   - サービスアカウントのトークンの署名の鍵は、openssl で作る RSA の鍵の代わりに、証明書 service-account の
//     ECDSA の鍵を使う（kube-apiserver の --service-account-signing-key-file は ES256 に対応する）。
//   - 要件の「デフォルトの設定で起動」に合わせ、つながりに要らない設定（--v、--leader-elect=false、
//     --enable-admission-plugins、監査のログ、--feature-gates など）は付けない。設定値は、process が
//     ひな形の後ろに足す。kube-scheduler は設定ファイル（--config）の代わりに --kubeconfig で接続先を渡す。
//   - kubelet を起動しないので、kube-apiserver の kubelet 向けのクライアントの証明書は付けない。
//   - 待ち受けとつなぎ先のアドレスは、127.0.0.1 を直に書かずに process のひな形（{{bind}}、{{advertise}}、
//     {{host:<コンポーネント>}}）で書き、コンポーネントを箱に分けても同じ定義を使えるようにする（#240）。
//     既定の値はどれも 127.0.0.1 で、1つのマシンでは local-up-cluster.sh と同じアドレスになる。準備の確認
//     （ReadyURL）は、そのコンポーネントの箱の中から 127.0.0.1 で確かめる。
//
// etcd は local-up-cluster.sh と同じく http で待ち受ける。kube-controller-manager と kube-scheduler の
// 待ち受けには X509Issuer の CA が署名した証明書を渡し、準備の確認（https の ReadyURL）をその CA で確かめられる
// ようにする。
package builtin

import (
	"context"
	"fmt"
	"slices"

	etcdbuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	kubebuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	sourcebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前。
const Name = "builtin"

// コンポーネントの名前。
const (
	Etcd                  domain.ComponentName = "etcd"
	KubeAPIServer         domain.ComponentName = "kube-apiserver"
	KubeControllerManager domain.ComponentName = "kube-controller-manager"
	KubeScheduler         domain.ComponentName = "kube-scheduler"
)

const (
	// etcdURL は、ほかのコンポーネントが etcd につなぐ URL（hack/lib/etcd.sh の ETCD_HOST と ETCD_PORT）。
	// ホストは componentruntime/process のひな形で、1つのマシンでは 127.0.0.1、箱に分けたときは etcd の箱の名前。
	etcdURL = "http://{{host:etcd}}:2379"
	// etcdListenURL は etcd の待ち受け、etcdReadyURL は etcd の箱の中から準備を確かめる URL。
	etcdListenURL = "http://{{bind}}:2379"
	etcdReadyURL  = "http://127.0.0.1:2379/health"
	// serviceClusterIPRange は local-up-cluster.sh の SERVICE_CLUSTER_IP_RANGE の既定。
	// firstServiceIP はその最初のアドレスで、kubernetes の Service の ClusterIP になる。
	serviceClusterIPRange = "10.0.0.0/24"
	firstServiceIP        = "10.0.0.1"
)

// Catalog は port.ComponentCatalog の実装。
type Catalog struct {
	defs []domain.ComponentDefinition
}

var _ port.ComponentCatalog = (*Catalog)(nil)

// New は defs を返す Catalog を作る。ふつうは ControlPlane() を渡す。試験用のコンポーネントは、定義を1つ
// 足して渡すだけで組み込める（ビルドの方法と証明書は、定義の Builder と Certificates で選ぶ）。
// defs が domain.ValidateCatalog を通らなければ error を返す。ソースの定義との組み合わせは、組み立てる側と
// usecase.Cluster が domain.ValidateSources で確かめる。
func New(defs ...domain.ComponentDefinition) (*Catalog, error) {
	if err := domain.ValidateCatalog(defs); err != nil {
		return nil, err
	}
	return &Catalog{defs: slices.Clone(defs)}, nil
}

// List は port.ComponentCatalog を満たす。
func (c *Catalog) List(context.Context) ([]domain.ComponentDefinition, error) {
	return slices.Clone(c.defs), nil
}

// Get は port.ComponentCatalog を満たす。
func (c *Catalog) Get(_ context.Context, name domain.ComponentName) (domain.ComponentDefinition, error) {
	for _, d := range c.defs {
		if d.Name == name {
			return d, nil
		}
	}
	return domain.ComponentDefinition{}, fmt.Errorf("builtin catalog: component %q: %w", name, domain.ErrNotFound)
}

// 複数のコンポーネントが頼む証明書。X509Issuer は内容の違う要求で書き直すので、同じ名前の要求は1か所で決める。
var (
	// serviceAccountKey は、サービスアカウントのトークンの署名の鍵（kube-apiserver が署名と検証に、
	// kube-controller-manager が署名に使う）。証明書そのものは使わない。
	serviceAccountKey = domain.CertificateRequest{Name: "service-account", CommonName: "service-account", Usage: domain.CertificateServer}
)

// ControlPlane は、フェーズ1のコントロールプレーンの定義を返す。起動の順番は etcd、kube-apiserver、
// kube-controller-manager と kube-scheduler（local-up-cluster.sh と同じ）。
func ControlPlane() []domain.ComponentDefinition {
	return []domain.ComponentDefinition{etcd(), kubeAPIServer(), kubeControllerManager(), kubeScheduler()}
}

func etcd() domain.ComponentDefinition {
	return domain.ComponentDefinition{
		Name:        Etcd,
		Source:      sourcebuiltin.SourceEtcd,
		Builder:     etcdbuilder.Name,
		BuildTarget: etcdbuilder.Target,
		Args: []string{
			"--data-dir={{data}}",
			"--listen-client-urls=" + etcdListenURL,
			"--advertise-client-urls=" + etcdURL,
		},
		ReadyURL: etcdReadyURL,
	}
}

func kubeAPIServer() domain.ComponentDefinition {
	return domain.ComponentDefinition{
		Name:        KubeAPIServer,
		Source:      sourcebuiltin.SourceKubernetes,
		Builder:     kubebuilder.Name,
		BuildTarget: "cmd/kube-apiserver",
		Args: []string{
			"--etcd-servers=" + etcdURL,
			"--bind-address={{bind}}",
			"--advertise-address={{advertise}}",
			"--secure-port=6443",
			"--authorization-mode=Node,RBAC",
			"--allow-privileged=true",
			"--service-cluster-ip-range=" + serviceClusterIPRange,
			"--client-ca-file={{certs}}/ca.crt",
			"--tls-cert-file={{certs}}/kube-apiserver.crt",
			"--tls-private-key-file={{certs}}/kube-apiserver.key",
			"--service-account-issuer=https://kubernetes.default.svc",
			"--service-account-key-file={{certs}}/service-account.key",
			"--service-account-signing-key-file={{certs}}/service-account.key",
			"--requestheader-client-ca-file={{certs}}/ca.crt",
			"--requestheader-allowed-names=system:auth-proxy",
			"--requestheader-username-headers=X-Remote-User",
			"--requestheader-group-headers=X-Remote-Group",
			"--requestheader-extra-headers-prefix=X-Remote-Extra-",
			"--proxy-client-cert-file={{certs}}/auth-proxy.crt",
			"--proxy-client-key-file={{certs}}/auth-proxy.key",
		},
		DependsOn: []domain.ComponentName{Etcd},
		ReadyURL:  "https://127.0.0.1:6443/readyz",
		Certificates: []domain.CertificateRequest{
			{
				Name:        "kube-apiserver",
				CommonName:  "kube-apiserver",
				DNSNames:    []string{"kubernetes", "kubernetes.default", "kubernetes.default.svc", "kubernetes.default.svc.cluster.local", "localhost", "{{host:kube-apiserver}}"},
				IPAddresses: []string{"127.0.0.1", firstServiceIP},
				Usage:       domain.CertificateServer,
			},
			serviceAccountKey,
			{Name: "auth-proxy", CommonName: "system:auth-proxy", Usage: domain.CertificateClient},
			// admin.kubeconfig は、執筆者の kubectl とオブジェクトの送信が使う。
			{Name: "admin", CommonName: "system:admin", Organizations: []string{"system:masters"}, Usage: domain.CertificateClient},
		},
		Connections: []domain.Connection{{To: Etcd, Label: "storage"}},
		ProbeSet:    string(KubeAPIServer),
	}
}

func kubeControllerManager() domain.ComponentDefinition {
	return domain.ComponentDefinition{
		Name:        KubeControllerManager,
		Source:      sourcebuiltin.SourceKubernetes,
		Builder:     kubebuilder.Name,
		BuildTarget: "cmd/kube-controller-manager",
		Args: append(controlLoopArgs(KubeControllerManager, 10257),
			"--service-account-private-key-file={{certs}}/service-account.key",
			"--use-service-account-credentials=true",
			"--root-ca-file={{certs}}/ca.crt",
			"--cluster-signing-cert-file={{certs}}/ca.crt",
			"--cluster-signing-key-file={{certs}}/ca.key",
			"--service-cluster-ip-range="+serviceClusterIPRange,
		),
		DependsOn:    []domain.ComponentName{KubeAPIServer},
		ReadyURL:     "https://127.0.0.1:10257/healthz",
		Certificates: append(controlLoopCertificates(KubeControllerManager), serviceAccountKey),
		Connections:  []domain.Connection{{To: KubeAPIServer, Label: "watch"}},
		ProbeSet:     string(KubeControllerManager),
		// kube-controller-manager は終わるときに "leaderelection lost"（v1.36 では "leaderelection lost/stopped"）を出す。
		LeaderElection: controlLoopLeaderElection(KubeControllerManager),
	}
}

func kubeScheduler() domain.ComponentDefinition {
	return domain.ComponentDefinition{
		Name:         KubeScheduler,
		Source:       sourcebuiltin.SourceKubernetes,
		Builder:      kubebuilder.Name,
		BuildTarget:  "cmd/kube-scheduler",
		Args:         controlLoopArgs(KubeScheduler, 10259),
		DependsOn:    []domain.ComponentName{KubeAPIServer},
		ReadyURL:     "https://127.0.0.1:10259/healthz",
		Certificates: controlLoopCertificates(KubeScheduler),
		Connections:  []domain.Connection{{To: KubeAPIServer, Label: "watch"}},
		ProbeSet:     string(KubeScheduler),
		// kube-scheduler は終わるときに "Leaderelection lost" を出す。
		LeaderElection: controlLoopLeaderElection(KubeScheduler),
	}
}

// controlLoopLeaderElection は、kube-controller-manager と kube-scheduler の leader election の情報を返す。
// どちらも既定では kube-system に自分の名前の Lease を取る（--leader-elect-resource-namespace と
// --leader-elect-resource-name の既定）。終わるときのログは版で少し違うので、共通の部分で見分ける
// （docs/experiments/0005-breakpoint-lease.md の実機の結果）。
func controlLoopLeaderElection(name domain.ComponentName) *domain.LeaderElection {
	return &domain.LeaderElection{
		Lease:   domain.LeaseRef{Namespace: "kube-system", Name: string(name)},
		LostLog: "leaderelection lost",
	}
}

// controlLoopArgs は、kube-controller-manager と kube-scheduler に共通の引数を返す。kube-apiserver への接続と
// 委譲の認証、認可に <name>.kubeconfig を使い、port で待ち受ける（local-up-cluster.sh と同じ）。
func controlLoopArgs(name domain.ComponentName, port int) []string {
	kubeconfig := "{{certs}}/" + string(name) + ".kubeconfig"
	return []string{
		"--kubeconfig=" + kubeconfig,
		"--authentication-kubeconfig=" + kubeconfig,
		"--authorization-kubeconfig=" + kubeconfig,
		"--bind-address={{bind}}",
		fmt.Sprintf("--secure-port=%d", port),
		"--tls-cert-file={{certs}}/" + string(name) + "-serving.crt",
		"--tls-private-key-file={{certs}}/" + string(name) + "-serving.key",
	}
}

// controlLoopCertificates は、controlLoopArgs が指す証明書を返す。クライアントの証明書の CommonName は、
// RBAC の既定のロールが待つユーザー名（system:kube-controller-manager、system:kube-scheduler）にする。
func controlLoopCertificates(name domain.ComponentName) []domain.CertificateRequest {
	return []domain.CertificateRequest{
		{Name: string(name), CommonName: "system:" + string(name), Usage: domain.CertificateClient},
		{
			Name:        string(name) + "-serving",
			CommonName:  string(name),
			DNSNames:    []string{"localhost", "{{host:" + string(name) + "}}"},
			IPAddresses: []string{"127.0.0.1"},
			Usage:       domain.CertificateServer,
		},
	}
}
