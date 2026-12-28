import { act, cleanup, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { routes } from "../routes";
import { createEventFeed, createFakeTransport, type FakeServices } from "../testing/fakeApi";
import { renderAt } from "../testing/routeContract";

afterEach(cleanup);

const kcm = "kube-controller-manager";
const goal = { id: "g1", title: "Pod を増やすのはだれか" };
const probe = (id: string) => ({ definition: { id, component: kcm, function: "pkg.sync" }, added: id === "added" });

/** ページと、イベントが欠ける前（restarted が false）とあとで変わる応答、そのとき画面に出る文。 */
interface Case {
  page: string;
  url: string;
  services: (restarted: () => boolean) => FakeServices;
  before: () => HTMLElement | null;
  after: () => HTMLElement | null;
}

const cases: Case[] = [
  {
    page: "the source of a component",
    url: "/components/etcd/source",
    services: (restarted) => ({
      cluster: {
        listSources: () =>
          restarted()
            ? { sources: [{ component: "etcd", source: { rule: "component-pinned", build: { dir: "/work/x" } } }] }
            : {},
      },
    }),
    before: () => screen.queryByText(/まだビルドしていない/),
    after: () => screen.queryByText("指定（このコンポーネントだけ）"),
  },
  {
    page: "the source edits",
    url: `/components/${kcm}/edits`,
    services: (restarted) => ({
      sourceEdits: { listSourceEdits: () => (restarted() ? { edits: [{ id: "e1", commit: "abc" }] } : {}) },
    }),
    before: () => screen.queryByText("まだバージョンはありません。"),
    after: () => screen.queryByText("トレースを取っていないバージョン（1 件）"),
  },
  {
    page: "the version skew in the diagram",
    url: "/",
    services: (restarted) => ({
      cluster: { listComponents: () => ({ components: [{ name: "kube-scheduler" }] }) },
      features: {
        checkVersionSkew: ({ plan }) => ({
          results:
            !plan && restarted()
              ? [
                  {
                    component: "kube-scheduler",
                    reference: "kube-apiserver",
                    state: "too-new",
                    componentVersion: { version: "1.37" },
                    referenceVersion: { version: "1.36" },
                    maxOlder: 1,
                  },
                ]
              : [],
        }),
      },
    }),
    before: () => screen.queryByRole("link", { name: /^kube-scheduler/ }),
    after: () => screen.queryByLabelText("kube-scheduler のバージョンの組み合わせ"),
  },
  {
    page: "the functions recorded in detail",
    url: "/detailed-functions",
    services: (restarted) => ({
      detailed: {
        listDetailedFunctions: () => ({
          functions: restarted() ? [] : [{ component: "etcd", function: "main.main", limit: 1 }],
          defaultLimit: 3,
          maxLimit: 20,
        }),
      },
    }),
    before: () => screen.queryByRole("listitem", { name: "etcd の main.main" }),
    after: () => screen.queryByText("まだ指定していません。"),
  },
  {
    page: "the probes of a component",
    url: `/components/${kcm}/probes`,
    services: (restarted) => ({
      probes: { listProbes: () => ({ probes: [probe(restarted() ? "builtin" : "added")] }) },
    }),
    before: () => screen.queryByRole("listitem", { name: "added" }),
    after: () => screen.queryByRole("listitem", { name: "builtin" }),
  },
  {
    page: "the goal being read",
    url: "/goals/g1",
    services: (restarted) => ({
      goals: { getGoal: () => ({ goal }), getCurrentGoal: () => (restarted() ? {} : { goal }) },
    }),
    before: () => screen.queryByText("このゴールを読んでいます"),
    after: () => screen.queryByText("このゴールは表示しているだけです"),
  },
];

describe("when events were dropped, as after a restart of the backend", () => {
  it.each(cases)("reads $page again", async ({ url, services, before, after }) => {
    let restarted = false;
    const feed = createEventFeed();
    renderAt(routes, url, createFakeTransport({ ...services(() => restarted), watchEvents: feed.watchEvents }));
    await waitFor(() => expect(before()).toBeTruthy());
    await waitFor(() => expect(feed.opened).toBe(1));
    expect(after()).toBeNull();
    restarted = true;
    act(() => feed.drop(1n, 9n));
    await waitFor(() => expect(after()).toBeTruthy());
  });
});
