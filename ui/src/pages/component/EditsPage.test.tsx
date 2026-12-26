import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { SourceEditAuthor } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const kcm = "kube-controller-manager";
const url = `/components/${kcm}/edits`;

const edits = [
  {
    id: "traced0000001",
    commit: "abc123",
    author: SourceEditAuthor.HUMAN,
    note: "ログを足した",
    createdAt: timestampFromMs(2_000),
    files: [{ path: "pkg/controller/deployment/deployment_controller.go" }],
  },
  { id: "untraced00001", commit: "abc123", createdAt: timestampFromMs(3_000), files: [{ path: "a.go" }] },
];

const traces = Array.from({ length: 7 }, (_, i) => ({
  id: `t${String(i)}`,
  startedAt: timestampFromMs(10_000 + i),
  object: { gvk: { group: "apps", version: "v1", kind: "Deployment" }, namespace: "default", name: `web-${String(i)}` },
  edits: { [kcm]: "traced0000001" },
}));

describe("EditsPage", () => {
  it("puts the version with traces first and keeps the others in a closed group", async () => {
    const transport = createFakeTransport({
      sourceEdits: { listSourceEdits: (req) => (req.component === kcm ? { edits } : {}) },
      traces: { listTraces: () => ({ traces }) },
    });
    renderAt(routes, url, transport);

    const traced = await screen.findByRole("region", { name: "トレースを取ったバージョン" });
    const card = within(traced).getByRole("article", { name: "バージョン traced000000" });
    expect(card.textContent).toContain("ログを足した");
    expect(card.textContent).toContain("に読む画面で作成");
    expect(within(card).getByRole("list", { name: "書き換えたファイル" }).textContent).toContain(
      "pkg/controller/deployment/deployment_controller.go",
    );
    // 新しいトレースから5件だけ出し、残りはボタンで出す。
    const links = () => within(card).getAllByRole("link");
    expect(links().map((a) => a.textContent)).toEqual([
      "apps/v1 Deployment default/web-6",
      "apps/v1 Deployment default/web-5",
      "apps/v1 Deployment default/web-4",
      "apps/v1 Deployment default/web-3",
      "apps/v1 Deployment default/web-2",
    ]);
    expect(links()[0]?.getAttribute("href")).toBe("/traces/t6");
    fireEvent.click(within(card).getByRole("button", { name: "残りの 2 件も出す" }));
    expect(links()).toHaveLength(7);

    const untraced = screen.getByRole("region", { name: "トレースを取っていないバージョン" });
    expect(untraced.textContent).toContain("トレースを取っていないバージョン（1 件）");
    const open = within(untraced).getByRole("button", { name: "開いて見る" });
    expect(open.getAttribute("aria-expanded")).toBe("false");
    expect(within(untraced).queryByRole("article")).toBeNull();
    fireEvent.click(open);
    expect(within(untraced).getByRole("article", { name: "バージョン untraced0000" })).toBeTruthy();
    expect(within(untraced).getByRole("button", { name: "閉じる" }).getAttribute("aria-expanded")).toBe("true");
  });

  it("says no version has traces yet", async () => {
    const transport = createFakeTransport({
      sourceEdits: { listSourceEdits: () => ({ edits: [edits[1] ?? {}] }) },
    });
    renderAt(routes, url, transport);
    expect(await screen.findByText(/トレースを取ったバージョンはまだありません/)).toBeTruthy();
  });

  it("says there is no version yet", async () => {
    renderAt(routes, url, createFakeTransport());
    expect(await screen.findByText("まだバージョンはありません。")).toBeTruthy();
  });

  it("says the component is not built yet", async () => {
    const transport = createFakeTransport({
      sourceEdits: {
        listSourceEdits: () => {
          throw new ConnectError("not built", Code.NotFound);
        },
      },
    });
    renderAt(routes, url, transport);
    expect(await screen.findByText(/まだビルドしていないので、バージョンはありません/)).toBeTruthy();
  });

  it("shows why the versions could not be read", async () => {
    const transport = createFakeTransport({
      traces: {
        listTraces: () => {
          throw new ConnectError("disk", Code.Internal);
        },
      },
    });
    renderAt(routes, url, transport);
    expect((await screen.findByRole("alert")).textContent).toContain("バージョンの一覧を読めませんでした");
  });
});
