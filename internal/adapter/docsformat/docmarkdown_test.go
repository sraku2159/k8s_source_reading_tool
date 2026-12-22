package docsformat_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func testSite() domain.DocSite {
	return domain.NewDocSite(domain.Docs{
		Version: domain.KubeVersion{Major: 1, Minor: 36},
		Pages: []domain.DocFile{
			{Path: "content/en/docs/concepts/workloads/pods/_index.md"},
			{Path: "content/en/docs/concepts/workloads/pods/pod-lifecycle.md"},
			{Path: "content/en/docs/concepts/overview/working-with-objects/names.md"},
		},
		Examples: []domain.DocFile{{Path: "content/en/examples/pods/simple-pod.yaml", Content: []byte("kind: Pod\n")}},
	}, docsformat.Builtin())
}

// 組み込みの読み方（docs.yaml）で、ページの本文を直した結果を確かめる。
func TestDocMarkdown(t *testing.T) {
	const pods = "content/en/docs/concepts/workloads/pods/_index.md"
	for _, tc := range []struct {
		name, contentType, body, want string
	}{
		{
			name: "comments, glossary and headings",
			body: "<!-- overview -->\nA {{< glossary_tooltip text=\"Pod\"\nterm_id=\"pod\" >}} and a {{< glossary_tooltip term_id=\"node\" >}}.\n\n" +
				"## {{% heading \"prerequisites\" %}}\n\nText {{< skew currentVersion >}}, {{< skew currentVersionAddMinor -1 >}}, {{< param \"version\" >}}.\n",
			want: "A Pod and a node.\n\n## Before you begin\n\nText 1.36, 1.35, v1.36.\n",
		},
		{
			name: "links",
			body: "[life](/docs/concepts/workloads/pods/pod-lifecycle/#phase), [here](#a), [rel](pod-lifecycle/), " +
				"[names]({{< ref \"/docs/concepts/overview/working-with-objects/names.md#dns\" >}}), [blog](/blog/2024/), [go](https://go.dev/)\n",
			want: "[life](docs:content/en/docs/concepts/workloads/pods/pod-lifecycle.md#phase), [here](docs:" + pods + "#a), " +
				"[rel](docs:content/en/docs/concepts/workloads/pods/pod-lifecycle.md), " +
				"[names](docs:content/en/docs/concepts/overview/working-with-objects/names.md#dns), [blog](https://kubernetes.io/blog/2024/), [go](https://go.dev/)\n",
		},
		{
			name: "callout",
			body: "{{< note >}}\nFirst line.\nSecond line.\n{{< /note >}}\nAfter.\n",
			want: "> **Note:**\n> First line.\n> Second line.\n\nAfter.\n",
		},
		{
			name: "code sample and code blocks",
			body: "{{% code_sample file=\"pods/simple-pod.yaml\" %}}\n\n{{% code_sample language=\"json\" file=\"missing.json\" %}}\n\n" +
				"```shell\nkubectl get pod <pod-name> {{< skew currentVersion >}} {{< note >}}\n```\n",
			want: "`pods/simple-pod.yaml`\n\n```yaml\nkind: Pod\n```\n\n*(Example file: `missing.json`)*\n\n```shell\nkubectl get pod <pod-name> 1.36 {{< note >}}\n```\n",
		},
		{
			name: "mermaid, feature state, tabs and html",
			body: "{{< mermaid >}}\ngraph LR; A-->B\n{{< /mermaid >}}\n{{< feature-state for_k8s_version=\"v1.29\" state=\"beta\" >}}\n" +
				"{{< tabs name=\"t\" >}}\n{{% tab name=\"Linux\" %}}\nRun it.\n{{% /tab %}}\n{{< /tabs >}}\n" +
				"Use <code>kubectl</code> on <b>each</b> node<br>now &amp; `get <pod-name>`.\n",
			want: "```mermaid\ngraph LR; A-->B\n```\n*FEATURE STATE: `Kubernetes v1.29 [beta]`*\n\n**Linux**\n\nRun it.\n\n" +
				"Use `kubectl` on **each** node\nnow & `get <pod-name>`.\n",
		},
		{
			name:        "tool reference",
			contentType: "tool-reference",
			body: "<table>\n<tbody>\n<tr>\n<td colspan=\"2\">--max-pods int32&nbsp;&nbsp;&nbsp;Default: 110</td>\n</tr>\n<tr>\n" +
				"<td></td><td style=\"line-height: 130%;\"><p>Number of Pods that can run on this kubelet.</p></td>\n</tr>\n</tbody>\n</table>\n",
			want: "#### `--max-pods int32 Default: 110`\n\nNumber of Pods that can run on this kubelet.\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := testSite().DocMarkdown(domain.DocPage{Path: pods, ContentType: tc.contentType, Body: tc.body})
			if got != tc.want {
				t.Errorf("DocMarkdown =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
