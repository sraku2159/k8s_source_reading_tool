package contract

import (
	"context"
	"maps"
	"net"
	"slices"
	"strconv"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// EnvironmentFixture は Environment（Box の提供者）の契約テストの入力。
// Box の作成は時間がかかるので、テストは1つの組を作ってから順に確かめる。
type EnvironmentFixture struct {
	Environment port.Environment
	// Set は、実装が作れる Box の組。UIPort を持つ（バックエンドの Box を含む）組にする。テストのあとで削除する。
	// Box.HostPorts を扱える実装では、少なくとも1つの Box に HostPorts を持たせる。
	Set domain.BoxSet
	// Changed は、Set と同じ名前の Box の定義を変えた組（イメージ、OS のバージョン、上限など）。Set の Box が残っているときの
	// Create が Box を作り直すこと（RefusesChanged なら domain.ErrAlreadyExists になること）を確かめる。実装が定義の
	// 違いを見分けられないなら空にする。
	Changed domain.BoxSet
	// RefusesChanged は、実装が Box を作り直せない（中のデータが Box と一緒に消える）ので、定義が変わった Box の Create を
	// domain.ErrAlreadyExists で断るとき true にする。
	RefusesChanged bool
}

// RunEnvironment は Environment の契約テスト。
func RunEnvironment(t *testing.T, newFixture func(t *testing.T) EnvironmentFixture) {
	f := newFixture(t)
	env, set := f.Environment, f.Set
	if len(set.Boxes) == 0 || set.UIPort == 0 {
		t.Fatal("fixture: Set needs boxes and a UI port")
	}
	ctx := testContext(t)
	t.Cleanup(func() { _ = env.Destroy(context.Background(), set, domain.DestroyWithData) })

	names := make([]string, len(set.Boxes))
	for i, b := range set.Boxes {
		names[i] = b.Name
	}
	expectStates := func(t *testing.T, want domain.BoxState, what string) {
		t.Helper()
		st, err := env.Status(ctx, set)
		must(t, err, what)
		if got := slices.Sorted(maps.Keys(st)); !slices.Equal(got, slices.Sorted(slices.Values(names))) {
			t.Fatalf("%s: states for boxes %q, want %q", what, got, names)
		}
		for name, s := range st {
			if s != want {
				t.Errorf("%s: box %q is %q, want %q", what, name, s, want)
			}
		}
	}
	create := func(t *testing.T, what string) domain.Endpoints {
		t.Helper()
		ep, err := env.Create(ctx, set)
		must(t, err, what)
		if got := slices.Sorted(maps.Keys(ep.Agents)); !slices.Equal(got, slices.Sorted(slices.Values(names))) {
			t.Errorf("%s: agent endpoints for boxes %q, want %q", what, got, names)
		}
		for name, addr := range ep.Agents {
			if _, _, err := net.SplitHostPort(addr); err != nil {
				t.Errorf("%s: agent endpoint of %q = %q is not host:port: %v", what, name, addr, err)
			}
		}
		host, _, err := net.SplitHostPort(ep.UI)
		if err != nil {
			t.Fatalf("%s: UI = %q is not host:port: %v", what, ep.UI, err)
		}
		// UI と API は localhost だけで待ち受ける（CLAUDE.md の「構造の決まり」）。
		if !isLoopback(host) {
			t.Errorf("%s: UI = %q is not a loopback address", what, ep.UI)
		}
		checkHostPorts(t, what, set, ep)
		return ep
	}

	t.Run("BeforeCreate", func(t *testing.T) {
		expectStates(t, domain.BoxNotCreated, "Status before Create")
	})

	t.Run("RejectUnknownKind", func(t *testing.T) {
		bad := set
		bad.Boxes = slices.Clone(set.Boxes)
		bad.Boxes[0].Kind = "kaidoku-contract-unknown"
		_, err := env.Create(ctx, bad)
		expectErrorIs(t, err, domain.ErrInvalidArgument, "Create with an unknown box kind")
		expectStates(t, domain.BoxNotCreated, "Status after the rejected Create")
	})

	t.Run("Create", func(t *testing.T) {
		first := create(t, "Create")
		second := create(t, "second Create")
		if !maps.Equal(first.Agents, second.Agents) || first.UI != second.UI {
			t.Errorf("second Create = %+v, want the same endpoints as the first %+v", second, first)
		}
		expectStates(t, domain.BoxRunning, "Status after Create")
	})

	t.Run("ChangedDefinition", func(t *testing.T) {
		if len(f.Changed.Boxes) == 0 {
			t.Skip("the fixture has no changed definition")
		}
		_, err := env.Create(ctx, f.Changed)
		if f.RefusesChanged {
			expectErrorIs(t, err, domain.ErrAlreadyExists, "Create with a changed definition")
			expectStates(t, domain.BoxRunning, "Status after the rejected Create")
			return
		}
		must(t, err, "Create with a changed definition")
		// 元の定義に戻すのも、定義が変わった Box の作り直し。
		create(t, "Create with the original definition again")
		expectStates(t, domain.BoxRunning, "Status after going back to the original definition")
	})

	// ボリュームを残して Box だけ消し、同じ定義から作り直せる。
	t.Run("DestroyKeepingData", func(t *testing.T) {
		must(t, env.Destroy(ctx, set, domain.DestroyBoxes), "Destroy keeping the data")
		expectStates(t, domain.BoxNotCreated, "Status after Destroy keeping the data")
		create(t, "Create after Destroy keeping the data")
		expectStates(t, domain.BoxRunning, "Status after recreating on the kept data")
	})

	t.Run("Destroy", func(t *testing.T) {
		must(t, env.Destroy(ctx, set, domain.DestroyWithData), "Destroy")
		expectStates(t, domain.BoxNotCreated, "Status after Destroy")
		must(t, env.Destroy(ctx, set, domain.DestroyWithData), "second Destroy")
	})

	// 削除したあと、同じ定義から作り直せる（要件の「作ったコンテナと保存したデータを削除し、同じ定義から作り直す」）。
	t.Run("Recreate", func(t *testing.T) {
		create(t, "Create after Destroy")
		expectStates(t, domain.BoxRunning, "Status after recreating")
	})
}

// isLoopback は、host が localhost かループバックの IP アドレスかを返す。
func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// checkHostPorts は、ep.HostPorts が set の Box の HostPorts をちょうど含み、どれもループバックの同じ番号の
// ポートであることを確かめる。
func checkHostPorts(t *testing.T, what string, set domain.BoxSet, ep domain.Endpoints) {
	t.Helper()
	var want []int
	for _, b := range set.Boxes {
		want = append(want, b.HostPorts...)
	}
	if got := slices.Sorted(maps.Keys(ep.HostPorts)); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		t.Errorf("%s: host ports %v, want %v", what, got, want)
	}
	for p, addr := range ep.HostPorts {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || !isLoopback(host) || port != strconv.Itoa(p) {
			t.Errorf("%s: host port %d = %q, want a loopback address with the same port", what, p, addr)
		}
	}
}
