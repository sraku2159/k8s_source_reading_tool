package usecase

import (
	"fmt"
	"testing"
)

// informer を取り出すメソッドは、戻り値の型の名前がバージョンで違っても、実装が返す構造体で見つける。
func TestInformerAccessor(t *testing.T) {
	const impl = `
func (v *version) Pods() %[1]sPodInformer {
	return &podInformer{factory: v.factory}
}

func (v *version) PodTemplates() %[1]sPodTemplateInformer {
	return &podTemplateInformer{factory: v.factory}
}

func (v *version) CSIDrivers() %[1]sCSIDriverInformer {
	return &cSIDriverInformer{factory: v.factory}
}
`
	for name, prefix := range map[string]string{"v1.37 and older": "", "v1.38": "Typed"} {
		content := []byte("package v1\n\ntype Interface interface {\n" +
			"\t// Pods returns a PodInformer.\n" +
			"\tPods() " + prefix + "PodInformer\n" +
			"\tPodTemplates() " + prefix + "PodTemplateInformer\n" +
			"\tCSIDrivers() " + prefix + "CSIDriverInformer\n}\n" + fmt.Sprintf(impl, prefix))
		for kind, want := range map[string]int{"Pod": 5, "PodTemplate": 6, "CSIDriver": 7, "Node": 0, "": 0} {
			line, col, ok := InformerAccessor(content, kind)
			if ok != (want != 0) || line != want || ok && col != 2 {
				t.Errorf("%s, %q: got %d:%d %v, want line %d", name, kind, line, col, ok, want)
			}
		}
	}
	if _, _, ok := InformerAccessor([]byte("not go"), "Pod"); ok {
		t.Error("found an accessor in a file that cannot be parsed")
	}
}

func TestFlagVariable(t *testing.T) {
	content := []byte("package options\n\n" +
		"func (o *Options) AddFlags(fs *pflag.FlagSet) {\n" +
		"\tfs.Int32Var(&o.Generic.ConcurrentSyncs, \"concurrent-deployment-syncs\", o.Generic.ConcurrentSyncs, \"help\")\n" +
		"\tfs.DurationVar(&o.Lease,\n" +
		"\t\t\"lease-duration\", 15, \"help\")\n" +
		"\tfs.String(\"no-variable\", \"\", \"help\")\n" +
		"}\n")
	cases := []struct {
		name      string
		line      int
		wantLine  int
		wantCol   int
		wantFound bool
	}{
		// &o.Generic.ConcurrentSyncs の ConcurrentSyncs の列。
		{"concurrent-deployment-syncs", 4, 4, 25, true},
		// 呼び出しを2行に分けた書き方は、上の行の変数を使う。
		{"lease-duration", 6, 5, 20, true},
		{"no-variable", 7, 0, 0, false},
		// 行に名前の文字列がなければ探さない。
		{"concurrent-deployment-syncs", 5, 0, 0, false},
	}
	for _, c := range cases {
		line, col, ok := FlagVariable(content, c.line, c.name)
		if ok != c.wantFound || line != c.wantLine || col != c.wantCol {
			t.Errorf("FlagVariable(%s, line %d) = %d:%d %v, want %d:%d %v", c.name, c.line, line, col, ok, c.wantLine, c.wantCol, c.wantFound)
		}
	}
}

func TestIgnoredReferenceFile(t *testing.T) {
	ignored := []string{"pkg/controller/deployment/sync_test.go", "test/e2e/apps/deployment.go",
		"staging/src/k8s.io/client-go/kubernetes/fake/clientset.go", "pkg/controller/testutil/test_utils.go"}
	for _, p := range ignored {
		if !IgnoredReferenceFile(p) {
			t.Errorf("%s should be ignored", p)
		}
	}
	if IgnoredReferenceFile("pkg/controller/deployment/deployment_controller.go") {
		t.Errorf("a controller file should not be ignored")
	}
}

func TestEnclosingFunc(t *testing.T) {
	content := []byte("package c\n\n" +
		"var x = y.Pods()\n\n" +
		"func NewController() {\n\t_ = f.Pods()\n}\n\n" +
		"func (c *Controller[T]) sync() {\n\t_ = f.Pods()\n}\n")
	ranges := funcRanges(content)
	for line, want := range map[int]string{3: "", 6: "NewController", 10: "(*Controller).sync"} {
		if got := enclosingFunc(ranges, line); got != want {
			t.Errorf("line %d: got %q, want %q", line, got, want)
		}
	}
	if funcRanges([]byte("not go")) != nil {
		t.Errorf("a file that is not Go should give no ranges")
	}
}
