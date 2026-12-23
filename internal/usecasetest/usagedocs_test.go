package usecasetest_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"
	docsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docssource/fake"
	sourcebrowserfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcebrowser/fake"
	sourcefetcherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcefetcher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceversion"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/docsite"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	usageDocsCommit = "4808519c4b6f2a1e0d6d2a5e3f1b9c7d8e0a1b2c"
	// usageCommitOld は、DefaultKubeBinaryVersion がない参照先（v1.30 以前）のコミット。
	usageCommitOld = "7c48c2bd72b9bf5c44d21d7338cc7bea77d0ad2a"
)

func newUsageDocs(t *testing.T) (*usecase.UsageDocs, *sourceList, *docsfake.Source) {
	t.Helper()
	repo := sourcefetcherfake.New(viewRemote, viewRemote)
	repo.Commit(domain.Commit{Hash: viewCommitA, Subject: "a"}, map[string]string{
		"staging/src/k8s.io/component-base/version/base.go": "package version\n\nvar (\n\tDefaultKubeBinaryVersion = \"1.36\"\n)\n",
	})
	repo.Commit(domain.Commit{Hash: viewCommitB, Subject: "b"}, map[string]string{"README.md": "no version\n"})
	repo.Commit(domain.Commit{Hash: usageCommitOld, Subject: "c"}, map[string]string{
		"staging/src/k8s.io/component-base/version/base.go": "package version\n",
		"CHANGELOG/CHANGELOG-1.29.md":                       "", "CHANGELOG/CHANGELOG-1.30.md": "",
	})
	docs := docsfake.New()
	docs.Add(domain.Docs{
		Version: domain.KubeVersion{Major: 1, Minor: 30}, Branch: "release-1.30", Commit: usageDocsCommit,
		Pages: []domain.DocFile{{Path: "content/en/docs/a.md", Content: []byte("---\ntitle: A\n---\nA Pod.\n")}},
	})
	docs.Add(domain.Docs{
		Version: domain.KubeVersion{Major: 1, Minor: 36}, Branch: "release-1.36", Commit: usageDocsCommit,
		RemoteURL: "https://github.com/kubernetes/website",
		Pages: []domain.DocFile{
			{Path: "content/en/docs/concepts/workloads/pods/_index.md", Content: []byte("---\ntitle: Pods\napi_metadata:\n- apiVersion: \"v1\"\n  kind: \"Pod\"\n---\nA Pod runs containers. See [Pod lifecycle](/docs/concepts/workloads/pods/pod-lifecycle/).\n")},
			{Path: "content/en/docs/concepts/workloads/pods/pod-lifecycle.md", Content: []byte("---\ntitle: Pod Lifecycle\n---\nPods follow a lifecycle. Pods are ephemeral. A Pod is scheduled once.\n")},
			{Path: "content/en/docs/tasks/run.md", Content: []byte("---\ntitle: Run a task\n---\nCreate Pods with kubectl. Pods. Pods. Pods.\n\nSet --max-pods on the kubelet.\n")},
			{Path: "content/en/docs/reference/command-line-tools-reference/kubelet.md", Content: []byte("---\ntitle: kubelet\ncontent_type: tool-reference\n---\n<tr>\n<td colspan=\"2\">--max-pods int32&nbsp;&nbsp;Default: 110</td>\n</tr>\n<tr>\n<td></td><td style=\"x\"><p>Number of Pods.</p></td>\n</tr>\n")},
			{Path: "content/en/docs/reference/command-line-tools-reference/feature-gates/SidecarContainers.md", Content: []byte("---\ntitle: SidecarContainers\ncontent_type: feature_gate\n---\nAllow sidecar containers.\n")},
		},
	})
	sources := &sourceList{}
	u, err := usecase.NewUsageDocs(sources, sourcebrowserfake.New(repo), docs, docsformat.Builtin, sourceversion.KubeVersionRules)
	if err != nil {
		t.Fatal(err)
	}
	return u, sources, docs
}

func paths(ms []docsite.Match) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = strings.TrimPrefix(m.Path, "content/en/docs/")
	}
	return out
}

// 種類は、api_metadata にあるページ、題名にあるページ、出てくる回数の多いページの順に並ぶ。バージョンは kube-apiserver の
// 参照先のもの。
func TestUsageDocsKind(t *testing.T) {
	u, sources, _ := newUsageDocs(t)
	pod := domain.GroupVersionKind{Version: "v1", Kind: "Pod"}
	if _, err := u.Kind(testContext(t), pod); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Kind before kube-apiserver is built: %v, want ErrNotFound", err)
	}
	sources.set(builtFrom("kube-apiserver", viewCommitA, viewDirA, false))
	got, err := u.Kind(testContext(t), pod)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"concepts/workloads/pods/_index.md", "concepts/workloads/pods/pod-lifecycle.md", "tasks/run.md", "reference/command-line-tools-reference/kubelet.md"}
	if strings.Join(paths(got.Pages), " ") != strings.Join(want, " ") {
		t.Errorf("Kind(Pod) pages = %q, want %q", paths(got.Pages), want)
	}
	if got.Name != "Pod" || got.Source.Branch != "release-1.36" || got.Source.Commit != usageDocsCommit || !got.Pages[0].Primary {
		t.Errorf("Kind(Pod) = name %q source %+v primary %v", got.Name, got.Source, got.Pages[0].Primary)
	}
	if _, err := u.Kind(testContext(t), domain.GroupVersionKind{Version: "v1"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Kind with an empty kind: %v, want ErrInvalidArgument", err)
	}
}

// DefaultKubeBinaryVersion がない参照先（v1.30 以前）でも、CHANGELOG のファイルの名前で決めたバージョンの docs から探す。
func TestUsageDocsVersionFromChangelog(t *testing.T) {
	u, sources, _ := newUsageDocs(t)
	sources.set(builtFrom("kube-apiserver", usageCommitOld, viewDirB, false))
	got, err := u.Kind(testContext(t), domain.GroupVersionKind{Version: "v1", Kind: "Pod"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Source.Branch != "release-1.30" || len(got.Pages) != 1 {
		t.Errorf("Kind(Pod) = source %+v pages %q, want release-1.30 and 1 page", got.Source, paths(got.Pages))
	}
}

// 直下の docs/ に Jekyll の形で置いたページ（v1.9 以前）も、探して読める。
func TestUsageDocsReadsJekyllPages(t *testing.T) {
	u, sources, docs := newUsageDocs(t)
	v := domain.KubeVersion{Major: 1, Minor: 30}
	docs.Add(domain.Docs{
		Version: v, Branch: "release-1.30", Commit: usageDocsCommit, RemoteURL: "https://github.com/kubernetes/website",
		Pages: []domain.DocFile{
			{Path: "docs/concepts/pod.md", Content: []byte("---\ntitle: Pods\n---\n{% capture body %}\nA Pod in {{page.version}}.\n{% endcapture %}\n{% include unknown.html %}\n")},
			{Path: "docs/reference/generated/kube-apiserver.md", Content: []byte("---\ntitle: kube-apiserver\n---\n```\n      --max-pods int   Pods.\n```\n")},
		},
	})
	sources.set(builtFrom("kube-apiserver", usageCommitOld, viewDirB, false))
	kind, err := u.Kind(testContext(t), domain.GroupVersionKind{Version: "v1", Kind: "Pod"})
	if err != nil {
		t.Fatal(err)
	}
	if len(kind.Pages) != 2 || kind.Pages[0].Path != "docs/concepts/pod.md" || kind.Pages[0].Snippet != "A Pod in v1.30." {
		t.Errorf("Kind(Pod) pages = %+v", kind.Pages)
	}
	flag, err := u.Flag(testContext(t), "kube-apiserver", "max-pods")
	if err != nil || len(flag.Pages) != 1 || !flag.Pages[0].Primary {
		t.Errorf("Flag(max-pods) = %+v, %v; want the generated page as primary", flag.Pages, err)
	}
	page, err := u.Page(testContext(t), v, "docs/concepts/pod.md")
	if err != nil {
		t.Fatal(err)
	}
	want := "A Pod in v1.30.\n\n> **省いた所:** `{% include unknown.html %}` は、このツールでは表示できない書き方なので、省きました。" +
		"[元のページ](https://github.com/kubernetes/website/blob/" + usageDocsCommit + "/docs/concepts/pod.md?plain=1#L7)で読めます。\n"
	if page.Markdown != want {
		t.Errorf("Markdown =\n%s\nwant\n%s", page.Markdown, want)
	}
}

// 参照先にバージョンがなければ ErrNotFound。
func TestUsageDocsWithoutVersion(t *testing.T) {
	u, sources, _ := newUsageDocs(t)
	sources.set(builtFrom("kube-apiserver", viewCommitB, viewDirB, false))
	if _, err := u.FeatureGate(testContext(t), "SidecarContainers"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("FeatureGate without a version in the source: %v, want ErrNotFound", err)
	}
}

// feature gate のページは回数が 0 でも先頭。起動オプションは、そのコンポーネントの一覧を先頭に、その行の文章を出す。
func TestUsageDocsFeatureGateAndFlag(t *testing.T) {
	u, sources, _ := newUsageDocs(t)
	sources.set(builtFrom("kube-apiserver", viewCommitA, viewDirA, false), builtFrom("kubelet", viewCommitA, viewDirA, false))
	gate, err := u.FeatureGate(testContext(t), "SidecarContainers")
	if err != nil {
		t.Fatal(err)
	}
	if len(gate.Pages) != 1 || !gate.Pages[0].Primary || gate.Pages[0].Snippet != "Allow sidecar containers." {
		t.Errorf("FeatureGate = %+v", gate.Pages)
	}
	flag, err := u.Flag(testContext(t), "kubelet", "max-pods")
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(flag.Pages); strings.Join(got, " ") != "reference/command-line-tools-reference/kubelet.md tasks/run.md" {
		t.Errorf("Flag pages = %q", got)
	}
	if flag.Name != "--max-pods" || !strings.HasPrefix(flag.Pages[0].Snippet, "--max-pods int32 Default: 110 Number of Pods.") {
		t.Errorf("Flag = name %q snippet %q", flag.Name, flag.Pages[0].Snippet)
	}
	if _, err := u.Flag(testContext(t), "kube-scheduler", "max-pods"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Flag of a component not built: %v, want ErrNotFound", err)
	}
}

// 本文は Markdown に直し、docs の中のリンクは docs: の形にする。
func TestUsageDocsPage(t *testing.T) {
	u, _, _ := newUsageDocs(t)
	v := domain.KubeVersion{Major: 1, Minor: 36}
	got, err := u.Page(testContext(t), v, "content/en/docs/concepts/workloads/pods/_index.md")
	if err != nil {
		t.Fatal(err)
	}
	if want := "A Pod runs containers. See [Pod lifecycle](docs:content/en/docs/concepts/workloads/pods/pod-lifecycle.md).\n"; got.Markdown != want {
		t.Errorf("Markdown = %q, want %q", got.Markdown, want)
	}
	if got.Title != "Pods" || got.Link != "https://github.com/kubernetes/website/blob/"+usageDocsCommit+"/content/en/docs/concepts/workloads/pods/_index.md" {
		t.Errorf("Page = title %q link %q", got.Title, got.Link)
	}
	if _, err := u.Page(testContext(t), v, "content/en/docs/missing.md"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Page of a missing page: %v, want ErrNotFound", err)
	}
	if _, err := u.Page(testContext(t), domain.KubeVersion{Major: 1, Minor: 99}, "content/en/docs/concepts/workloads/pods/_index.md"); err == nil {
		t.Error("Page of a version without docs succeeded")
	}
}

// 読み方が変わったら、同じバージョンとコミットの docs でも、新しい読み方で直す。
func TestUsageDocsFollowsTheCurrentFormat(t *testing.T) {
	docs := docsfake.New()
	docs.Add(domain.Docs{
		Version: domain.KubeVersion{Major: 1, Minor: 36}, Branch: "release-1.36", Commit: usageDocsCommit,
		Pages: []domain.DocFile{{Path: "content/en/docs/a.md", Content: []byte("---\ntitle: A\n---\n## {{% heading \"whatsnext\" %}}\n")}},
	})
	format := domain.DocsFormat{
		Branches: []string{"main"},
		Layouts: []domain.DocsLayout{{
			Syntax: domain.SyntaxHugo, PagesDir: "content/en/docs",
			Shortcodes: []domain.DocShortcode{{Name: "heading", Render: domain.RenderHeading}},
		}},
	}
	u, err := usecase.NewUsageDocs(&sourceList{}, sourcebrowserfake.New(sourcefetcherfake.New(viewRemote, viewRemote)), docs, func() domain.DocsFormat { return format }, sourceversion.KubeVersionRules)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"What's next", "Next steps"} {
		layout := format.Layouts[0]
		layout.Headings = []domain.DocHeading{{Name: "whatsnext", Text: text}}
		format.Layouts = []domain.DocsLayout{layout}
		p, err := u.Page(testContext(t), domain.KubeVersion{Major: 1, Minor: 36}, "content/en/docs/a.md")
		if err != nil || !strings.Contains(p.Markdown, text) {
			t.Errorf("Page = %q, %v; want the heading %q", p.Markdown, err, text)
		}
	}
	if _, err := usecase.NewUsageDocs(&sourceList{}, sourcebrowserfake.New(sourcefetcherfake.New(viewRemote, viewRemote)), docs, nil, sourceversion.KubeVersionRules); err == nil {
		t.Error("NewUsageDocs without a format succeeded")
	}
	if _, err := usecase.NewUsageDocs(&sourceList{}, sourcebrowserfake.New(sourcefetcherfake.New(viewRemote, viewRemote)), docs, func() domain.DocsFormat { return format }, nil); err == nil {
		t.Error("NewUsageDocs without versions succeeded")
	}
}
