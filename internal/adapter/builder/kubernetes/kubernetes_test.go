package kubernetes_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// scripts は、hack/lib/golang.sh のうち、デバッグ用のビルドのフラグを決める行（そのタグのファイルのまま）。
var scripts = map[string]string{
	// https://github.com/kubernetes/kubernetes/blob/v1.14.0/hack/lib/golang.sh?plain=1#L689-L691
	"v1.14.0": `    goldflags="${GOLDFLAGS:-} -s -w $(kube::version::ldflags)"
    gogcflags="${GOGCFLAGS:-} -trimpath=${KUBE_ROOT}"
`,
	// https://github.com/kubernetes/kubernetes/blob/v1.15.0/hack/lib/golang.sh?plain=1#L785-L787
	"v1.15.0": `    goldflags="${GOLDFLAGS=-s -w} $(kube::version::ldflags)"
    goasmflags="-trimpath=${KUBE_ROOT}"
    gogcflags="${GOGCFLAGS:-} -trimpath=${KUBE_ROOT}"
`,
	// https://github.com/kubernetes/kubernetes/blob/v1.20.0/hack/lib/golang.sh?plain=1#L790-L792
	"v1.20.0": `    goldflags="${GOLDFLAGS=-s -w -buildid=} $(kube::version::ldflags)"
    goasmflags="-trimpath=${KUBE_ROOT}"
    gogcflags="${GOGCFLAGS:-} -trimpath=${KUBE_ROOT}"
`,
	// https://github.com/kubernetes/kubernetes/blob/v1.24.0/hack/lib/golang.sh?plain=1#L805-L815
	"v1.24.0": `    gogcflags="all=-trimpath=${trimroot} ${GOGCFLAGS:-}"
    if [[ "${DBG:-}" == 1 ]]; then
        # Debugging - disable optimizations and inlining.
        gogcflags="${gogcflags} -N -l"
    fi
`,
	// https://github.com/kubernetes/kubernetes/blob/v1.25.0/hack/lib/golang.sh?plain=1#L460
	// https://github.com/kubernetes/kubernetes/blob/v1.25.0/hack/lib/golang.sh?plain=1#L840-L845
	"v1.25.0": `  local go_pkg_dir="${KUBE_GOPATH}/src/${KUBE_GO_PACKAGE}"
    gogcflags="all=-trimpath=${trimroot} ${GOGCFLAGS:-}"
    if [[ "${DBG:-}" == 1 ]]; then
        # Debugging - disable optimizations and inlining and trimPath
        gogcflags="${GOGCFLAGS:-} all=-N -l"
        goasmflags=""
    fi
`,
	// https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L935-L943
	"v1.36.0": `  gogcflags="${GOGCFLAGS:-}"
  if [[ "${DBG:-}" == 1 ]]; then
      # Debugging - disable optimizations and inlining and trimPath
      gogcflags="${gogcflags} all=-N -l"
  fi
`,
}

// sourceDir は、tag の hack/lib/golang.sh の行だけを置いたソースコードのディレクトリを作る。
func sourceDir(t *testing.T, tag string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "hack", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hack", "lib", "golang.sh"), []byte(scripts[tag]), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestContract(t *testing.T) {
	contract.RunBuilder(t, func(t *testing.T) contract.BuilderFixture {
		return contract.BuilderFixture{
			Builder: kubernetes.Builder{},
			Source: domain.BuildSource{
				Resolved:  domain.ResolvedSource{Commit: "0123456789abcdef0123456789abcdef01234567"},
				Dir:       sourceDir(t, "v1.36.0"),
				GoVersion: "1.26.2",
			},
			Target:         "cmd/kube-apiserver",
			OtherGoVersion: "1.27.1",
		}
	})
}

func TestPlanCommandAndBinary(t *testing.T) {
	dir := sourceDir(t, "v1.36.0")
	src := domain.BuildSource{Dir: dir, GoVersion: "1.26.2"}
	for _, name := range []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler"} {
		p, err := kubernetes.Builder{}.Plan(src, "cmd/"+name)
		if err != nil {
			t.Fatalf("Plan(%s): %v", name, err)
		}
		want := []string{"mise", "exec", "go@1.26.2", "--", "make", "WHAT=cmd/" + name, "DBG=1"}
		if !reflect.DeepEqual(p.Command.Args, want) {
			t.Errorf("args = %q, want %q", p.Command.Args, want)
		}
		if p.Binary != filepath.Join(dir, "_output", "bin", name) {
			t.Errorf("binary = %q", p.Binary)
		}
	}
}

// デバッグ用のビルドの変数は、参照先の hack/lib/golang.sh の書き方で選ぶ。
func TestPlanDebugVariables(t *testing.T) {
	tests := []struct {
		tag  string
		want []string
	}{
		{"v1.15.0", []string{"GOLDFLAGS=", "GOGCFLAGS=all=-N -l -D"}},
		{"v1.20.0", []string{"GOLDFLAGS=", "GOGCFLAGS=all=-N -l -D"}},
		{"v1.24.0", []string{"DBG=1", "GOGCFLAGS=-trimpath="}},
		{"v1.25.0", []string{"DBG=1"}},
		{"v1.36.0", []string{"DBG=1"}},
	}
	for _, tt := range tests {
		t.Run(tt.tag, func(t *testing.T) {
			p, err := kubernetes.Builder{}.Plan(domain.BuildSource{Dir: sourceDir(t, tt.tag), GoVersion: "1.26.2"}, "cmd/kube-apiserver")
			if err != nil {
				t.Fatal(err)
			}
			want := append([]string{"mise", "exec", "go@1.26.2", "--", "make", "WHAT=cmd/kube-apiserver"}, tt.want...)
			if !reflect.DeepEqual(p.Command.Args, want) {
				t.Errorf("args = %q, want %q", p.Command.Args, want)
			}
		})
	}
}

// 取り出したソースには .git がないので、バイナリに入れるバージョンは環境変数で渡す。作業ツリーでは make が git から決める。
func TestPlanVersionVariables(t *testing.T) {
	const commit = "8f1e5bf0b9729a899b8df86249b56e2c74aebc55"
	tests := []struct {
		name     string
		resolved domain.ResolvedSource
		edited   bool
		want     []string
	}{
		{"release tag", domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v1.36.8"}, Commit: commit}, false,
			[]string{"KUBE_GIT_COMMIT=" + commit, "KUBE_GIT_TREE_STATE=clean", "KUBE_GIT_VERSION=v1.36.8"}},
		{"release candidate", domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v1.37.0-rc.1"}, Commit: commit}, false,
			[]string{"KUBE_GIT_COMMIT=" + commit, "KUBE_GIT_TREE_STATE=clean", "KUBE_GIT_VERSION=v1.37.0-rc.1"}},
		{"branch", domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "release-1.36"}, Commit: commit}, false,
			[]string{"KUBE_GIT_COMMIT=" + commit, "KUBE_GIT_TREE_STATE=clean"}},
		{"edited source", domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v1.36.8"}, Commit: commit}, true,
			[]string{"KUBE_GIT_COMMIT=" + commit, "KUBE_GIT_TREE_STATE=dirty", "KUBE_GIT_VERSION=v1.36.8", "GOFLAGS=-overlay=/edits/a.json"}},
		{"working tree", domain.ResolvedSource{Commit: commit, WorkTree: "/src/kubernetes"}, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := domain.BuildSource{Resolved: tt.resolved, Dir: sourceDir(t, "v1.36.0"), GoVersion: "1.26.2"}
			if tt.edited {
				src.Edit, src.Overlay = "a", "/edits/a.json"
			}
			p, err := kubernetes.Builder{}.Plan(src, "cmd/kube-apiserver")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(p.Command.Env, tt.want) {
				t.Errorf("env = %q, want %q", p.Command.Env, tt.want)
			}
		})
	}
}

// v1.29 以前の make は、overlay のパスと違う場所でビルドするので、書き換えたソースが黙って無視される。計画の時点で誤りにする。
func TestPlanRejectsEditsInGOPATHBuilds(t *testing.T) {
	dir := sourceDir(t, "v1.25.0")
	src := domain.BuildSource{Dir: dir, GoVersion: "1.19", Edit: "abc", Overlay: filepath.Join(dir, "_kaidoku", "edits", "abc", "overlay.json")}
	if _, err := (kubernetes.Builder{}).Plan(src, "cmd/kube-apiserver"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Plan with an edit: error = %v, want ErrInvalidArgument", err)
	}
}

// デバッグ情報を残せない参照先は、ビルドを始める前に誤りにする。
func TestPlanRejectsUnknownBuildScripts(t *testing.T) {
	plan := func(dir string) error {
		_, err := kubernetes.Builder{}.Plan(domain.BuildSource{Dir: dir, GoVersion: "1.12.1"}, "cmd/kube-apiserver")
		return err
	}
	if err := plan(sourceDir(t, "v1.14.0")); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Plan for v1.14.0: error = %v, want ErrInvalidArgument", err)
	}
	if err := plan(t.TempDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Plan without hack/lib/golang.sh: error = %v, want fs.ErrNotExist", err)
	}
}

// v1.9 以前の kube-scheduler は plugin/cmd の下にある。make には対象をそのまま渡し、バイナリの場所は cmd の下のものと同じ。
func TestPlanTargetUnderAnotherDirectory(t *testing.T) {
	dir := sourceDir(t, "v1.36.0")
	p, err := kubernetes.Builder{}.Plan(domain.BuildSource{Dir: dir, GoVersion: "1.9.7"}, "plugin/cmd/kube-scheduler")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(p.Command.Args, "WHAT=plugin/cmd/kube-scheduler") || p.Binary != filepath.Join(dir, "_output", "bin", "kube-scheduler") {
		t.Errorf("args = %q, binary = %q", p.Command.Args, p.Binary)
	}
}

func TestPlanRejectsTargetsMakeCannotBuildHere(t *testing.T) {
	src := domain.BuildSource{Dir: t.TempDir(), GoVersion: "1.26.2"}
	for _, target := range []string{"kube-apiserver", "cmd", "cmd/", "cmd/a/b", "pkg/x", "/cmd/kube-apiserver", "../cmd/x", "cmd/../cmd/x", "cmd/x y", "cmd/x=1", "./cmd/x", "plugin/x", "a b/cmd/x", "a=b/cmd/x"} {
		_, err := kubernetes.Builder{}.Plan(src, target)
		if !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Plan(%q) error = %v, want ErrInvalidArgument", target, err)
		}
	}
}
