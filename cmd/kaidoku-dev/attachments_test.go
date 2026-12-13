package main

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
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
		{name: "指定がなければゼロ値で、既定の実装を選ばない", use: nil, want: ""},
		{name: "ほかの拡張点の指定は見ない", use: map[string]string{"tracer": "a"}, want: ""},
		{name: "指定した実装を作る", use: map[string]string{"test-select-if-used": "a"}, want: "made a"},
		{name: "作るのに失敗したら誤り", use: map[string]string{"test-select-if-used": "bad"}, wantErr: true},
		{name: "知らない名前は誤り", use: map[string]string{"test-select-if-used": "nope"}, wantErr: true},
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
	t.Run("指定がなければ取り付けの実装を入れない", func(t *testing.T) {
		cfg, err := withAttachments(agent.Config{Components: nil}, Env{Use: map[string]string{}}, agentOptions{snapshots: "/data/snapshots"})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Tracer != nil || cfg.Debugger != nil || cfg.Snapshots.Dumper != nil || cfg.Snapshots.Opener != nil || cfg.Snapshots.Dir != "" {
			t.Errorf("got %+v, want no attachments", cfg)
		}
	})
	t.Run("指定した実装を入れ、ダンプがあればダンプの置き場も入れる", func(t *testing.T) {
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
	t.Run("選べなければ誤り", func(t *testing.T) {
		if _, err := withAttachments(agent.Config{}, Env{Use: map[string]string{"debugger": "nope"}}, agentOptions{}); err == nil {
			t.Error("got nil, want an error")
		}
	})
}
