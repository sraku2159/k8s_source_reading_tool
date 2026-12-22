package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	environmentfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/fake"
)

func upTestOptions(t *testing.T) upOptions {
	return upOptions{docker: "docker", context: t.TempDir(), state: t.TempDir()}
}

// up は3つのイメージを作り、フェーズ1の箱をすべて用意して UI のアドレスを出す。
// 置いた箱には、コンポーネントとバックエンドの箱にだけ Kubernetes の認証局が届く。down で箱が消える。
func TestUpAndDown(t *testing.T) {
	opts := upTestOptions(t)
	env := environmentfake.New()
	var built []string
	build := func(_ context.Context, target, tag string) error {
		built = append(built, target+"="+tag)
		return nil
	}
	var out strings.Builder
	if err := up(t.Context(), opts, build, env, &out); err != nil {
		t.Fatalf("up: %v", err)
	}
	slices.Sort(built)
	want := []string{
		"backend=kaidoku-dev-backend:local",
		"build=kaidoku-dev-build:local",
		"component=kaidoku-dev-component:local",
	}
	if !slices.Equal(built, want) {
		t.Errorf("built images %v, want %v", built, want)
	}
	boxes := env.Boxes()
	wantBoxes := []string{"backend", "build", "etcd-0", "kube-apiserver-0", "kube-controller-manager-0", "kube-proxy-0", "kube-scheduler-0"}
	if !slices.Equal(boxes, wantBoxes) {
		t.Errorf("boxes %v, want %v", boxes, wantBoxes)
	}
	for _, b := range boxes {
		creds, ok := env.Credentials(b)
		if !ok {
			t.Errorf("box %s has no agent credentials", b)
			continue
		}
		if hasCA := len(creds.Kubernetes["ca.crt"]) > 0; hasCA == (b == "build") {
			t.Errorf("box %s: Kubernetes CA placed = %v", b, hasCA)
		}
	}
	if !strings.Contains(out.String(), "UI: http://127.0.0.1:8080/\n") {
		t.Errorf("up output %q has no UI address", out.String())
	}
	if _, err := os.Stat(filepath.Join(opts.state, "kubernetes")); err != nil {
		t.Errorf("the Kubernetes CA is not kept on the Mac: %v", err)
	}

	if err := down(t.Context(), opts, env, io.Discard); err != nil {
		t.Fatalf("down: %v", err)
	}
	if left := env.Boxes(); len(left) != 0 {
		t.Errorf("boxes after down: %v", left)
	}
}

// 2回目の up は、Mac に残したエージェントの通信の認証局と証明書を使い回し、同じものを箱に渡す（Issue #443）。
func TestUpAgainKeepsTheAgentCredentials(t *testing.T) {
	opts := upTestOptions(t)
	env := environmentfake.New()
	build := func(context.Context, string, string) error { return nil }
	if err := up(t.Context(), opts, build, env, io.Discard); err != nil {
		t.Fatalf("up: %v", err)
	}
	first := map[string]string{}
	for _, b := range env.Boxes() {
		creds, _ := env.Credentials(b)
		first[b] = string(creds.CA) + string(creds.Cert)
	}
	if err := up(t.Context(), opts, build, env, io.Discard); err != nil {
		t.Fatalf("second up: %v", err)
	}
	for _, b := range env.Boxes() {
		creds, _ := env.Credentials(b)
		if got := string(creds.CA) + string(creds.Cert); got != first[b] {
			t.Errorf("box %s got other agent credentials from the second up", b)
		}
	}
	if _, err := os.Stat(filepath.Join(opts.state, "agent")); err != nil {
		t.Errorf("the agent CA is not kept on the Mac: %v", err)
	}
}

// イメージを作れなければ、箱を作らずに失敗する。
func TestUpStopsWhenAnImageFails(t *testing.T) {
	env := environmentfake.New()
	build := func(_ context.Context, target, _ string) error {
		if target == stageComponent {
			return errors.New("no network")
		}
		return nil
	}
	if err := up(t.Context(), upTestOptions(t), build, env, io.Discard); err == nil {
		t.Fatal("up succeeded though an image failed")
	}
	if boxes := env.Boxes(); len(boxes) != 0 {
		t.Errorf("up made boxes %v without the images", boxes)
	}
}

func TestParseUpOptions(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "Dockerfile"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	opts, err := parseUpOptions(upCommand, []string{"-context", repo, "-state", "rel", "-docker", "/usr/local/bin/docker"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(opts.state) || filepath.Base(opts.state) != "rel" || opts.context != repo || opts.docker != "/usr/local/bin/docker" {
		t.Errorf("options = %+v", opts)
	}
	for name, args := range map[string][]string{
		"no Dockerfile":  {"-context", t.TempDir()},
		"empty docker":   {"-context", repo, "-docker", ""},
		"extra argument": {"-context", repo, "now"},
	} {
		if _, err := parseUpOptions(upCommand, args, io.Discard); err == nil {
			t.Errorf("%s: parseUpOptions accepted %q", name, args)
		}
	}
	if _, err := parseUpOptions(downCommand, []string{"-state", t.TempDir()}, io.Discard); err != nil {
		t.Errorf("down without a Dockerfile: %v", err)
	}
	if _, err := parseUpOptions(downCommand, []string{"-context", repo}, io.Discard); err == nil {
		t.Error("down accepted -context")
	}
}

// up は、外の定義の報告を出してから箱を用意する。誤りがあっても止めない。
func TestUpReportsTheExternalDefinitions(t *testing.T) {
	opts := upTestOptions(t)
	opts.definitions = writeDefinitions(t, map[string]string{
		"sources/kubernetes.yaml": oldKubernetesYAML,
		"components/x.yaml":       "components: [{nme: x}]",
	})
	env := environmentfake.New()
	var out strings.Builder
	if err := up(t.Context(), opts, func(context.Context, string, string) error { return nil }, env, &out); err != nil {
		t.Fatalf("up: %v", err)
	}
	for _, want := range []string{"外の定義 sources: sources/kubernetes.yaml", "定義の誤り（components は同梱の定義を使います）", "UI: http://"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("up output %q lacks %q", out.String(), want)
		}
	}
	if len(env.Boxes()) == 0 {
		t.Error("up made no boxes")
	}
}

// -definitions は、コンテナに見せられる絶対パスに直し、ディレクトリでなければ断る。
func TestUpDefinitionsOption(t *testing.T) {
	repo, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "Dockerfile"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(repo, "defs")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	opts, err := parseUpOptions(upCommand, []string{"-context", repo, "-definitions", link}, io.Discard)
	if err != nil || opts.definitions != want {
		t.Errorf("definitions = %q, %v, want %q", opts.definitions, err, want)
	}
	for _, bad := range []string{filepath.Join(repo, "missing"), filepath.Join(repo, "Dockerfile")} {
		if _, err := parseUpOptions(upCommand, []string{"-context", repo, "-definitions", bad}, io.Discard); err == nil {
			t.Errorf("parseUpOptions accepted -definitions %s", bad)
		}
	}
	if _, err := parseUpOptions(downCommand, []string{"-definitions", dir}, io.Discard); err == nil {
		t.Error("down accepted -definitions")
	}
}

// 外の定義を渡すと、どの箱のコマンドも、見せたディレクトリを置き場として受け取る。
func TestBoxCommandsTakeTheDefinitions(t *testing.T) {
	_, set := phase1Set(t)
	for _, b := range set.Boxes {
		cmd := boxCommandWithDefinitions(set, b)
		var got string
		if cmd[1] == backendBoxCommand {
			opts, err := parseBackendBoxOptions(cmd[2:], io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			got = opts.definitions
		} else {
			opts, err := parseAgentOptions(cmd[2:], io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			got = opts.definitions
		}
		if got != definitionsDir {
			t.Errorf("box %s reads the definitions from %q, want %q", b.Name, got, definitionsDir)
		}
	}
}
