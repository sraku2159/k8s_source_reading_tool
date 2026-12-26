package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forkcapture"
	dumperfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

func TestSelectIfUsed(t *testing.T) {
	// newRegistry は全体の一覧に載せるので、ここでは載せずに作る。
	r := &registry[string]{point: "test-select-if-used", factories: map[string]func(Env) (string, error){}}
	r.Register("a", func(Env) (string, error) { return "made a", nil })
	r.Register("bad", func(Env) (string, error) { return "", errors.New("boom") })
	tests := []struct {
		name    string
		use     map[string]string
		want    string
		wantErr bool
	}{
		{name: "指定がなければゼロ値で、デフォルトの実装を選ばない", use: nil, want: ""},
		{name: "ほかの拡張点の指定は見ない", use: map[string]string{"tracer": "a"}, want: ""},
		{name: "指定した実装を作る", use: map[string]string{"test-select-if-used": "a"}, want: "made a"},
		{name: "作るのに失敗したらエラー", use: map[string]string{"test-select-if-used": "bad"}, wantErr: true},
		{name: "知らない名前はエラー", use: map[string]string{"test-select-if-used": "nope"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := selectIfUsed(r, Env{Use: tt.use})
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWithAttachments(t *testing.T) {
	t.Run("指定がなければアタッチの実装を入れない", func(t *testing.T) {
		cfg, err := withAttachments(agent.Config{Components: nil}, Env{Use: map[string]string{}}, agentOptions{snapshots: "/data/snapshots"})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Tracer != nil || cfg.Debugger != nil || cfg.Snapshots.Dumper != nil || cfg.Snapshots.Opener != nil || cfg.Snapshots.Dir != "" {
			t.Errorf("got %+v, want no attachments", cfg)
		}
	})
	t.Run("指定した実装を入れ、ダンプがあればダンプのディレクトリも入れる", func(t *testing.T) {
		use := map[string]string{"tracer": Fake, "debugger": Fake, "dumper": Fake}
		onError := func(error) {}
		cfg, err := withAttachments(agent.Config{OnError: onError}, Env{Use: use}, agentOptions{snapshots: "/data/snapshots"})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Tracer == nil || cfg.Debugger == nil || cfg.Snapshots.Dumper == nil {
			t.Errorf("got %+v, want tracer, debugger and dumper", cfg)
		}
		if cfg.Snapshots.Dir != "/data/snapshots" {
			t.Errorf("Snapshots.Dir = %q, want %q", cfg.Snapshots.Dir, "/data/snapshots")
		}
		if cfg.Snapshots.Opener != nil {
			t.Errorf("Snapshots.Opener = %v, want nil (not specified)", cfg.Snapshots.Opener)
		}
		if cfg.OnError == nil {
			t.Error("OnError was dropped")
		}
	})
	t.Run("選べなければエラー", func(t *testing.T) {
		if _, err := withAttachments(agent.Config{}, Env{Use: map[string]string{"debugger": "nope"}}, agentOptions{}); err == nil {
			t.Error("got nil, want an error")
		}
	})
}

// openerStub は、開くことのない agent.DumpOpener。
type openerStub struct{}

func (openerStub) OpenDump(context.Context, string, string) (port.SnapshotView, error) {
	return nil, domain.ErrNotReady
}

func TestNewCaptures(t *testing.T) {
	forker := forkcapture.ForkerFunc(func(context.Context, domain.Process) (forkcapture.ForkSession, error) {
		return nil, domain.ErrNotFound
	})
	full := agent.SnapshotConfig{Dumper: dumperfake.New(), Opener: openerStub{}}
	t.Run("作り方を選ばなければ入れない", func(t *testing.T) {
		c, err := newCaptures(nil, full, t.TempDir(), nil)
		if err != nil || c != nil {
			t.Errorf("got %v, %v; want nil, nil", c, err)
		}
	})
	t.Run("ダンプの取り方か開き方がなければエラー", func(t *testing.T) {
		for _, snaps := range []agent.SnapshotConfig{{Opener: openerStub{}}, {Dumper: dumperfake.New()}} {
			if _, err := newCaptures(forker, snaps, t.TempDir(), nil); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("snaps %+v: err = %v, want ErrInvalidArgument", snaps, err)
			}
		}
	})
	t.Run("そろっていればディレクトリを作って組み立てる", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "captures")
		c, err := newCaptures(forker, full, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		if c == nil {
			t.Fatal("got nil captures")
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			t.Errorf("captures dir %s: %v", dir, err)
		}
	})
}

// 使われないダンプは、ふつうはバックエンドが閉じる。エージェントが先に閉じると、画面で見ている途中のものを開き直す
// ことになるので、エージェントのほうを長くしておく。
func TestAgentKeepsViewsLongerThanTheBackend(t *testing.T) {
	if agent.DefaultViewIdle <= httpapi.DefaultSnapshotViewIdle {
		t.Errorf("the agent closes unused dumps after %v, want longer than the backend (%v)", agent.DefaultViewIdle, httpapi.DefaultSnapshotViewIdle)
	}
}
