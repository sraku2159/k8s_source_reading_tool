//go:build integration

// このテストは、本物の docker 互換のランタイムでコンテナ、volume、ネットワークを作って消す。通常の go test
// （mise run test）では動かない。
//
// 動かし方（docker が動いていて、ubuntu:24.04 を取れること）:
//
//	KAIDOKU_DOCKER=docker go test -tags integration -count=1 -v ./internal/adapter/environment/container/
//
// KAIDOKU_DOCKER は docker の CLI のパス（sudo が要る環境では、sudo docker を呼ぶスクリプトでもよい）。なければ skip する。
// 作るものの名前は kaidoku-contract-container で始まり、テストの最初と最後に消す。ホストに tracefs
// （/sys/kernel/tracing）がなければ、eBPF の権限のコンテナは作らない。
package container_test

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const integrationImage = "ubuntu:24.04"

func TestContractWithDocker(t *testing.T) {
	docker := os.Getenv("KAIDOKU_DOCKER")
	if docker == "" {
		t.Skip("set KAIDOKU_DOCKER to run the integration test")
	}
	sleep := func(domain.BoxSet, domain.Box) []string { return []string{"sleep", "infinity"} }
	env, err := container.New(container.Config{Docker: docker, Command: sleep, WriteCredentials: writeCredentials})
	if err != nil {
		t.Fatal(err)
	}
	set := testSet()
	set.Name = "kaidoku-contract-container"
	set.UIPort = 18080
	set.Boxes = slices.Clone(set.Boxes)
	set.Boxes[1].HostPorts = []int{18081} // ほかで使われにくい番号
	for i := range set.Boxes {
		set.Boxes[i].Image = integrationImage
		set.Boxes[i].CPUs, set.Boxes[i].MemoryMiB = 0, 0
		if _, err := os.Stat("/sys/kernel/tracing/uprobe_events"); err != nil {
			set.Boxes[i].Permissions = slices.DeleteFunc(set.Boxes[i].Permissions, func(p domain.Permission) bool { return p == domain.PermissionEBPF })
		}
	}
	if err := env.Destroy(context.Background(), set, domain.DestroyWithData); err != nil {
		t.Fatalf("clean up before the test: %v", err)
	}
	changed := set
	changed.Boxes = slices.Clone(set.Boxes)
	changed.Boxes[1].MemoryMiB = 256

	contract.RunEnvironment(t, func(*testing.T) contract.EnvironmentFixture {
		return contract.EnvironmentFixture{Environment: env, Set: set, Changed: changed}
	})

	// 契約テストの最後の Recreate で作り直したコンテナで、証明書と鍵がそのコンテナにだけ置かれたことを確かめる。
	t.Run("CredentialsInTheBox", func(t *testing.T) {
		if _, err := env.Create(t.Context(), set); err != nil {
			t.Fatalf("Create: %v", err)
		}
		t.Cleanup(func() { _ = env.Destroy(context.Background(), set, domain.DestroyWithData) })
		out, err := runDocker(t, docker, "container", "exec", set.Name+"-etcd-0", "cat", container.CredentialsDir+"/agent.key")
		if err != nil || strings.TrimSpace(out) != "etcd-key" {
			t.Errorf("agent.key in etcd-0 = %q, %v, want its own key", out, err)
		}
		out, err = runDocker(t, docker, "container", "exec", set.Name+"-etcd-0", "stat", "-c", "%U %a", container.CredentialsDir+"/agent.key")
		if err != nil || strings.TrimSpace(out) != "root 600" {
			t.Errorf("agent.key in etcd-0 is %q, %v, want owned by root with mode 600", out, err)
		}

		// 同じ組でもう一度 Create しても、動いているコンテナを起動し直さない（Issue #443）。
		startedAt := func() string {
			out, err := runDocker(t, docker, "container", "inspect", "--format", "{{.State.StartedAt}}", set.Name+"-etcd-0")
			if err != nil {
				t.Fatalf("inspect etcd-0: %v: %s", err, out)
			}
			return strings.TrimSpace(out)
		}
		before := startedAt()
		if _, err := env.Create(t.Context(), set); err != nil {
			t.Fatalf("second Create: %v", err)
		}
		if after := startedAt(); after != before {
			t.Errorf("etcd-0 was started again by the second Create: started at %s, then %s", before, after)
		}
	})
}

func runDocker(t *testing.T, docker string, args ...string) (string, error) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), docker, args...).CombinedOutput()
	return string(out), err
}
