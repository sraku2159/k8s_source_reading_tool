package domain_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// searchLayout は、文章の切り出しで用語の文字を残し、起動オプションと feature gate のページを先に並べる読み方。
var searchLayout = domain.DocsLayout{
	Syntax: domain.SyntaxHugo, PagesDir: "content/en/docs",
	FlagPages:        []string{"reference/flags/{component}.md", "admin/{component}.md"},
	FeatureGatePages: []string{"reference/gates/{name}.md", "reference/all-gates.md"},
	Shortcodes:       []domain.DocShortcode{{Name: "glossary_tooltip", Render: domain.RenderGlossary}},
}

func TestParseDocPage(t *testing.T) {
	for _, tc := range []struct {
		name, path, content string
		want                domain.DocPage
	}{
		{
			name: "api metadata as a list",
			path: "content/en/docs/concepts/workloads/pods/_index.md",
			content: "---\nreviewers:\n- erictune\ntitle: Pods\napi_metadata:\n- apiVersion: \"v1\"\n  kind: \"Pod\"\n" +
				"- apiVersion: \"apps/v1\"\n  kind: 'Deployment'\ncontent_type: concept\n---\nbody\n",
			want: domain.DocPage{Title: "Pods", ContentType: "concept", Body: "body\n", APIMetadata: []domain.DocAPIMetadata{
				{APIVersion: "v1", Kind: "Pod"}, {APIVersion: "apps/v1", Kind: "Deployment"}}},
		},
		{
			name: "api metadata as one item",
			path: "content/en/docs/reference/kubernetes-api/apps/deployment-v1.md",
			content: "---\napi_metadata:\n  apiVersion: \"apps/v1\"\n  import: \"k8s.io/api/apps/v1\"\n  kind: \"Deployment\"\n" +
				"content_type: \"api_reference\"\ntitle: \"Deployment\"\n---\n\nbody",
			want: domain.DocPage{Title: "Deployment", ContentType: "api_reference", Body: "\nbody",
				APIMetadata: []domain.DocAPIMetadata{{APIVersion: "apps/v1", Kind: "Deployment"}}},
		},
		{
			name:    "no front matter",
			path:    "content/en/docs/tasks/_index.md",
			content: "# Tasks\n",
			want:    domain.DocPage{Title: "tasks", Body: "# Tasks\n"},
		},
		{
			name:    "no title",
			path:    "content/en/docs/tasks/run.md",
			content: "---\ncontent_type: task\n---\n",
			want:    domain.DocPage{Title: "run", ContentType: "task"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.want.Path = tc.path
			got := domain.ParseDocPage(domain.DocFile{Path: tc.path, Content: []byte(tc.content)})
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ParseDocPage = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func page(path, title, contentType, body string, meta ...domain.DocAPIMetadata) domain.DocPage {
	return domain.DocPage{Path: searchLayout.PagesDir + "/" + path, Title: title, ContentType: contentType, Body: body, APIMetadata: meta}
}

func searchPaths(ms []domain.DocMatch) string {
	var out []string
	for _, m := range ms {
		out = append(out, strings.TrimPrefix(m.Path, searchLayout.PagesDir+"/"))
	}
	return strings.Join(out, " ")
}

func TestKindDocQuery(t *testing.T) {
	pages := []domain.DocPage{
		page("a/many.md", "Many", "task", "Pods Pods Pods Pods. A PodTemplate is not a Pod."),
		page("a/title.md", "Pod Lifecycle", "concept", "A Pod."),
		page("a/concept.md", "Pods", "concept", "", domain.DocAPIMetadata{APIVersion: "v1", Kind: "Pod"}),
		page("ref/pod-v1.md", "Pod", "api_reference", "Pod {#Pod}", domain.DocAPIMetadata{APIVersion: "v1", Kind: "Pod"}),
		page("a/other-group.md", "Other", "api_reference", "", domain.DocAPIMetadata{APIVersion: "example.com/v1", Kind: "Pod"}),
		page("a/comment.md", "Comment", "task", "<!-- Pod -->\nnothing"),
		page("a/none.md", "None", "task", "PodTemplate podSpec"),
	}
	q, err := domain.KindDocQuery(domain.GroupVersionKind{Version: "v1", Kind: "Pod"})
	if err != nil {
		t.Fatal(err)
	}
	got := q.Search(pages, searchLayout)
	if want := "ref/pod-v1.md a/concept.md a/title.md a/many.md"; searchPaths(got) != want {
		t.Errorf("Search = %q, want %q", searchPaths(got), want)
	}
	if got[3].Count != 5 || !got[0].Primary || !got[1].Primary || got[2].Primary {
		t.Errorf("Search = %+v", got)
	}
	// 同じ種類の、ほかの API バージョンの API リファレンスは、同じ API バージョンのものよりあと。
	v2, _ := domain.KindDocQuery(domain.GroupVersionKind{Group: "autoscaling", Version: "v2", Kind: "HorizontalPodAutoscaler"})
	hpa := []domain.DocPage{
		page("ref/hpa-v1.md", "HorizontalPodAutoscaler", "api_reference", "", domain.DocAPIMetadata{APIVersion: "autoscaling/v1", Kind: "HorizontalPodAutoscaler"}),
		page("ref/hpa-v2.md", "HorizontalPodAutoscaler", "api_reference", "", domain.DocAPIMetadata{APIVersion: "autoscaling/v2", Kind: "HorizontalPodAutoscaler"}),
	}
	if got := searchPaths(v2.Search(hpa, searchLayout)); got != "ref/hpa-v2.md ref/hpa-v1.md" {
		t.Errorf("Search(HPA v2) = %q", got)
	}
	// y で終わる種類は ies の複数形も数える。
	np, _ := domain.KindDocQuery(domain.GroupVersionKind{Group: "networking.k8s.io", Version: "v1", Kind: "NetworkPolicy"})
	if got := np.Search([]domain.DocPage{page("a.md", "A", "", "NetworkPolicies and a NetworkPolicy.")}, searchLayout); len(got) != 1 || got[0].Count != 2 {
		t.Errorf("Search(NetworkPolicy) = %+v", got)
	}
	if _, err := domain.KindDocQuery(domain.GroupVersionKind{Version: "v1", Kind: "Pod)"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("KindDocQuery with a bad kind: %v, want ErrInvalidArgument", err)
	}
}

func TestFeatureGateAndFlagDocQuery(t *testing.T) {
	gate, err := domain.FeatureGateDocQuery("SidecarContainers")
	if err != nil {
		t.Fatal(err)
	}
	pages := []domain.DocPage{
		page("a.md", "A", "", "Enable SidecarContainers. SidecarContainersX is another."),
		page("reference/gates/SidecarContainers.md", "SidecarContainers", "feature_gate", "Allow sidecars."),
	}
	got := gate.Search(pages, searchLayout)
	if searchPaths(got) != "reference/gates/SidecarContainers.md a.md" || got[1].Count != 1 {
		t.Errorf("Search(gate) = %+v", got)
	}
	// すべての feature gate を並べたページは、その名前があるときだけ先に並べる。
	list := []domain.DocPage{page("a.md", "A", "", "SidecarContainers"), page("reference/all-gates.md", "Gates", "", "`SidecarContainers` | alpha")}
	if got := gate.Search(list, searchLayout); searchPaths(got) != "reference/all-gates.md a.md" || !got[0].Primary {
		t.Errorf("Search(gate in the list) = %+v", got)
	}
	list[1].Body = "`Other` | alpha"
	if got := gate.Search(list, searchLayout); searchPaths(got) != "a.md" {
		t.Errorf("Search(gate not in the list) = %+v", got)
	}
	flag, err := domain.FlagDocQuery("kube-apiserver", "max-requests-inflight")
	if err != nil {
		t.Fatal(err)
	}
	pages = []domain.DocPage{
		page("a.md", "A", "", "Use --max-requests-inflight=400, not --max-requests-inflight-x or x--max-requests-inflight."),
		page("reference/flags/kube-apiserver.md", "kube-apiserver", "tool-reference",
			"<tr>\n<td colspan=\"2\">--max-mutating-requests-inflight int</td>\n</tr>\n<tr>\n<td></td><td><p>This and --max-requests-inflight are summed.</p></td>\n</tr>\n\n"+
				"<tr>\n<td colspan=\"2\">--max-requests-inflight int&nbsp;&nbsp;Default: 400</td>\n</tr>\n<tr>\n<td></td><td><p>Limits requests.</p></td>\n</tr>\n"),
	}
	got = flag.Search(pages, searchLayout)
	if searchPaths(got) != "reference/flags/kube-apiserver.md a.md" || got[1].Count != 1 || got[0].Count != 2 {
		t.Errorf("Search(flag) = %+v", got)
	}
	// 一覧のページでは、その起動オプションの行の文章を出す。
	if want := "--max-requests-inflight int Default: 400 Limits requests."; got[0].Snippet != want {
		t.Errorf("Snippet = %q, want %q", got[0].Snippet, want)
	}
	for _, bad := range []string{"", "-v", "a b", "x;y"} {
		if _, err := domain.FlagDocQuery("kubelet", bad); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("FlagDocQuery(%q): %v, want ErrInvalidArgument", bad, err)
		}
	}
	if _, err := domain.FeatureGateDocQuery("A-B"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("FeatureGateDocQuery(A-B): %v, want ErrInvalidArgument", err)
	}
}

func TestDocQuerySnippet(t *testing.T) {
	q, _ := domain.KindDocQuery(domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"})
	for _, tc := range []struct {
		name, body, want string
	}{
		{"paragraph", "Intro.\n\nYou can use a {{< glossary_tooltip text=\"Deployment\"\nterm_id=\"deployment\" >}} to run\n[Pods](/docs/pods/) &amp; more, and to roll them out.\n\nLater.",
			"You can use a Deployment to run Pods & more, and to roll them out."},
		{"heading and html", "## The <code>Deployment</code> object\n\nA short one.", "The Deployment object A short one."},
		{"only in a shortcode", "{{< feature-state for_k8s_version=\"v1.30\" feature_gate_name=\"Deployment\" >}}\n\nA Deployment manages ReplicaSets and their Pods across rolling updates.",
			"A Deployment manages ReplicaSets and their Pods across rolling updates."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := q.Search([]domain.DocPage{page("a.md", "A", "", tc.body)}, searchLayout)
			if len(got) != 1 || got[0].Snippet != tc.want {
				t.Errorf("Snippet = %+v, want %q", got, tc.want)
			}
		})
	}
	long := strings.Repeat("word ", 200) + "Deployment " + strings.Repeat("tail ", 200)
	got := q.Search([]domain.DocPage{page("a.md", "A", "", long)}, searchLayout)
	s := got[0].Snippet
	if n := len([]rune(s)); n > domain.DocSnippetLength+2 || !strings.Contains(s, "Deployment") || !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "…") {
		t.Errorf("long Snippet = %q (%d)", s, len([]rune(s)))
	}
}
