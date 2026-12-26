import { create } from "@bufbuild/protobuf";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  FrameValuesSchema,
  ObservedPoint,
  ValueDoubt,
  ValueSchema,
  type FrameValues,
  type Value,
} from "../../gen/common/v1/common_pb";
import { FailureError } from "../../api/failure";
import { UiProvider } from "../../ui/UiProvider";
import { useStackViews } from "./useStackViews";
import { FrameVariables, VariableLine, type LoadValue } from "./ValueTree";
import { variableRow } from "./variables";

afterEach(cleanup);

const frame = create(FrameValuesSchema, {
  args: [
    {
      name: "pod",
      type: "*k8s.io/api/core/v1.Pod",
      text: "*k8s.io/api/core/v1.Pod {...}",
      children: [
        {
          type: "k8s.io/api/core/v1.Pod",
          text: "k8s.io/api/core/v1.Pod {...}",
          children: [
            {
              name: "ObjectMeta",
              type: "k8s.io/apimachinery/pkg/apis/meta/v1.ObjectMeta",
              children: [{ name: "Name", type: "string", text: '"web"' }],
            },
            { name: "Replicas", type: "int32", text: "3" },
          ],
        },
      ],
    },
    { name: "key", type: "string", text: '"default/web"' },
  ],
  locals: [
    { name: "err", type: "error", unreadable: "optimized away" },
    { name: "item", type: "*string", text: "0xc100", ref: "0xc100" },
  ],
});

/** 見方を持って、フレームの変数を出す。 */
function Shown({ values, load }: { values: FrameValues; load?: LoadValue }) {
  return <FrameVariables values={values} path="0" controls={useStackViews().of("stack")} load={load} />;
}

function renderVariables(load?: LoadValue) {
  return render(
    <UiProvider>
      <Shown values={frame} load={load} />
    </UiProvider>,
  );
}

describe("FrameVariables", () => {
  it("shows the arguments and the locals as groups, one row per variable with a short type and a summary", () => {
    renderVariables();
    const args = screen.getByRole("list", { name: "引数" });
    expect(within(args).getByLabelText("pod").textContent).toBe("pod *v1.Pod → {ObjectMeta, Replicas}");
    expect(within(args).getByLabelText("key").textContent).toBe('key string "default/web"');
    const locals = screen.getByRole("list", { name: "ローカル変数" });
    expect(
      within(locals)
        .getAllByRole("listitem")
        .map((li) => li.getAttribute("aria-label")),
    ).toEqual(["err", "item"]);
  });

  it("opens and closes one level at a time", () => {
    renderVariables();
    const pod = screen.getByLabelText("pod");
    const toggle = within(pod).getByRole("button", { name: "pod を開く" });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(within(pod).queryByRole("list", { name: "pod の中身" })).toBeNull();

    fireEvent.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    const target = within(pod).getByRole("list", { name: "pod の中身" });
    const deref = within(target).getByLabelText("*pod");
    expect(deref.textContent).toBe("*pod v1.Pod {ObjectMeta, Replicas}");
    // 1つ下だけを開き、その下は閉じたまま。
    expect(within(deref).queryByRole("list", { name: "*pod の中身" })).toBeNull();

    fireEvent.click(within(deref).getByRole("button", { name: "*pod を開く" }));
    const fields = within(deref).getByRole("list", { name: "*pod の中身" });
    expect(within(fields).getByLabelText("ObjectMeta").textContent).toBe("ObjectMeta v1.ObjectMeta {Name}");
    expect(within(fields).getByLabelText("Replicas").textContent).toBe("Replicas int32 3");

    fireEvent.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(within(pod).queryByRole("list", { name: "pod の中身" })).toBeNull();
  });

  it("shows the full type and value below the row when it is pressed, and closes with Esc", () => {
    renderVariables();
    const pod = screen.getByLabelText("pod");
    const line = within(pod).getByRole("button", { name: "pod *v1.Pod → {ObjectMeta, Replicas}" });
    expect(line.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(line);
    expect(line.getAttribute("aria-expanded")).toBe("true");
    const note = within(pod).getByRole("note", { name: "pod の説明" });
    expect(line.getAttribute("aria-controls")).toBe(note.id);
    expect(note.textContent).toBe("名前 pod値 *k8s.io/api/core/v1.Pod {...}型 *k8s.io/api/core/v1.Pod");
    fireEvent.keyDown(line, { key: "Escape" });
    expect(within(pod).queryByRole("note")).toBeNull();
  });

  it("says why a value could not be read when the row is pressed", () => {
    renderVariables();
    const err = screen.getByLabelText("err");
    expect(err.textContent).toBe("err error 読めません");
    fireEvent.click(within(err).getByRole("button"));
    const note = within(err).getByRole("note");
    expect(note.textContent).toContain("読めない理由 このときの値を読み取れませんでした");
    expect(within(note).getByText("optimized away").closest("details")?.open).toBe(false);
  });

  // #974: 行の下に重ねて出すと、下の行が隠れる。
  it("lays the explanation out between the row and the next row, without covering the next row", () => {
    renderVariables();
    const err = screen.getByLabelText("err");
    fireEvent.click(within(err).getByRole("button"));
    const note = within(err).getByRole("note");
    expect([note.style.position, note.style.width]).toEqual(["", ""]);
    expect(note.previousElementSibling).toBe(err.firstElementChild);
    expect(note.parentElement).toBe(err);
  });

  it("keeps the explanation open while the rows below are used", () => {
    renderVariables();
    const line = (name: string) => within(screen.getByLabelText(name)).getByRole("button");
    fireEvent.click(line("err"));
    fireEvent.click(line("item"));
    expect(screen.getAllByRole("note").map((n) => n.getAttribute("aria-label"))).toEqual(["err の説明", "item の説明"]);
    fireEvent.click(line("err"));
    expect(screen.getAllByRole("note")).toHaveLength(1);
  });

  // #991: 折り返すと、狭いパネルで値が数文字ごとに縦に伸びる。
  it("keeps every part of a row on one line", () => {
    renderVariables();
    const key = screen.getByLabelText("key");
    for (const text of ["key", "string", '"default/web"']) {
      expect(within(key).getByText(text).classList.contains("kd-cut")).toBe(true);
    }
  });

  it("dims recorded content that was not read, and reads it on opening when it can be read later", async () => {
    const loaded = create(ValueSchema, {
      type: "*string",
      text: '*"web"',
      children: [{ type: "string", text: '"web"' }],
    });
    const load = vi.fn((): Promise<Value> => Promise.resolve(loaded));

    renderVariables();
    const recorded = screen.getByLabelText("item");
    expect(within(recorded).queryByRole("button", { name: "item を開く" })).toBeNull();
    fireEvent.click(within(recorded).getByRole("button"));
    expect(within(recorded).getByRole("note").textContent).toContain(
      "記録したときには中身を読んでいません。スナップショットかブレークポイントで開けます。",
    );
    cleanup();

    renderVariables(load);
    const item = screen.getByLabelText("item");
    expect(item.textContent).toBe("item *string → 0xc100");
    fireEvent.click(within(item).getByRole("button", { name: "item を開く" }));
    expect(load).toHaveBeenCalledWith("0xc100");
    const content = await within(item).findByRole("list", { name: "item の中身" });
    expect(within(content).getByLabelText("*item").textContent).toBe('*item string "web"');
    expect(item.firstElementChild?.textContent).toBe('item *string → "web"');
  });

  it("says why the content could not be read", async () => {
    renderVariables(() =>
      Promise.reject(new FailureError({ text: "中身を読めませんでした。", detail: "[internal] boom" })),
    );
    fireEvent.click(screen.getByRole("button", { name: "item を開く" }));
    expect((await screen.findByRole("alert", { name: "item の読み込みの失敗" })).textContent).toBe(
      "中身を読めませんでした。元のエラーを見る[internal] boom",
    );
  });
});

describe("まだ値のない変数の案内", () => {
  const show = (point: ObservedPoint) =>
    render(
      <UiProvider>
        <Shown values={create(FrameValuesSchema, { args: [{ name: "key", text: '"web"' }], point })} />
      </UiProvider>,
    );

  it("観測した場所に合わせて、出していない変数を説明する", () => {
    show(ObservedPoint.ENTRY);
    expect(screen.getByText(/ローカル変数と名前のある戻り値には、まだ値がないので出していません/)).toBeTruthy();
    cleanup();
    show(ObservedPoint.LINE);
    expect(screen.getByText(/この行より後で宣言する変数には、まだ値がないので出していません/)).toBeTruthy();
    cleanup();
    show(ObservedPoint.RETURN);
    expect(screen.getByText(/戻る行より後で宣言する変数には、まだ値がないので出していません/)).toBeTruthy();
  });

  it("観測した場所が分からない値には案内を出さない", () => {
    show(ObservedPoint.UNSPECIFIED);
    expect(screen.queryByText(/まだ値がない/)).toBeNull();
  });

  it("確かめられない変数を出しているときは、出していないと言わない", () => {
    render(
      <UiProvider>
        <Shown
          values={create(FrameValuesSchema, {
            args: [{ name: "total", text: "3", doubt: ValueDoubt.NO_SOURCE }],
            point: ObservedPoint.ENTRY,
          })}
        />
      </UiProvider>,
    );
    expect(screen.getByText(/このフレームには確かめられない変数がある/)).toBeTruthy();
    expect(screen.queryByText(/出していません/)).toBeNull();
  });
});

describe("代入する前の値かもしれない値", () => {
  const showDoubt = (doubt: ValueDoubt) =>
    render(
      <UiProvider>
        <Shown values={create(FrameValuesSchema, { locals: [{ name: "err", type: "error", text: "nil", doubt }] })} />
      </UiProvider>,
    );

  it("値を残し、押すと理由を出す", () => {
    for (const [doubt, reason] of [
      [ValueDoubt.NO_SOURCE, /ソースも読めませんでした/],
      [ValueDoubt.SAME_NAME, /同じ名前の変数が2つ以上あり/],
    ] as const) {
      showDoubt(doubt);
      expect(screen.getByText("nil")).toBeTruthy();
      fireEvent.click(screen.getByRole("button", { name: "err error nil 代入前の可能性" }));
      expect(screen.getByRole("note").textContent).toMatch(reason);
      cleanup();
    }
  });

  it("確かな値には何も付けない", () => {
    showDoubt(ValueDoubt.UNSPECIFIED);
    expect(screen.queryByText("代入前の可能性")).toBeNull();
  });
});

describe("VariableLine", () => {
  const value = create(ValueSchema, { name: "pod", type: "*v1.Pod", text: "nil" });

  it("opens the row with the button before it, and explains it with the row itself", () => {
    const onToggle = vi.fn();
    const onDescribe = vi.fn();
    render(
      <UiProvider>
        <VariableLine
          row={{ ...variableRow(value, "pod", false), expandable: true }}
          onToggle={onToggle}
          onDescribe={onDescribe}
        />
      </UiProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "pod を開く" }));
    expect([onToggle.mock.calls.length, onDescribe.mock.calls.length]).toEqual([1, 0]);
    fireEvent.click(screen.getByRole("button", { name: "pod *v1.Pod nil" }));
    expect([onToggle.mock.calls.length, onDescribe.mock.calls.length]).toEqual([1, 1]);
  });
});
