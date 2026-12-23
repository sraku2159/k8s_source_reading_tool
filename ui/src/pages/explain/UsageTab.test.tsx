import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { UiProvider } from "../../ui/UiProvider";
import { docsPlace, type DocPageAnswer, type UsageAnswer, type UsageQuery } from "./usage";
import { UsageTab } from "./UsageTab";

afterEach(cleanup);

const source = { version: "1.36", branch: "release-1.36", commit: "4808519c" } as UsageAnswer["source"];

const answer = {
  source,
  name: "Pod",
  pages: [
    {
      path: "content/en/docs/reference/kubernetes-api/core/pod-v1.md",
      title: "Pod",
      snippet: "Pod is a collection.",
      count: 3,
      primary: true,
    },
    {
      path: "content/en/docs/concepts/workloads/pods/pod-lifecycle.md",
      title: "Pod Lifecycle",
      snippet: "A Pod has phases.",
      count: 9,
      primary: false,
    },
  ],
} as UsageAnswer;

const pages: Record<string, DocPageAnswer> = {
  "content/en/docs/reference/kubernetes-api/core/pod-v1.md": {
    source,
    path: "content/en/docs/reference/kubernetes-api/core/pod-v1.md",
    title: "Pod",
    markdown:
      "## Pod {#Pod}\n\nSee [the lifecycle](docs:content/en/docs/concepts/workloads/pods/pod-lifecycle.md#phase) and [Go](https://go.dev/).\n",
    link: "https://github.com/kubernetes/website/blob/4808519c/content/en/docs/reference/kubernetes-api/core/pod-v1.md",
  } as DocPageAnswer,
  "content/en/docs/concepts/workloads/pods/pod-lifecycle.md": {
    source,
    path: "content/en/docs/concepts/workloads/pods/pod-lifecycle.md",
    title: "Pod Lifecycle",
    markdown: "## Phase\n\nA Pod moves through phases.\n",
    link: "",
  } as DocPageAnswer,
};

function query(overrides: Partial<UsageQuery> = {}): UsageQuery {
  return {
    key: "v1/Pod",
    component: "kube-apiserver",
    find: () => Promise.resolve(answer),
    open: (_version, path) =>
      pages[path] ? Promise.resolve(pages[path]) : Promise.reject(new ConnectError("no page", Code.NotFound)),
    ...overrides,
  };
}

function renderTab(q: UsageQuery) {
  return render(
    <UiProvider>
      <UsageTab query={q} />
    </UiProvider>,
  );
}

describe("UsageTab", () => {
  it("ページを並べ、押すと本文を読み、docs の中のリンクと戻るボタンで行き来する", async () => {
    const open = vi.fn(query().open);
    renderTab(query({ open }));
    expect(await screen.findByText(/release-1.36 ブランチの docs から、Pod が出てくるページ/)).toBeTruthy();
    expect(screen.getByText("Pod の説明のページ")).toBeTruthy();
    expect(screen.getByText(/2 ページあります。/)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Pod を開く" }));
    expect(await screen.findByRole("link", { name: "GitHub でこのファイルを開く" })).toBeTruthy();
    expect(open).toHaveBeenCalledWith(
      "1.36",
      "content/en/docs/reference/kubernetes-api/core/pod-v1.md",
      expect.anything(),
    );
    const web = screen.getByRole("link", { name: "Go" });
    expect(web.getAttribute("target")).toBe("_blank");
    expect(web.getAttribute("rel")).toBe("noopener noreferrer");

    fireEvent.click(screen.getByRole("button", { name: "the lifecycle" }));
    expect(await screen.findByText(/moves through phases/)).toBeTruthy();
    expect(screen.getByText(/concepts\/workloads\/pods\/pod-lifecycle.md です。/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "前に開いたページに戻る" }));
    expect(await screen.findByRole("link", { name: "GitHub でこのファイルを開く" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "一覧に戻る" }));
    expect(await screen.findByRole("button", { name: "Pod Lifecycle を開く" })).toBeTruthy();
  });

  it("まだビルドしていなければ、ビルドすれば探せることを出す", async () => {
    renderTab(query({ find: () => Promise.reject(new ConnectError("not built", Code.NotFound)) }));
    expect(await screen.findByText(/kube-apiserver をビルドすると/)).toBeTruthy();
  });

  it("ページがなければ、見つからなかったことを出す", async () => {
    renderTab(query({ find: () => Promise.resolve({ ...answer, pages: [] } as UsageAnswer) }));
    expect(await screen.findByText("公式ドキュメントに Pod が出てくるページは見つかりませんでした。")).toBeTruthy();
  });

  it("20 ページずつ出し、残りを出すボタンを置く", async () => {
    const many = Array.from({ length: 25 }, (_, i) => ({
      ...answer.pages[1],
      path: `content/en/docs/p${i}.md`,
      title: `Page ${i}`,
    }));
    renderTab(query({ find: () => Promise.resolve({ ...answer, pages: many } as UsageAnswer) }));
    expect(await screen.findByRole("button", { name: "次の 5 ページを出す（残り 5 ページ）" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Page 24 を開く" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "次の 5 ページを出す（残り 5 ページ）" }));
    expect(screen.getByRole("button", { name: "Page 24 を開く" })).toBeTruthy();
  });
});

describe("docsPlace", () => {
  it("docs の置き場所までを外す", () => {
    expect(docsPlace("content/en/docs/concepts/docs/a.md")).toBe("concepts/docs/a.md");
    expect(docsPlace("docs/concepts/a.md")).toBe("concepts/a.md");
    expect(docsPlace("other/a.md")).toBe("other/a.md");
  });
});
