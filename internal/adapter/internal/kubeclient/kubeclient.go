// Package kubeclient は、client-go でクラスタの kube-apiserver につなぐ処理をまとめる。kube-apiserver と話す
// 実装（internal/adapter/objecttypesource/kubernetes、objectsubmitter/kubernetes、nodesimulator/kubernetes、
// leaseremover/kubernetes、objectwatcher/kubernetes）が共有する。
//
//   - 接続（Connection）: kubeconfig から作るクライアント。
//   - Audit-ID（audit.go）: 送信ごとに作ってリクエストのヘッダーに付け、kube-apiserver が返したヘッダーの値を結果にする。
//   - 一覧の求め方（discovery.go）: aggregated discovery に 406 を返す古い kube-apiserver では、以前の discovery で求め直す。
//   - リソースの引き当て（resources.go）: 種類を提供するリソースを discovery で引く。
//   - エラーの変換（errors.go）: kube-apiserver のエラーを domain のエラーで包む。
//
// 接続先は、呼ぶたびに kubeconfig のファイルを読んで決める。クラスタはバックエンドより後に起動し、証明書を
// 作り直すと kubeconfig も書き直されるため。中身が前と同じならクライアントを使い回す。
package kubeclient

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

// defaultTimeout は、1回のリクエストの時間の上限のデフォルト。discovery は context を受け取らないので、これで止める。
const defaultTimeout = 30 * time.Second

// Config は、クラスタへの接続の設定。
type Config struct {
	// Kubeconfig は kubeconfig のファイルのパス。呼ぶたびに読む。
	Kubeconfig string
	// Timeout は1回のリクエストの時間の上限。0 なら defaultTimeout。
	Timeout time.Duration
}

// Clients は、1つの kubeconfig から作ったクライアント。
type Clients struct {
	Discovery discovery.DiscoveryInterface
	Dynamic   dynamic.Interface
	// Watch は、時間の上限を付けない dynamic client。watch は長く続くので、Config.Timeout では切らない
	// （internal/adapter/objectwatcher/kubernetes）。
	Watch dynamic.Interface
}

// Connection は、kubeconfig を読み、中身が前と同じならクライアントを使い回す。
type Connection struct {
	cfg Config

	mu      sync.Mutex
	content []byte
	cached  *Clients
}

// NewConnection は Connection を返す。作るだけではクラスタに接続しない。
func NewConnection(cfg Config) (*Connection, error) {
	if cfg.Kubeconfig == "" {
		return nil, errors.New("kubernetes: Config.Kubeconfig is empty")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = defaultTimeout
	}
	return &Connection{cfg: cfg}, nil
}

// Clients は、kubeconfig を読んでクライアントを返す。中身が前と同じなら前のクライアントを返す。
func (c *Connection) Clients() (*Clients, error) {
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

func newClients(restConfig *rest.Config, timeout time.Duration) (*Clients, error) {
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
	return &Clients{Discovery: negotiatedDiscovery{dc}, Dynamic: dyn, Watch: watch}, nil
}
