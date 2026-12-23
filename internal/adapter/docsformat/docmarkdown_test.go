package docsformat_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/docsformat"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/docsite"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func testSite() docsite.Site {
	return docsite.New(domain.Docs{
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
			// 終わりの行の字下げがないと、項目がそこで終わったことになり、続きの文と次の項目がコードとして表示される（#915）。
			name: "code blocks in a list keep the indent of the closing fence",
			body: "1. Create it:\n\n   ```shell\n   kubectl apply\n   ```\n\n   The output is:\n\n1. Next.\n",
			want: "1. Create it:\n\n   ```shell\n   kubectl apply\n   ```\n\n   The output is:\n\n1. Next.\n",
		},
		{
			name: "fences closed on the same line are inline code",
			body: "```kubectl -A```\n\nLists all namespaces.\n\n```shell\nkubectl get\n```\n",
			want: "`kubectl -A`\n\nLists all namespaces.\n\n```shell\nkubectl get\n```\n",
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
			got := testSite().Markdown(docsite.Page{Path: pods, ContentType: tc.contentType, Body: tc.body})
			if got != tc.want {
				t.Errorf("Markdown =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// 組み込みの読み方で、release-1.9 までのページ（Jekyll）の本文を直した結果を確かめる。
func TestDocMarkdownOfJekyll(t *testing.T) {
	const body = `---
title: Run a Pod
---

{% capture overview %}
{% assign for_k8s_version="v1.8" %}{% include feature-state-alpha.md %}

Run a {% glossary_tooltip term_id="pod" %} with [kubelet](/docs/reference/generated/kubelet/).
See the [source](https://github.com/kubernetes/kubernetes/tree/{{page.githubbranch}}/pkg).
{% endcapture %}

{% capture prerequisites %}
{% include task-tutorial-prereqs.md %}
{% endcapture %}

{% capture steps %}
{% include code.html language="yaml" file="pod.yaml" ghlink="/docs/tasks/pod.yaml" %}

**Note:** Pods are {% glossary_definition term_id="pod" length="short" %}
{: .note}

{% for x in site.data.x %}{{ x }}{% endfor %}
{% endcapture %}

{% capture whatsnext %}
* Read more.
{% endcapture %}

{% include templates/task.md %}
`
	const want = "*FEATURE STATE: `Kubernetes v1.8 [alpha]`*\n\n" +
		"Run a Pod with [kubelet](docs:docs/reference/generated/kubelet.md).\n" +
		"See the [source](https://github.com/kubernetes/kubernetes/tree/release-1.9/pkg).\n\n" +
		"## Before you begin\n\nYou need a cluster.\n\n" +
		"`tasks/pod.yaml`\n\n```yaml\nkind: Pod\n```\n\n" +
		"> **Note:** Pods are The smallest object.\n\n" +
		"> **省いた所:** `{% for x in site.data.x %}` は、このツールでは表示できない書き方なので、省きました。\n\n" +
		"## What's next\n\n* Read more.\n"
	site := docsite.New(domain.Docs{
		Version: domain.KubeVersion{Major: 1, Minor: 9},
		Pages: []domain.DocFile{
			{Path: "docs/tasks/run.md", Content: []byte(body)},
			{Path: "docs/reference/generated/kubelet.md"},
		},
		Examples: []domain.DocFile{{Path: "docs/tasks/pod.yaml", Content: []byte("kind: Pod\n")}},
		Partials: []domain.DocFile{
			{Path: "_data/glossary/pod.yaml", Content: []byte("id: pod\nname: Pod\nshort-description: >\n  The smallest object.\n")},
			{Path: "_includes/task-tutorial-prereqs.md", Content: []byte("You need a cluster.\n")},
		},
	}, docsformat.Builtin())
	if got := site.Markdown(site.Pages[0]); got != want {
		t.Errorf("Markdown =\n%s\nwant\n%s", got, want)
	}
}
