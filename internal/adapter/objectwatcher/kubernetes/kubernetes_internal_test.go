package kubernetes

import (
	"context"
	"slices"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// resourceLists は、決まったリソースの種類を返す preferredResources。
type resourceLists []*metav1.APIResourceList

func (r resourceLists) ServerPreferredResources() ([]*metav1.APIResourceList, error) { return r, nil }

// TestWatchableResources は、list と watch のできる種類だけを、namespace のありなしと Event、Endpoints の除外を守って
// 選ぶことを確かめる。
func TestWatchableResources(t *testing.T) {
	watchable := []string{"get", "list", "watch", "create"}
	dc := resourceLists{
		{GroupVersion: "v1", APIResources: []metav1.APIResource{
			{Name: "pods", Namespaced: true, Verbs: watchable},
			{Name: "pods/status", Namespaced: true, Verbs: watchable},
			{Name: "events", Namespaced: true, Verbs: watchable},
			{Name: "endpoints", Namespaced: true, Verbs: watchable},
			{Name: "nodes", Namespaced: false, Verbs: watchable},
			{Name: "bindings", Namespaced: true, Verbs: []string{"create"}},
		}},
		{GroupVersion: "apps/v1", APIResources: []metav1.APIResource{
			{Name: "deployments", Namespaced: true, Verbs: watchable},
		}},
		{GroupVersion: "events.k8s.io/v1", APIResources: []metav1.APIResource{
			{Name: "events", Namespaced: true, Verbs: watchable},
		}},
	}
	names := func(gvrs []schema.GroupVersionResource) []string {
		var out []string
		for _, g := range gvrs {
			out = append(out, g.GroupResource().String())
		}
		slices.Sort(out)
		return out
	}
	got, err := watchableResources(dc, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"deployments.apps", "pods"}; !slices.Equal(names(got), want) {
		t.Errorf("namespaced resources = %v, want %v", names(got), want)
	}
	got, err = watchableResources(dc, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"deployments.apps", "nodes", "pods"}; !slices.Equal(names(got), want) {
		t.Errorf("all resources = %v, want %v", names(got), want)
	}
}

// TestForwardChanges は、watch のイベントを名前、UID、所有者の UID と受け取った時刻にし、bookmark を飛ばし、
// エラーが届いたら止まることを確かめる。
func TestForwardChanges(t *testing.T) {
	at := time.Date(2026, 12, 13, 22, 0, 0, 0, time.UTC)
	pod := &unstructured.Unstructured{}
	pod.SetNamespace("default")
	pod.SetName("web-5d8f7-abcde")
	pod.SetUID(types.UID("pod-uid"))
	isController := true
	pod.SetOwnerReferences([]metav1.OwnerReference{
		{UID: "other-uid"},
		{UID: "rs-uid", Controller: &isController},
	})

	events := make(chan watch.Event, 4)
	events <- watch.Event{Type: watch.Bookmark, Object: &unstructured.Unstructured{}}
	events <- watch.Event{Type: watch.Modified, Object: pod}
	events <- watch.Event{Type: watch.Error, Object: &metav1.Status{}}
	events <- watch.Event{Type: watch.Added, Object: pod}
	out := make(chan domain.ObjectChange, 4)
	forwardChanges(context.Background(), events, out, func() time.Time { return at })
	close(out)

	var got []domain.ObjectChange
	for c := range out {
		got = append(got, c)
	}
	want := []domain.ObjectChange{{
		Object: domain.ObjectRef{Namespace: "default", Name: "web-5d8f7-abcde", UID: "pod-uid", OwnerUID: "rs-uid"},
		At:     at,
	}}
	if !slices.Equal(got, want) {
		t.Errorf("forwarded %+v, want %+v", got, want)
	}
}
