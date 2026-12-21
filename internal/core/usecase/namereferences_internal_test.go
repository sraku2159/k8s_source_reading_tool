package usecase

import "testing"

func TestInformerInterfaceFile(t *testing.T) {
	cases := map[string]string{
		"staging/src/k8s.io/api/core/v1/types.go":                "staging/src/k8s.io/client-go/informers/core/v1/interface.go",
		"staging/src/k8s.io/api/apps/v1/types.go":                "staging/src/k8s.io/client-go/informers/apps/v1/interface.go",
		"staging/src/k8s.io/api/apiserverinternal/v1alpha1/t.go": "staging/src/k8s.io/client-go/informers/apiserverinternal/v1alpha1/interface.go",
		"pkg/apis/core/types.go":                                 "",
		"staging/src/k8s.io/api/types.go":                        "",
	}
	for in, want := range cases {
		if got := InformerInterfaceFile(in); got != want {
			t.Errorf("InformerInterfaceFile(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInformerAccessor(t *testing.T) {
	content := []byte("package v1\n\ntype Interface interface {\n" +
		"\t// Pods returns a PodInformer.\n" +
		"\tPods() PodInformer\n" +
		"\t// PodTemplates returns a PodTemplateInformer.\n" +
		"\tPodTemplates() PodTemplateInformer\n}\n")
	if line, col, ok := InformerAccessor(content, "Pod"); !ok || line != 5 || col != 2 {
		t.Errorf("Pod: got %d:%d %v, want 5:2", line, col, ok)
	}
	if line, _, ok := InformerAccessor(content, "PodTemplate"); !ok || line != 7 {
		t.Errorf("PodTemplate: got line %d %v, want 7 (not the Pod line)", line, ok)
	}
	if _, _, ok := InformerAccessor(content, "Node"); ok {
		t.Errorf("Node: found an accessor that is not there")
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
