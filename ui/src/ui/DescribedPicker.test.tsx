import { Button } from "@mantine/core";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { DescribedPicker } from "./DescribedPicker";
import type { DescribedItem } from "./describedItems";
import { UiProvider } from "./UiProvider";

afterEach(cleanup);

const items: DescribedItem[] = [
  { value: "a", label: "affinity", meta: "object", description: "Scheduling constraints." },
  { value: "b", label: "hostNetwork", meta: "boolean", description: "First line.\nSecond line." },
  { value: "c", label: "volumes", meta: "object[]", description: "Volumes that can be mounted." },
];

async function renderPicker(selected?: string) {
  const onChoose = vi.fn();
  render(
    <UiProvider>
      <DescribedPicker
        items={items}
        note="選ぶと足します。"
        searchLabel="探す"
        selected={selected}
        onChoose={onChoose}
        target={(toggle) => <Button onClick={toggle}>開く</Button>}
      />
    </UiProvider>,
  );
  const button = screen.getByRole("button", { name: "開く" });
  button.focus();
  fireEvent.click(button);
  return { onChoose, button, search: await screen.findByRole("combobox", { name: "探す" }) };
}

const active = () => screen.getByRole("option", { selected: true }).getAttribute("aria-label");

describe("DescribedPicker", () => {
  it("moves with the arrow keys, showing the whole description, and chooses with Enter", async () => {
    const { onChoose, button, search } = await renderPicker();
    await waitFor(() => expect(document.activeElement).toBe(search));
    expect(active()).toBe("affinity");
    fireEvent.keyDown(search, { key: "ArrowDown" });
    expect(active()).toBe("hostNetwork");
    expect(search.getAttribute("aria-activedescendant")).toBe(screen.getByRole("option", { selected: true }).id);
    expect(screen.getByRole("note", { name: "hostNetwork の説明" }).textContent).toContain("First line.\nSecond line.");
    fireEvent.keyDown(search, { key: "ArrowUp" });
    fireEvent.keyDown(search, { key: "ArrowUp" });
    expect(active()).toBe("volumes");
    fireEvent.keyDown(search, { key: "Enter" });
    expect(onChoose.mock.calls).toEqual([["c"]]);
    await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
    await waitFor(() => expect(document.activeElement).toBe(button));
  });

  it("starts from the selected one, and follows the mouse", async () => {
    await renderPicker("c");
    expect(active()).toBe("volumes");
    fireEvent.mouseMove(screen.getByRole("option", { name: "hostNetwork" }));
    expect(active()).toBe("hostNetwork");
  });

  it("does not choose while a Japanese conversion is in progress, nor when nothing matches", async () => {
    const { onChoose, search } = await renderPicker();
    fireEvent.keyDown(search, { key: "Enter", isComposing: true });
    fireEvent.change(search, { target: { value: "ない語" } });
    expect(screen.getByText("当てはまるものはありません。")).toBeTruthy();
    expect(screen.getByRole("status").textContent).toContain("3 個のうち 0 個が当てはまります。");
    fireEvent.keyDown(search, { key: "Enter" });
    fireEvent.keyDown(search, { key: "ArrowDown" });
    expect(onChoose).not.toHaveBeenCalled();
  });

  it("closes with Escape without choosing", async () => {
    const { onChoose, search } = await renderPicker();
    fireEvent.keyDown(search, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
    expect(onChoose).not.toHaveBeenCalled();
  });
});
