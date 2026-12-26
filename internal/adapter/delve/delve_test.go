package delve

import (
	"context"
	"debug/buildinfo"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-delve/delve/service/api"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestVersionFor(t *testing.T) {
	for goVersion, want := range map[string]string{
		"go1.7.5":   "v1.5.0", // Kubernetes v1.6.0
		"go1.8.3":   "v1.5.0", // Kubernetes v1.8.0
		"go1.11.13": "v1.5.0", // Kubernetes v1.13.12
		"go1.12.5":  "v1.5.0", // Kubernetes v1.15.0
		"go1.14.15": "v1.5.0",
		"go1.15.5":  "v1.7.3",  // Kubernetes v1.20.0
		"go1.17.3":  "v1.7.3",  // Kubernetes v1.23.0
		"go1.18.1":  "v1.21.0", // Kubernetes v1.24.0
		"go1.19":    "v1.22.1", // Kubernetes v1.25.0
		"go1.20.14": "v1.22.1",
		"go1.21.13": "v1.25.0",
		"go1.23.7":  "v1.25.0", // etcd v3.5.21（Kubernetes v1.33.0）
		"go1.24.13": "v1.26.3", // etcd v3.6.8
		"go1.25.0":  "v1.27.2",
		"go1.26.2":  "v1.27.2", // Kubernetes v1.36.0
		"go1.27.4":  "v1.27.2",
		"go1.27rc1": "v1.27.2",
		"go1.27":    "v1.27.2",
	} {
		got, err := Builtin().VersionFor(goVersion)
		if err != nil || got != want {
			t.Errorf("Builtin().VersionFor(%q) = %q, %v; want %q", goVersion, got, err, want)
		}
	}
	for _, bad := range []string{"go1.6.4", "go1.28.0", "devel", "go2.0", "go1.x"} {
		if _, err := Builtin().VersionFor(bad); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Builtin().VersionFor(%q) error = %v, want ErrInvalidArgument", bad, err)
		}
	}
}

// 表に足した Delve のバージョンは、どれも契約テストのどこか（build tag のファイルか contract-old.sh）で動かす。
func TestEveryDelveVersionHasAContractRun(t *testing.T) {
	files, err := filepath.Glob("delve_v1_*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	var runs strings.Builder
	for _, f := range append(files, "contract-old.sh") {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		runs.Write(b)
	}
	for _, v := range Builtin().versions {
		// ファイルでは "v1.27.2"、contract-old.sh では "v1.25.0 go1.23.7" と書く。
		if s := runs.String(); !strings.Contains(s, `"`+v.ID+`"`) && !strings.Contains(s, `"`+v.ID+` go`) {
			t.Errorf("no contract test runs Delve %s", v.ID)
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
// アタッチする先は、Go でビルドされたこのテストのプロセス自身（dlv は動かさない）。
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
			if want, _ := Builtin().VersionFor(selfGoVersion(t)); version != want {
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
	// 読めなかった値は、理由を Unreadable に残し、Text、Children、Ref を空にする。
	badPtr := api.Variable{Name: "p", Type: "*int", Kind: reflect.Ptr, Addr: 0xc000010000, OnlyAddr: true, Unreadable: "could not read memory",
		Children: []api.Variable{{Type: "int"}}}
	got := convertValue(&badPtr, func(*api.Variable, string) domain.ValueRef { return "ref" })
	if want := (domain.Value{Name: "p", Type: "*int", Unreadable: "could not read memory"}); got.Name != want.Name || got.Type != want.Type ||
		got.Unreadable != want.Unreadable || got.Text != "" || got.Children != nil || got.Ref != "" {
		t.Errorf("unreadable value = %+v, want %+v", got, want)
	}
}

func TestConvertFrames(t *testing.T) {
	frames := convertFrames(sourcepath.NewTree("/src/kubernetes/main.go", nil), []api.Stackframe{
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
