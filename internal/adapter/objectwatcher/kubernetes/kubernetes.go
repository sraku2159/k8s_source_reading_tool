// Package kubernetes は、port.ObjectWatcher を client-go の watch で実装する。クラスタへの接続は
// internal/adapter/internal/kubeclient と共有する。
package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "kubernetes"

// Config は、クラスタへの接続の設定。
type Config = kubeclient.Config

// ObjectWatcher は port.ObjectWatcher の実装。
//
// discovery で、list と watch のできるリソースの種類を、group ごとに優先されるバージョンだけ選ぶ（同じオブジェクトの変更を
// バージョンの数だけ受け取らないため）。namespace を指定したときは namespace のある種類だけ、空のときは namespace の
// ない種類も選ぶ。変更を記録するためのオブジェクト（core と events.k8s.io の Event）と、EndpointSlice と同じものを
// 古い形で表す core の Endpoints（v1.33 から非推奨で、watch するたびに警告が出る）は除く。
//
// 種類ごとに、件数を1件に絞った list で今の resourceVersion を取り、そこから watch する。resourceVersion を付けない
// watch は、今あるオブジェクトを作成として流し直すので使わない。どの watch も始まってから返る。受け取った時刻は
// この手元の時計で付ける。どれか1つの watch が終わったら（kube-apiserver が時間で切ったときなど）、すべて止めて
// チャネルを閉じる。
type ObjectWatcher struct {
	conn *kubeclient.Connection
	now  func() time.Time
}

var _ port.ObjectWatcher = (*ObjectWatcher)(nil)

// NewObjectWatcher は ObjectWatcher を返す。作るだけではクラスタに接続しない。
func NewObjectWatcher(cfg Config) (*ObjectWatcher, error) {
	conn, err := kubeclient.NewConnection(cfg)
	if err != nil {
		return nil, err
	}
	return &ObjectWatcher{conn: conn, now: time.Now}, nil
}

// watchBuffer は、受け取った変更を溜めておく数。読み手が遅れても、この数までは watch を止めない。
const watchBuffer = 256

// WatchChanges は port.ObjectWatcher を満たす。
func (w *ObjectWatcher) WatchChanges(ctx context.Context, namespace string) (<-chan domain.ObjectChange, error) {
	cl, err := w.conn.Clients()
	if err != nil {
		return nil, err
	}
	gvrs, err := watchableResources(cl.Discovery, namespace != "")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	watchers := make([]watch.Interface, 0, len(gvrs))
	for _, gvr := range gvrs {
		wi, err := startWatch(ctx, cl.Watch.Resource(gvr), namespace)
		if err != nil {
			cancel()
			for _, started := range watchers {
				started.Stop()
			}
			return nil, fmt.Errorf("kubernetes: watch %s: %w", gvr, err)
		}
		watchers = append(watchers, wi)
	}

	out := make(chan domain.ObjectChange, watchBuffer)
	var wg sync.WaitGroup
	for _, wi := range watchers {
		wg.Go(func() {
			defer cancel() // 1つが終われば、すべて止める。
			defer wi.Stop()
			forwardChanges(ctx, wi.ResultChan(), out, w.now)
		})
	}
	go func() {
		wg.Wait()
		cancel()
		close(out)
	}()
	return out, nil
}

// startWatch は、res の今の resourceVersion を取り、そこから watch を始める。
func startWatch(ctx context.Context, res dynamic.NamespaceableResourceInterface, namespace string) (watch.Interface, error) {
	var client dynamic.ResourceInterface = res
	if namespace != "" {
		client = res.Namespace(namespace)
	}
	list, err := client.List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil {
		return nil, err
	}
	return client.Watch(ctx, metav1.ListOptions{ResourceVersion: list.GetResourceVersion()})
}

// forwardChanges は、events を ctx が終わるか events が閉じるかエラーが届くまで読み、オブジェクトの変更を out に送る。
func forwardChanges(ctx context.Context, events <-chan watch.Event, out chan<- domain.ObjectChange, now func() time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-events:
			if !ok || e.Type == watch.Error {
				return
			}
			if e.Type == watch.Bookmark {
				continue
			}
			obj, ok := e.Object.(metav1.Object)
			if !ok {
				continue
			}
			c := domain.ObjectChange{Object: objectRef(obj), At: now()}
			select {
			case out <- c:
			case <-ctx.Done():
				return
			}
		}
	}
}

// objectRef は、オブジェクトの名前空間、名前、UID と、所有者（controller）の UID を返す。
func objectRef(obj metav1.Object) domain.ObjectRef {
	ref := domain.ObjectRef{Namespace: obj.GetNamespace(), Name: obj.GetName(), UID: string(obj.GetUID())}
	if owner := metav1.GetControllerOfNoCopy(obj); owner != nil {
		ref.OwnerUID = string(owner.UID)
	}
	return ref
}

// skippedResources は、オブジェクトの変更としては見ない種類。Event は変更を記録するためのもの、core の Endpoints は
// discovery.k8s.io の EndpointSlice と同じものを古い形で表すもの。
var skippedResources = []schema.GroupResource{
	{Resource: "events"}, {Group: "events.k8s.io", Resource: "events"}, {Resource: "endpoints"},
}

// preferredResources は、group ごとに優先されるバージョンのリソースの種類を返す（discovery.DiscoveryInterface の一部）。
type preferredResources interface {
	ServerPreferredResources() ([]*metav1.APIResourceList, error)
}

// watchableResources は、list と watch のできるリソースの種類を、group ごとに優先されるバージョンで返す。namespaced なら
// namespace のある種類だけを返す。一部の group の discovery に失敗しても、取れた種類は返す。
func watchableResources(dc preferredResources, namespaced bool) ([]schema.GroupVersionResource, error) {
	lists, err := dc.ServerPreferredResources()
	if err != nil && !discovery.IsGroupDiscoveryFailedError(err) {
		return nil, fmt.Errorf("kubernetes: discover resources: %w", err)
	}
	var gvrs []schema.GroupVersionResource
	for _, l := range lists {
		gv, perr := schema.ParseGroupVersion(l.GroupVersion)
		if perr != nil {
			continue
		}
		for _, r := range l.APIResources {
			switch {
			case strings.Contains(r.Name, "/"),
				namespaced && !r.Namespaced,
				!slices.Contains(r.Verbs, "list") || !slices.Contains(r.Verbs, "watch"),
				slices.Contains(skippedResources, schema.GroupResource{Group: gv.Group, Resource: r.Name}):
				continue
			}
			gvrs = append(gvrs, gv.WithResource(r.Name))
		}
	}
	if len(gvrs) == 0 {
		return nil, errors.Join(errors.New("kubernetes: no resource can be watched"), err)
	}
	return gvrs, nil
}
