package fake_test

import (
	"context"
	"fmt"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectwatcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunObjectWatcher(t, func(t *testing.T) contract.ObjectWatcherFixture {
		w := fake.New(nil)
		var n atomic.Int64
		return contract.ObjectWatcherFixture{
			Watcher:   w,
			Namespace: "watched",
			Other:     "other",
			Create: func(_ context.Context, namespace, name string) (string, error) {
				uid := "uid-" + strconv.FormatInt(n.Add(1), 10)
				w.Change(domain.ObjectRef{Namespace: namespace, Name: name, UID: uid})
				return uid, nil
			},
		}
	})
}

func ExampleWatcher_Change() {
	w := fake.New(nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes, _ := w.WatchChanges(ctx, "default")
	w.Change(domain.ObjectRef{Namespace: "default", Name: "web"})
	fmt.Println((<-changes).Object.Name)
	// Output: web
}
