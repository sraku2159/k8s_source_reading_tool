import { create } from "@bufbuild/protobuf";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { FrameSchema, FrameValuesSchema } from "../../gen/common/v1/common_pb";
import { UiProvider } from "../../ui/UiProvider";
import { StackFrames, type FrameCode } from "./StackFrames";
import { useStackViews } from "./useStackViews";

afterEach(cleanup);

const frames = [
  create(FrameSchema, { function: "example.com/pkg/sync.Run", file: "pkg/sync/run.go", line: 12n }),
  create(FrameSchema, { function: "example.com/pkg/sync.Loop", file: "pkg/sync/loop.go", line: 34n }),
  create(FrameSchema, { function: "runtime.goexit" }),
];
const pointer = {
  name: "pod",
  type: "*v1.Pod",
  text: "*v1.Pod {...}",
  children: [{ name: "Name", type: "string", text: '"web"' }],
};
const values = [
  create(FrameValuesSchema, { args: [pointer] }),
  create(FrameValuesSchema, { locals: [{ name: "n", type: "int", text: "3" }] }),
  create(FrameValuesSchema),
];

function Harness({
  code,
  onSelect,
  known = true,
}: {
  code: FrameCode;
  onSelect: (i: number) => void;
  known?: boolean;
}) {
  const [selected, setSelected] = useState(0);
  return (
    <UiProvider>
      <StackFrames
        label="スタック"
        frames={frames}
        values={known ? values : undefined}
        selected={selected}
        onSelect={(i) => {
          onSelect(i);
          setSelected(i);
        }}
        code={code}
        controls={useStackViews().of("s")}
      />
    </UiProvider>
  );
}

const row = (name: RegExp) => screen.getByRole("button", { name });

describe("StackFrames", () => {
  it("shows one row per function and the variables of the chosen one only", () => {
    render(<Harness code={{ place: "main", shown: true }} onSelect={() => {}} />);
    expect(screen.getByRole("list", { name: "スタック" }).children).toHaveLength(3);
    expect(row(/^sync\.Run の/).textContent).toBe("Run sync run.go:12");
    expect(row(/^sync\.Run の/).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByLabelText("pod")).toBeTruthy();
    expect(screen.queryByLabelText("n")).toBeNull();
    fireEvent.click(row(/^sync\.Loop の/));
    expect(screen.queryByLabelText("pod")).toBeNull();
    expect(screen.getByLabelText("n").textContent).toBe("n int 3");
  });

  it("keeps the opened variables of a function while another one is chosen", () => {
    render(<Harness code={{ place: "main", shown: true }} onSelect={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: "pod を開く" }));
    fireEvent.click(row(/^sync\.Loop の/));
    fireEvent.click(row(/^sync\.Run の/));
    expect(within(screen.getByRole("list", { name: "pod の中身" })).getByLabelText("Name")).toBeTruthy();
  });

  it("marks a function without variables, and does not call it empty before the values are read", () => {
    const { unmount } = render(<Harness code={{ place: "main", shown: true }} onSelect={() => {}} />);
    fireEvent.click(row(/^runtime\.goexit（変数なし）$/));
    expect(screen.getByText("この関数には、出せる引数とローカル変数がありません。")).toBeTruthy();
    unmount();
    render(<Harness code={{ place: "main", shown: true }} onSelect={() => {}} known={false} />);
    expect(screen.queryByText("変数なし")).toBeNull();
    expect(screen.queryByText(/出せる引数とローカル変数がありません/)).toBeNull();
  });

  it("says whether the code of the chosen function is on the page, and asks to show it", () => {
    const onSelect = vi.fn();
    const { rerender } = render(<Harness code={{ place: "main", shown: true }} onSelect={onSelect} />);
    expect(screen.getByText("この関数のコードを表示しています。")).toBeTruthy();
    rerender(<Harness code={{ place: "main", shown: false }} onSelect={onSelect} />);
    fireEvent.click(screen.getByRole("button", { name: "この関数のコードを表示する" }));
    expect(onSelect).toHaveBeenCalledWith(0);
    expect(screen.queryByRole("button", { name: /のソースコード$/ })).toBeNull();
  });
});
