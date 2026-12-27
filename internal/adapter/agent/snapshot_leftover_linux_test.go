package agent_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// dumpingAgentEnv に「gcore のコマンド:pid:コアダンプのパス」があれば、テストのバイナリは、ダンプを1つ取るプロセスになる（途中で強制終了
// するエージェントの代わり）。
const dumpingAgentEnv = "AGENT_TEST_DUMPING"

func init() {
	args := filepath.SplitList(os.Getenv(dumpingAgentEnv))
	if len(args) != 3 {
		return
	}
	pid, err := strconv.Atoi(args[1])
	if err == nil {
		err = procdump.New(procdump.Config{Gcore: args[0]}).Dump(context.Background(), pid, args[2])
	}
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// ダンプの途中でエージェントが強制終了すると、書きかけの大きなダンプが残る。一覧にも使用量にも出ないので、次のエージェントが消す。取り終えた
// ダンプと目録は残す。
func TestRemovesUnfinishedDumpsOfThePreviousAgent(t *testing.T) {
	dir := t.TempDir()
	const component = domain.ComponentName("kube-apiserver")
	done := filepath.Join(dir, "done")
	keep := []string{filepath.Join(done, "etcd.core"), filepath.Join(done, "etcd.bin"), filepath.Join(done, "snapshot.json")}
	for _, d := range []string{done, filepath.Join(dir, "half")} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range keep {
		if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// 書き始めてから終わらない gcore。
	gcore := filepath.Join(t.TempDir(), "gcore")
	if err := os.WriteFile(gcore, []byte("#!/bin/sh\necho core > \"$2.$3\"\nexec sleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, snapshot := range []string{"done", "half"} {
		core := filepath.Join(dir, snapshot, string(component)+".core")
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), dumpingAgentEnv+"="+gcore+":"+strconv.Itoa(os.Getpid())+":"+core)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // gcore も一緒に終わらせる（コンテナの強制終了と同じ）
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		unfinished := filepath.Join(dir, snapshot, ".gcore-*", "core.*")
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			if found, _ := filepath.Glob(unfinished); len(found) == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("gcore did not start")
			}
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}

	a, err := agent.New(agent.Config{Snapshots: agent.SnapshotConfig{Dir: dir, Dumper: newFakeDumper()},
		OnError: func(err error) { t.Errorf("reported: %v", err) }})
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	if err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			left = append(left, path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(keep)
	if !slices.Equal(left, keep) {
		t.Errorf("files %v, want %v", left, keep)
	}
	list, err := a.ListSnapshots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "done" {
		t.Errorf("snapshots %+v, want only done", list)
	}
}
