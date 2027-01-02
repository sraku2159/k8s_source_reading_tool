import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { UiProvider } from "../../ui/UiProvider";
import { FieldDescription } from "./FieldDescription";

/** jsdom は要素の大きさを計算しないので、説明文の幅（scrollWidth）と表示できる幅（clientWidth）をテストで決める。 */
let notify: (() => void)[] = [];
let textWidth = 0;
beforeEach(() => {
  notify = [];
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(callback: () => void) {
        notify.push(callback);
      }
      observe() {}
      disconnect() {}
    },
  );
  vi.spyOn(Element.prototype, "scrollWidth", "get").mockImplementation(() => textWidth);
  vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(100);
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});
const measure = () => act(() => notify.forEach((n) => n()));

const show = (text: string | undefined) =>
  render(
    <UiProvider>
      <FieldDescription path="spec.replicas" text={text} />
    </UiProvider>,
  );

describe("FieldDescription", () => {
  it("shows a short description whole, without a button", () => {
    textWidth = 80;
    show("Number of desired pods.");
    measure();
    expect(screen.getByText("Number of desired pods.")).toBeTruthy();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("offers the whole text when the line is cut, and back", () => {
    textWidth = 300;
    show("Number of desired pods. This is a pointer to distinguish between explicit zero and not specified.");
    measure();
    fireEvent.click(screen.getByRole("button", { name: "spec.replicas の説明をすべて読む" }));
    fireEvent.click(screen.getByRole("button", { name: "spec.replicas の説明を1行に戻す" }));
    expect(screen.getByRole("button", { name: "spec.replicas の説明をすべて読む" })).toBeTruthy();
  });

  it("shows nothing for a field without a description", () => {
    show(undefined);
    expect(document.querySelector("p")).toBeNull();
  });
});
