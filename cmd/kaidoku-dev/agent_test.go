package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// startAgent は、フェイク実装で `kaidoku-dev agent` を動かし、バックエンドの証明書でつないだクライアントを返す。
// テストの終わりに止め、runAgent がエラーなしで終わることを確かめる。
func startAgent(t *testing.T, extra ...string) *agentrpc.Client {
	t.Helper()
	url, backend := startAgentAt(t, extra...)
	return agentrpctest.Dial(t, url, backend, 0)
}

// startAgentAt は startAgent と同じく動かし、エージェントの URL とバックエンドの証明書を返す。
func startAgentAt(t *testing.T, extra ...string) (string, domain.AgentCredentials) {
	t.Helper()
	box, backend := agentrpctest.Credentials(t)
	dir := filepath.Join(t.TempDir(), "creds")
	if err := agentrpc.WriteCredentials(dir, box); err != nil {
		t.Fatal(err)
	}
	args := append([]string{agentCommand,
		"-listen", "127.0.0.1:0",
		"-credentials", dir,
		"-workdir", t.TempDir(),
		"-component", "etcd",
		"-use", "componentcatalog=" + Fake,
		"-use", "componentruntime=" + Fake,
	}, extra...)
	ctx, cancel := context.WithCancel(context.Background())
	out, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := run(ctx, args, w)
		w.CloseWithError(errors.New("agent stopped"))
		done <- err
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("runAgent: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("runAgent did not stop")
		}
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("read the agent's address: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, out) }()
	addr, _, ok := strings.Cut(strings.TrimPrefix(line, "エージェント: "), "（")
	if !ok {
		t.Fatalf("unexpected first line %q", line)
	}
	return "https://" + addr, backend
}

// buildAndStart は、フェイク実装の etcd をビルドして起動する。
func buildAndStart(t *testing.T, c *agentrpc.Client) domain.Process {
	t.Helper()
	ctx := t.Context()
	if err := c.Build(ctx, "etcd", domain.BuildPlan{}, domain.Settings{}); err != nil {
		t.Fatalf("Build(etcd): %v", err)
	}
	p, err := c.Start(ctx, "etcd")
	if err != nil {
		t.Fatalf("Start(etcd): %v", err)
	}
	return p
}

// エージェントのサブコマンドは、コンテナの証明書のファイルを読んで mTLS で待ち受け、置いたコンポーネントの操作を受け付ける。
// 止めるときは、開いているストリームがあっても終わる。
func TestAgentCommand(t *testing.T) {
	c := startAgent(t)
	ctx := t.Context()
	if s, err := c.State(ctx, "etcd"); err != nil || s != domain.StateStopped {
		t.Fatalf("State(etcd) = %q, %v; want stopped", s, err)
	}
	if _, err := c.State(ctx, "kube-apiserver"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("State of a component in another box: got %v, want ErrNotFound", err)
	}
	p := buildAndStart(t, c)
	// 追跡は -use で選んでいないので、アタッチできない。
	if _, err := c.AttachTrace(ctx, p); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("AttachTrace without a tracer: got %v, want ErrNotReady", err)
	}
	if _, err := c.States(ctx); err != nil {
		t.Fatalf("States: %v", err)
	}
}

// -use で選んだ追跡に、アタッチが届く（登録のフェイクの Tracer はプロセスを知らないので ErrNotFound を返す。選んでいない
// ときの ErrNotReady ではない）。
func TestAgentCommandWithTracer(t *testing.T) {
	c := startAgent(t, "-use", "tracer="+Fake)
	p := buildAndStart(t, c)
	if _, err := c.AttachTrace(t.Context(), p); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("AttachTrace: got %v, want the fake tracer's ErrNotFound", err)
	}
}

// -use で選んだダンプの取り方で、コンテナのプロセスを止めて動かせる。選ばなければ、スナップショットの操作は ErrNotReady。
func TestAgentCommandWithSnapshots(t *testing.T) {
	ctx := t.Context()
	c := startAgent(t, "-use", "dumper="+Fake)
	p := buildAndStart(t, c)
	if err := c.FreezeForSnapshot(ctx, []domain.Process{p}); err != nil {
		t.Fatalf("FreezeForSnapshot: %v", err)
	}
	if err := c.FreezeForSnapshot(ctx, []domain.Process{p}); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Errorf("freeze twice: got %v, want ErrAlreadyExists", err)
	}
	if err := c.ThawAfterSnapshot(ctx); err != nil {
		t.Fatalf("ThawAfterSnapshot: %v", err)
	}
	// ダンプの開き方を選ばなければ、開けない。
	if _, err := c.OpenSnapshot(ctx, "snap1", "etcd"); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("OpenSnapshot: got %v, want ErrNotReady", err)
	}
	// 選べば開きに行く（ないスナップショットは、dlv を動かす前に ErrNotFound）。
	opener := startAgent(t, "-use", "dumper="+Fake, "-use", "dumpopener=delve")
	if _, err := opener.OpenSnapshot(ctx, "snap1", "etcd"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("OpenSnapshot with dumpopener=delve: got %v, want ErrNotFound", err)
	}

	without := startAgent(t)
	p = buildAndStart(t, without)
	if err := without.FreezeForSnapshot(ctx, []domain.Process{p}); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("FreezeForSnapshot without a dumper: got %v, want ErrNotReady", err)
	}
}

// -use で選んだ作り方で、Pod のサンドボックスを受け付ける。選ばなければ受け付けない（模擬する Node の Box だけが選ぶ）。
func TestAgentCommandWithSandboxes(t *testing.T) {
	ctx := t.Context()
	spec := agent.SandboxSpec{UID: "u1", Namespace: "default", Name: "web-1"}
	url, backend := startAgentAt(t, "-use", "sandbox="+Fake)
	with := agentrpctest.DialSandbox(t, url, backend)
	sb, err := with.CreateSandbox(ctx, spec)
	if err != nil {
		t.Fatalf("CreateSandbox: %v", err)
	}
	if !sb.IP.IsValid() {
		t.Errorf("CreateSandbox gave no IP: %+v", sb)
	}
	url, backend = startAgentAt(t)
	without := agentrpctest.DialSandbox(t, url, backend)
	if _, err := without.CreateSandbox(ctx, spec); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Errorf("CreateSandbox without -use sandbox=: got %v, want CodeUnimplemented", err)
	}
}

// スナップショットと、詳しく記録する関数のスナップショットの置き場所は、指定がなければ作業用のディレクトリの下。
// 相対パスは絶対パスにする。
func TestAgentDataDirectories(t *testing.T) {
	work := t.TempDir()
	base := []string{"-credentials", "/c", "-component", "etcd", "-workdir", work}
	opts, err := parseAgentOptions(base, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(work, "snapshots"); opts.snapshots != want {
		t.Errorf("default snapshots = %q, want %q", opts.snapshots, want)
	}
	if want := filepath.Join(work, "captures"); opts.captures != want {
		t.Errorf("default captures = %q, want %q", opts.captures, want)
	}
	opts, err = parseAgentOptions(append(base, "-snapshots", "data/snap", "-captures", "data/cap"), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]string{"snap": opts.snapshots, "cap": opts.captures} {
		if !filepath.IsAbs(got) || filepath.Base(got) != name {
			t.Errorf("dir = %q, want an absolute path ending in data/%s", got, name)
		}
	}
}

func TestAgentOptions(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"no credentials", []string{"-component", "etcd"}},
		{"no component", []string{"-credentials", "/nonexistent"}},
		{"stray argument", []string{"-credentials", "/nonexistent", "-component", "etcd", "extra"}},
		{"unknown implementation", []string{"-credentials", "/nonexistent", "-component", "etcd", "-use", "tracer=nope"}},
		{"host without a name", []string{"-credentials", "/nonexistent", "-component", "etcd", "-host", "=etcd-0"}},
		{"host without a host", []string{"-credentials", "/nonexistent", "-component", "etcd", "-host", "etcd="}},
		{"host without =", []string{"-credentials", "/nonexistent", "-component", "etcd", "-host", "etcd"}},
		{"writable path that is not a sysctl", []string{"-credentials", "/nonexistent", "-component", "kube-proxy", "-writable-sysctl", "../sysrq-trigger"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseAgentOptions(tt.args, io.Discard); err == nil {
				t.Error("parseAgentOptions succeeded, want an error")
			}
		})
	}
}

// コンテナの証明書がない、知らないコンポーネントを置く、では起動しない。
func TestAgentServerRefusesToStart(t *testing.T) {
	box, _ := agentrpctest.Credentials(t)
	creds := t.TempDir()
	if err := agentrpc.WriteCredentials(creds, box); err != nil {
		t.Fatal(err)
	}
	use := map[string]string{"componentcatalog": Fake, "componentruntime": Fake}
	tests := []struct {
		name string
		opts agentOptions
	}{
		{"no credential files", agentOptions{credentials: t.TempDir(), components: []domain.ComponentName{"etcd"}, use: use}},
		{"unknown component", agentOptions{credentials: creds, components: []domain.ComponentName{"nope"}, use: use}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.opts.workDir = t.TempDir()
			if _, err := newAgentServer(t.Context(), tt.opts, nil); err == nil {
				t.Error("newAgentServer succeeded, want an error")
			}
		})
	}
}

// -host、-bind、-advertise は、起動の引数のひな形の値として Env に届き、-component と Mac が置いた Kubernetes の鍵も届く。
func TestAgentPlacementReachesTheEnv(t *testing.T) {
	opts, err := parseAgentOptions([]string{
		"-credentials", "/c", "-component", "kube-apiserver", "-workdir", t.TempDir(),
		"-host", "etcd=etcd-0", "-host", "kube-apiserver=kube-apiserver-0",
		"-bind", "0.0.0.0", "-advertise", "kube-apiserver-0",
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if opts.advertise != "kube-apiserver-0" {
		t.Errorf("advertise = %q, want kube-apiserver-0", opts.advertise)
	}
	creds := domain.AgentCredentials{Kubernetes: map[string][]byte{"ca.crt": []byte("ca")}}
	env := agentEnv(opts, creds, "172.18.0.3")
	wantHosts := map[domain.ComponentName]string{"etcd": "etcd-0", "kube-apiserver": "kube-apiserver-0"}
	if !maps.Equal(env.Hosts, wantHosts) {
		t.Errorf("Hosts = %v, want %v", env.Hosts, wantHosts)
	}
	if env.BindAddress != "0.0.0.0" || env.AdvertiseAddress != "172.18.0.3" {
		t.Errorf("BindAddress, AdvertiseAddress = %q, %q, want 0.0.0.0, 172.18.0.3", env.BindAddress, env.AdvertiseAddress)
	}
	if !slices.Equal(env.Components, []domain.ComponentName{"kube-apiserver"}) {
		t.Errorf("Components = %v, want the -component (kube-apiserver)", env.Components)
	}
	if string(env.KubernetesCredentials["ca.crt"]) != "ca" {
		t.Errorf("KubernetesCredentials = %v, want the placed CA", env.KubernetesCredentials)
	}
}

// -advertise の IP と空はそのまま、ホスト名は引いた最初の IPv4 にする。引けないものは受け付けない。
func TestAdvertiseAddress(t *testing.T) {
	lookup := func(_ context.Context, network, host string) ([]net.IP, error) {
		if network != "ip4" {
			t.Errorf("network = %q, want ip4", network)
		}
		switch host {
		case "kube-apiserver-0":
			return []net.IP{net.ParseIP("172.18.0.3"), net.ParseIP("172.18.0.4")}, nil
		case "empty":
			return nil, nil
		}
		return nil, errors.New("no such host")
	}
	for in, want := range map[string]string{"": "", "10.0.0.5": "10.0.0.5", "kube-apiserver-0": "172.18.0.3"} {
		got, err := advertiseAddress(t.Context(), in, lookup)
		if err != nil || got != want {
			t.Errorf("advertiseAddress(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"missing", "empty"} {
		if _, err := advertiseAddress(t.Context(), in, lookup); err == nil {
			t.Errorf("advertiseAddress(%q) succeeded, want an error", in)
		}
	}
}
