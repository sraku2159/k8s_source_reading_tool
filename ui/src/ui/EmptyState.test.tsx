import { cleanup, render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { EmptyState } from "./EmptyState";
import { UiProvider } from "./UiProvider";

afterEach(cleanup);

function renderEmpty(node: ReactNode) {
  return render(<UiProvider>{node}</UiProvider>);
}

describe("EmptyState", () => {
  it("shows the message with a decorative icon before it, so the text that is read stays the message", () => {
    const { container } = renderEmpty(<EmptyState>ゴールはまだありません。</EmptyState>);
    const message = screen.getByText("ゴールはまだありません。");
    const icon = container.querySelector("svg");
    expect(icon?.getAttribute("aria-hidden")).toBe("true");
    // アイコンは文に何の文字も足さない。
    expect(message.parentElement?.textContent).toBe("ゴールはまだありません。");
  });

  it("picks a different icon for each kind of empty", () => {
    const iconOf = (kind: "none" | "no-match" | "reason") => {
      const { container, unmount } = renderEmpty(<EmptyState kind={kind}>なし</EmptyState>);
      const cls = container.querySelector("svg")?.getAttribute("class");
      unmount();
      return cls;
    };
    const classes = [iconOf("none"), iconOf("no-match"), iconOf("reason")];
    expect(new Set(classes).size).toBe(3);
  });
});
