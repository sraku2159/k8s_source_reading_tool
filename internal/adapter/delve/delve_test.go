package delve

import (
	"context"
	"debug/buildinfo"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
	"testing"
	"time"

	"github.com/go-delve/delve/service/api"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestDelveVersionFor(t *testing.T) {
	for goVersion, want := range map[string]string{
		"go1.24.13": "v1.26.3", // etcd v3.6.8
		"go1.25.0":  "v1.27.2",
		"go1.26.2":  "v1.27.2", // Kubernetes v1.36.0
		"go1.27.4":  "v1.27.2",
		"go1.27rc1": "v1.27.2",
		"go1.27":    "v1.27.2",
	} {
		got, err := DelveVersionFor(goVersion)
		if err != nil || got != want {
			t.Errorf("DelveVersionFor(%q) = %q, %v; want %q", goVersion, got, err, want)
		}
	}
	for _, bad := range []string{"go1.23.4", "go1.28.0", "devel", "go2.0", "go1.x"} {
		if _, err := DelveVersionFor(bad); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("DelveVersionFor(%q) error = %v, want ErrInvalidArgument", bad, err)
		}
	}
}

func TestMiseLauncher(t *testing.T) {
	want := []string{"mise", "exec", "go:github.com/go-delve/delve/cmd/dlv@v1.27.2", "--", "dlv"}
	if got := MiseLauncher("v1.27.2"); !slices.Equal(got, want) {
		t.Errorf("MiseLauncher = %q, want %q", got, want)
	}
}

func TestAttachRejectsMissingProcess(t *testing.T) {
	tr := NewTracer(Config{Launcher: func(string) []string { t.Fatal("dlv must not start"); return nil }})
	_, err := tr.Attach(context.Background(), domain.Process{Component: "x", PID: math.MaxInt32})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing process: %v, want ErrNotFound", err)
	}
	_, err = tr.Attach(context.Background(), domain.Process{Component: "x", PID: 0})
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("pid 0: %v, want ErrInvalidArgument", err)
	}
	d := NewDebugger(Config{Launcher: func(string) []string { t.Fatal("dlv must not start"); return nil }})
	if _, err := d.Attach(context.Background(), domain.Process{Component: "x", PID: math.MaxInt32}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Debugger, missing process: %v, want ErrNotFound", err)
	}
}

// dlv が待ち受けないまま終わる、または待ち受けを始めないときに、dlv を止めてソケットのディレクトリを消す。
// 取り付ける先は、Go でビルドされたこのテストのプロセス自身（dlv は動かさない）。
func TestAttachCleansUpWhenDelveDoesNotListen(t *testing.T) {
	for name, launcher := range map[string]Launcher{
		"exits":       func(string) []string { return []string{"false"} },
		"never-ready": func(string) []string { return []string{"sh", "-c", "sleep 30"} },
	} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			var version string
			tr := NewTracer(Config{
				Launcher:     func(v string) []string { version = v; return launcher(v) },
				SocketParent: parent,
				StartTimeout: 300 * time.Millisecond,
			})
			start := time.Now()
			_, err := tr.Attach(context.Background(), domain.Process{Component: "self", PID: os.Getpid()})
			if err == nil {
				t.Fatal("Attach succeeded without dlv")
			}
			if time.Since(start) > 10*time.Second {
				t.Errorf("Attach took %v", time.Since(start))
			}
			if want, _ := DelveVersionFor(selfGoVersion(t)); version != want {
				t.Errorf("launched Delve %q, want %q", version, want)
			}
			if rest, _ := filepath.Glob(filepath.Join(parent, "*")); len(rest) != 0 {
				t.Errorf("socket directory is left: %v", rest)
			}
		})
	}
}

func selfGoVersion(t *testing.T) string {
	bi, err := buildinfo.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	return bi.GoVersion
}

func TestSourceRoot(t *testing.T) {
	repo := t.TempDir()
	mustMkdir(t, filepath.Join(repo, ".git"))
	mustMkdir(t, filepath.Join(repo, "server"))
	etcdMain := filepath.Join(repo, "server", "main.go")
	if got := sourceRoot(etcdMain, nil); got != repo {
		t.Errorf("with .git: root = %q, want %q", got, repo)
	}

	plain := t.TempDir()
	mainFile := filepath.Join(plain, "cmd", "kube-apiserver", "apiserver.go")
	info := &buildinfo.BuildInfo{Path: "k8s.io/kubernetes/cmd/kube-apiserver", Main: debug.Module{Path: "k8s.io/kubernetes"}}
	if got := sourceRoot(mainFile, info); got != plain {
		t.Errorf("without .git: root = %q, want the module root %q", got, plain)
	}
	if got := sourceRoot(mainFile, nil); got != filepath.Dir(mainFile) {
		t.Errorf("without build info: root = %q, want the main package directory", got)
	}
	if got := sourceRoot("k8s.io/kubernetes/cmd/kube-apiserver/apiserver.go", info); got != "" {
		t.Errorf("-trimpath path: root = %q, want empty", got)
	}

	for file, want := range map[string]string{
		filepath.Join(repo, "api", "v3", "x.go"):               "api/v3/x.go",
		"/root/go/pkg/mod/google.golang.org/grpc@v1/server.go": "/root/go/pkg/mod/google.golang.org/grpc@v1/server.go",
		repo + "-other/x.go":                                   repo + "-other/x.go",
	} {
		if got := relativePath(repo, file); got != want {
			t.Errorf("relativePath(%q) = %q, want %q", file, got, want)
		}
	}
	if got := relativePath("", "/a/b.go"); got != "/a/b.go" {
		t.Errorf("empty root: %q", got)
	}
}

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestConvertValue(t *testing.T) {
	iface := api.Variable{
		Name: "obj", Type: "runtime.Object", Kind: reflect.Interface,
		Children: []api.Variable{{Type: "*apps.Deployment", Kind: reflect.Ptr, Value: "", Children: []api.Variable{
			{Type: "apps.Deployment", Kind: reflect.Struct},
		}}},
	}
	v := convertValue(&iface, nil)
	if v.Name != "obj" || v.Type != "runtime.Object" || v.ConcreteType != "*apps.Deployment" || len(v.Children) != 1 || v.Text == "" {
		t.Errorf("interface value = %+v", v)
	}
	if v.Ref != "" {
		t.Errorf("Tracer values must not carry references, got %q", v.Ref)
	}

	str := api.Variable{Name: "key", Type: "string", Kind: reflect.String, Value: "default/web"}
	if got := extractedText(&str); got != "default/web" {
		t.Errorf("string = %q, want it without quotes", got)
	}
	n := api.Variable{Name: "n", Type: "int", Kind: reflect.Int, Value: "3"}
	if got := extractedText(&n); got != "3" {
		t.Errorf("int = %q", got)
	}
	bad := api.Variable{Name: "x", Unreadable: "eval error: could not find symbol"}
	if got := extractedText(&bad); got != "" {
		t.Errorf("unreadable = %q, want empty", got)
	}
}

func TestConvertFrames(t *testing.T) {
	frames := convertFrames("/src/kubernetes", []api.Stackframe{
		{Location: api.Location{File: "/src/kubernetes/pkg/controller/deployment/deployment_controller.go", Line: 10, Function: &api.Function{Name_: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"}}},
		{Location: api.Location{File: "/usr/local/go/src/runtime/asm_amd64.s", Line: 1}},
	})
	want := []domain.Frame{
		{Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment", File: "pkg/controller/deployment/deployment_controller.go", Line: 10},
		{File: "/usr/local/go/src/runtime/asm_amd64.s", Line: 1},
	}
	if !reflect.DeepEqual(frames, want) {
		t.Errorf("frames = %+v, want %+v", frames, want)
	}
}

// 読みきれなかった値には、Delve の Client HowTo の式で続きを読む参照を付ける。
func TestLoadMoreExpr(t *testing.T) {
	field := api.Variable{Name: "Name", Type: "string", Kind: reflect.String, Value: "web", Len: 3}
	for _, c := range []struct {
		name string
		v    api.Variable
		want string
	}{
		{"struct beyond the depth", api.Variable{Type: "main.owner", Kind: reflect.Struct, Addr: 0xc000010000, Len: 1}, `*(*"main.owner")(0xc000010000)`},
		{"only the address", api.Variable{Type: "main.owner", Kind: reflect.Struct, Addr: 0x10, OnlyAddr: true}, `*(*"main.owner")(0x10)`},
		{"long slice", api.Variable{Type: "[]int", Kind: reflect.Slice, Addr: 0x20, Len: 3, Children: []api.Variable{{}, {}}}, `(*(*"[]int")(0x20))[2:]`},
		{"long map", api.Variable{Type: "map[string]int", Kind: reflect.Map, Addr: 0x30, Len: 2, Children: []api.Variable{{}, {}}}, `(*(*"map[string]int")(0x30))[1:]`},
		{"loaded struct", api.Variable{Type: "main.owner", Kind: reflect.Struct, Addr: 0x40, Len: 1, Children: []api.Variable{field}}, ""},
		{"no address", api.Variable{Type: "main.owner", Kind: reflect.Struct, Len: 1}, ""},
		{"unreadable", api.Variable{Type: "main.owner", Kind: reflect.Struct, Addr: 0x50, Len: 1, Unreadable: "x"}, ""},
	} {
		got, ok := loadMoreExpr(&c.v)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s: loadMoreExpr = %q, %v; want %q", c.name, got, ok, c.want)
		}
	}

	ptr := api.Variable{Name: "o", Type: "*main.owner", Kind: reflect.Ptr, Addr: 0x60, Children: []api.Variable{
		{Type: "main.owner", Kind: reflect.Struct, Addr: 0x70, Len: 1},
	}}
	var exprs []string
	v := convertValue(&ptr, func(_ *api.Variable, expr string) domain.ValueRef {
		exprs = append(exprs, expr)
		return "ref"
	})
	if v.Ref != "" || v.Children[0].Ref != "ref" || !slices.Equal(exprs, []string{`*(*"main.owner")(0x70)`}) {
		t.Errorf("the unloaded pointee must carry the reference, got %+v with %q", v, exprs)
	}
}

func TestAbsolutePath(t *testing.T) {
	for file, want := range map[string]string{
		"pkg/a.go":      "/src/kubernetes/pkg/a.go",
		"/go/pkg/mod/x": "/go/pkg/mod/x",
	} {
		if got := absolutePath("/src/kubernetes", file); got != want {
			t.Errorf("absolutePath(%q) = %q, want %q", file, got, want)
		}
	}
	if got := absolutePath("", "pkg/a.go"); got != "pkg/a.go" {
		t.Errorf("empty root: %q", got)
	}
}
