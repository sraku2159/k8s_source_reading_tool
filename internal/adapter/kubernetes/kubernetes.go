// Package kubernetes は、client-go でクラスタの kube-apiserver と話す実装。
// port.ObjectTypeSource（オブジェクトの種類、フィールドの木、テンプレート）と port.ObjectSubmitter（作成、更新、削除）と
// port.NodeSimulator（kubelet の代わりの Node の模擬、nodes.go）と port.ObjectWatcher（オブジェクトの変更の受け取り、
// watcher.go）を実装する。どれもクラスタへの接続（kubeconfig から
// 作るクライアント）を共有するので、同じパッケージに置く（internal/adapter/delve と同じ形）。client-go に依存するのはこのパッケージだけにする。
//
//   - 種類の一覧は discovery で取る。サブリソースを除き、create できるリソースの種類を、提供されているすべての
//     版について並べる。CRD で足した種類も同じように並ぶ。
//   - フィールドの木は OpenAPI v3（/openapi/v3）の、その group と version の文書から作る。$ref と allOf をたどり、
//     自分を含む型（CRD の JSONSchemaProps など）は、同じ型が祖先にあればそこで止める。
//   - テンプレートは、フィールドの木の必須のフィールドから作る。Deployment のようにそれでは送れない種類には、
//     組み込みの例を使う（template.go）。
//   - 送信は dynamic client で行う。作成は POST、更新は PUT、削除は DELETE。Audit-ID は送信ごとに作って
//     リクエストのヘッダーに付け、kube-apiserver が返したヘッダーの値を結果にする（audit.go）。
//
// 接続先は、呼ぶたびに kubeconfig のファイルを読んで決める。クラスタはバックエンドより後に起動し、証明書を
// 作り直すと kubeconfig も書き直されるため。中身が前と同じならクライアントを使い回す。
package kubernetes

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Name は登録名。
const Name = "kubernetes"

// defaultTimeout は、1回のリクエストの時間の上限の既定。discovery は context を受け取らないので、これで止める。
const defaultTimeout = 30 * time.Second

// Config は、クラスタへの接続の設定。
type Config struct {
	// Kubeconfig は kubeconfig のファイルのパス。呼ぶたびに読む。
	Kubeconfig string
	// Timeout は1回のリクエストの時間の上限。0 なら defaultTimeout。
	Timeout time.Duration
}

// clients は、1つの kubeconfig から作ったクライアント。
type clients struct {
	discovery discovery.DiscoveryInterface
	dynamic   dynamic.Interface
	// watch は、時間の上限を付けない dynamic client。watch は長く続くので、Config.Timeout では切らない（watcher.go）。
	watch dynamic.Interface
}

// connection は、kubeconfig を読み、中身が前と同じならクライアントを使い回す。
type connection struct {
	cfg Config

	mu      sync.Mutex
	content []byte
	cached  *clients
}

func newConnection(cfg Config) (*connection, error) {
	if cfg.Kubeconfig == "" {
		return nil, errors.New("kubernetes: Config.Kubeconfig is empty")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = defaultTimeout
	}
	return &connection{cfg: cfg}, nil
}

func (c *connection) clients() (*clients, error) {
	content, err := os.ReadFile(c.cfg.Kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: read kubeconfig (is the cluster started?): %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cached != nil && bytes.Equal(content, c.content) {
		return c.cached, nil
	}
	restConfig, err := clientcmd.RESTConfigFromKubeConfig(content)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: parse kubeconfig %s: %w", c.cfg.Kubeconfig, err)
	}
	cl, err := newClients(restConfig, c.cfg.Timeout)
	if err != nil {
		return nil, err
	}
	c.content, c.cached = content, cl
	return cl, nil
}

func newClients(restConfig *rest.Config, timeout time.Duration) (*clients, error) {
	restConfig = rest.CopyConfig(restConfig)
	restConfig.Timeout = timeout
	restConfig.UserAgent = "kaidoku-dev"
	restConfig.Wrap(wrapAudit)
	dc, err := discovery.NewDiscoveryClientForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: discovery client: %w", err)
	}
	dyn, err := dynamic.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: dynamic client: %w", err)
	}
	watchConfig := rest.CopyConfig(restConfig)
	watchConfig.Timeout = 0
	watch, err := dynamic.NewForConfig(watchConfig)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: dynamic client for watch: %w", err)
	}
	return &clients{discovery: dc, dynamic: dyn, watch: watch}, nil
}
