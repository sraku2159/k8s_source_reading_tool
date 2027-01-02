//go:build integration

package main

// 本物の docker で、共有ボリュームの記録を、手元のディレクトリにコピーするテスト。動かし方:
//
//	KAIDOKU_DOCKER=docker go test -tags integration -count=1 -run TestPrepareRecordsWithDocker -v ./cmd/kaidoku-dev
//
// KAIDOKU_DOCKER は docker の CLI のパス。なければ skip する。組の名前を変えるので、ふだんの kaidoku のコンテナとボリュームには触らない。

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/recordscopy"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestPrepareRecordsWithDocker(t *testing.T) {
	docker := os.Getenv("KAIDOKU_DOCKER")
	if docker == "" {
		t.Skip("set KAIDOKU_DOCKER to run the integration test")
	}
	run := func(name string, env []string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}

	// 動かし続けるだけのプログラムと kaidoku-dev だけのイメージ。ほかのイメージを取りに行かない。
	const image = "kaidoku-records-test:local"
	files := t.TempDir()
	linux := []string{"CGO_ENABLED=0", "GOOS=linux"}
	run("go", linux, "build", "-o", filepath.Join(files, "kaidoku-dev"), ".")
	wait := filepath.Join(files, "wait.go")
	if err := os.WriteFile(wait, []byte("package main\n\nimport \"time\"\n\nfunc main() { time.Sleep(time.Hour) }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("go", linux, "build", "-o", filepath.Join(files, "wait"), wait)
	if err := os.WriteFile(filepath.Join(files, "Dockerfile"), []byte("FROM scratch\nCOPY kaidoku-dev "+kaidokuBinary+"\nCOPY wait /wait\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(docker, nil, "build", "--tag", image, files)

	def, err := phase1Definition([]domain.ComponentName{componentbuiltin.Etcd}, phase1Images{Component: image, Build: image, Backend: image})
	if err != nil {
		t.Fatal(err)
	}
	def.Name, def.UIPort = "kaidoku-records-test", 18082
	set, _, err := backendOf(def)
	if err != nil {
		t.Fatal(err)
	}
	env, err := container.New(container.Config{
		Docker: docker, WriteCredentials: agentrpc.WriteCredentials,
		Command: func(domain.BoxSet, domain.Box) []string { return []string{"/wait"} },
	})
	if err != nil {
		t.Fatal(err)
	}
	clean := func() {
		if err := env.Destroy(t.Context(), set, domain.DestroyWithData); err != nil {
			t.Errorf("clean up: %v", err)
		}
	}
	clean()
	defer func() {
		clean()
		run(docker, nil, "image", "rm", image)
	}()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatal(err)
	}
	backend := set.Name + "-" + backendBox
	running := func() string {
		return run(docker, nil, "container", "inspect", "--format", "{{.State.Running}}", backend)
	}

	seed := t.TempDir()
	goal := filepath.Join(seed, "backend", "goals", "g1", "goal.json")
	if err := os.MkdirAll(filepath.Dir(goal), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goal, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(seed, "backend", "traces", "link")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", link); err != nil {
		t.Fatal(err)
	}
	run(docker, nil, "container", "cp", seed+"/.", backend+":"+sharedDir)

	// コピーできないものがあると、手元に何も残さず、止めたバックエンドを動かし直す。
	mac := t.TempDir()
	choice := recordsChoice{dir: mac}
	var out strings.Builder
	if err := prepareRecords(t.Context(), choice, env, def, &out); err == nil || !strings.Contains(err.Error(), "いままでの記録をそのまま使います") {
		t.Errorf("prepareRecords with a broken record = %v, want it refused", err)
	}
	if left, err := os.ReadDir(mac); err != nil || len(left) != 0 {
		t.Errorf("%s has %v, %v after the failure, want nothing", mac, left, err)
	}
	if got := running(); got != "true" {
		t.Errorf("the backend is running = %s after the failure, want true", got)
	}

	// 途中で取り消すと、コンテナを残さずに戻る。
	ctx, cancel := context.WithCancel(t.Context())
	task := set.Name + "-waiting"
	stopped := make(chan error, 1)
	go func() {
		_, err := env.Run(ctx, set, container.Task{Name: "waiting", Image: image, HostDir: container.HostDir{Source: mac, Path: recordsMount}, Command: []string{"/wait"}})
		stopped <- err
	}()
	names := func() string {
		return run(docker, nil, "container", "ls", "--all", "--filter", "name="+task, "--format", "{{.State}}")
	}
	for deadline := time.Now().Add(time.Minute); names() != "running"; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("the task container did not start: %v", <-stopped)
		}
	}
	cancel()
	if err := <-stopped; err == nil {
		t.Error("the canceled task succeeded, want an error")
	}
	if got := names(); got != "" {
		t.Errorf("the task container is %s after the cancel, want it removed", got)
	}

	// コピーできないものをなくして、もう一度。
	if err := env.Destroy(t.Context(), set, domain.DestroyWithData); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	run(docker, nil, "container", "cp", seed+"/.", backend+":"+sharedDir)
	if err := prepareRecords(t.Context(), choice, env, def, &out); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(mac, recordscopy.Dir, "goals", "g1", "goal.json")); err != nil || string(data) != "{}" {
		t.Errorf("the copied goal = %q, %v", data, err)
	}
	if got := running(); got != "false" {
		t.Errorf("the backend is running = %s while it is recreated, want false", got)
	}
	if !strings.Contains(out.String(), "ゴール: 1 件") {
		t.Errorf("output = %q, want the number of goals", out.String())
	}
}
