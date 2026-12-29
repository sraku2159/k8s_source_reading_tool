import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { UiProvider } from "../../ui/UiProvider";
import { DefinitionsSection, type DefinitionReportLike } from "./DefinitionsSection";
import { FeatureDetails } from "./FeatureDetails";
import { FeatureMatrix } from "./FeatureMatrix";
import { FeaturesView } from "./FeaturesView";
import type { FeatureStatusLike } from "./features";

afterEach(cleanup);

function show(node: ReactNode) {
  return render(
    <UiProvider>
      <MemoryRouter>{node}</MemoryRouter>
    </UiProvider>,
  );
}

const status = (feature: string, state: string, more: Partial<FeatureStatusLike> = {}): FeatureStatusLike => ({
  feature,
  state,
  candidate: "",
  description: "",
  nonDefault: [],
  missing: [],
  ...more,
});

describe("FeatureMatrix", () => {
  const rows = [
    {
      component: "kube-proxy",
      version: "v1.14.0",
      features: [
        status("build", "unusable", {
          missing: [{ fact: "file:go.mod", op: "present", value: "", state: "absent", actual: "" }],
        }),
        status("submit", "not-applicable"),
      ],
    },
    { component: "etcd", version: "", features: [status("build", "usable"), status("submit", "not-applicable")] },
  ];

  it("shows every feature of every component, unusable ones included", () => {
    show(<FeatureMatrix rows={rows} selected="etcd" onSelect={() => undefined} />);
    const [, proxy, etcd] = screen.getAllByRole("row");
    expect(proxy?.textContent).toContain("v1.14.0");
    expect(proxy?.textContent).toContain("使えない");
    expect(proxy?.textContent).toContain("対象外");
    expect(etcd?.textContent).toContain("使える");
    expect(etcd?.textContent).toContain("まだ起動していません");
  });

  it("tells which component was pressed", () => {
    const onSelect = vi.fn();
    show(<FeatureMatrix rows={rows} selected="etcd" onSelect={onSelect} />);
    expect(screen.getByRole("button", { name: "etcd" }).getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: "kube-proxy" }));
    expect(onSelect).toHaveBeenCalledWith("kube-proxy");
  });
});

describe("FeatureDetails", () => {
  it("shows the chosen use, the settings that are not the default, and the link to the page", () => {
    show(
      <FeatureDetails
        component="kube-apiserver"
        features={[
          status("start", "usable-non-default", {
            candidate: "storage-backend",
            description: "etcd3 を指定して起動します。",
            nonDefault: ["--storage-backend=etcd3"],
          }),
        ]}
      />,
    );
    expect(screen.getByText("--storage-backend=etcd3")).toBeTruthy();
    expect(screen.getByText("選んだ候補: storage-backend")).toBeTruthy();
    expect(screen.getByRole("link", { name: "この機能を使うページを開く" }).getAttribute("href")).toContain(
      "kube-apiserver",
    );
  });

  it("shows the nearest candidate and what it lacks when the feature is unusable", () => {
    show(
      <FeatureDetails
        component="kube-proxy"
        features={[
          status("build", "unusable", {
            candidate: "go-modules",
            description: "go build でビルドします。",
            missing: [{ fact: "file:go.mod", op: "present", value: "", state: "absent", actual: "" }],
          }),
        ]}
      />,
    );
    expect(screen.getByText("いちばん近い候補: go-modules")).toBeTruthy();
    expect(screen.getByText("ありません")).toBeTruthy();
  });

  it("counts the rest when many facts could not be checked for one reason", () => {
    const missing = ["--a", "--b", "--c", "--d", "--e"].map((f) => ({
      fact: `flag:${f}`,
      op: "present",
      value: "",
      state: "unknown",
      actual: "まだビルドしていません",
    }));
    show(<FeatureDetails component="etcd" features={[status("start", "undetermined", { missing })]} />);
    expect(screen.getByText(/ほか 2 個/)).toBeTruthy();
    // 事実がそろうと替わる候補は出さない。
    expect(screen.getByText("まだ決まっていません")).toBeTruthy();
    expect(screen.getAllByText("調べられませんでした: まだビルドしていません")).toHaveLength(1);
  });
});

describe("FeaturesView", () => {
  const rows = ["kube-apiserver", "etcd"].map((component) => ({
    component,
    version: "v1.36.0",
    features: [status("build", "usable")],
  }));
  const view = (component: string, onCheck = () => undefined as void) => (
    <FeaturesView
      list={{ state: "loaded", rows }}
      component={component}
      checking={false}
      onSelect={() => undefined}
      onCheck={onCheck}
    />
  );

  it("shows the details of the chosen component, and of the first one when the name is unknown", () => {
    show(view("etcd"));
    expect(screen.getByRole("table", { name: "etcd の機能" })).toBeTruthy();
    cleanup();
    show(view("nothing"));
    expect(screen.getByRole("table", { name: "kube-apiserver の機能" })).toBeTruthy();
  });

  it("checks again when the button is pressed", () => {
    const onCheck = vi.fn();
    show(view("etcd", onCheck));
    fireEvent.click(screen.getByRole("button", { name: "調べ直す" }));
    expect(onCheck).toHaveBeenCalledOnce();
  });
});

describe("DefinitionsSection", () => {
  const report: DefinitionReportLike = {
    dir: "/definitions",
    kinds: [
      {
        kind: "sources",
        files: [{ path: "sources/a.yaml", sha256: "0123456789abcdef" }],
        replaced: ["etcd"],
        added: ["mine"],
        errors: [],
      },
      {
        kind: "delve",
        files: [],
        replaced: [],
        added: [],
        errors: [{ kind: "delve", file: "delve/b.yaml", field: "delve[0].nme", reason: "unknown field" }],
      },
    ],
    unused: [],
  };

  it("shows files with their hashes, replacements and errors", () => {
    show(<DefinitionsSection report={report} reloading={false} onReload={() => undefined} />);
    const table = within(screen.getByRole("table", { name: "定義の種類" }));
    expect(table.getByText("sha256:0123456789ab")).toBeTruthy();
    expect(table.getByText("etcd（置き換え）、mine（追加）")).toBeTruthy();
    expect(table.getByText("デフォルト（外の定義にエラー）")).toBeTruthy();
    const errors = within(screen.getByRole("alert", { name: "エラーのある種類は、デフォルトの定義を使っています" }));
    expect(errors.getByText(/次のファイルを読めないか、中身が正しくありません/)).toBeTruthy();
    expect(errors.getByText("delve/b.yaml の delve[0].nme")).toBeTruthy();
    expect(errors.getByText("unknown field").closest("details")?.open).toBe(false);
  });

  it("reloads when the button is pressed", () => {
    const onReload = vi.fn();
    show(<DefinitionsSection report={report} reloading={false} onReload={onReload} />);
    fireEvent.click(screen.getByRole("button", { name: "定義を読み直す" }));
    expect(onReload).toHaveBeenCalledOnce();
  });

  it("keeps the button and says why it cannot be pressed when no directory was given", () => {
    show(<DefinitionsSection report={{ ...report, dir: "" }} reloading={false} onReload={() => undefined} />);
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "定義を読み直す" }).disabled).toBe(true);
    expect(screen.getByText("渡したディレクトリがないので、読み直すものがありません。")).toBeTruthy();
  });
});
