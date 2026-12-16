import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Command } from "./commands";
import {
  PageCommandsProvider,
  createPageCommandRegistry,
  usePageCommandRegistry,
  usePageCommands,
} from "./PageCommands";

afterEach(cleanup);

const command = (label: string): Command => ({ id: label, group: "このページ", label, run: vi.fn() });

describe("createPageCommandRegistry", () => {
  it("collects the commands of every source in the order they were added and drops removed ones", () => {
    const registry = createPageCommandRegistry();
    const removeA = registry.add(() => [command("A")]);
    registry.add(() => [command("B"), command("C")]);
    expect(registry.commands().map((c) => c.label)).toEqual(["A", "B", "C"]);
    removeA();
    expect(registry.commands().map((c) => c.label)).toEqual(["B", "C"]);
  });
});

describe("usePageCommands", () => {
  let seen: ReturnType<typeof usePageCommandRegistry>;
  function Probe() {
    seen = usePageCommandRegistry();
    return null;
  }
  function Page({ label }: { label: string }) {
    usePageCommands([command(label)]);
    return null;
  }

  it("gives the latest commands of the page while it is shown and removes them when it leaves", () => {
    const view = render(
      <PageCommandsProvider>
        <Probe />
        <Page label="最初" />
      </PageCommandsProvider>,
    );
    expect(seen?.commands().map((c) => c.label)).toEqual(["最初"]);
    view.rerender(
      <PageCommandsProvider>
        <Probe />
        <Page label="描き直したあと" />
      </PageCommandsProvider>,
    );
    expect(seen?.commands().map((c) => c.label)).toEqual(["描き直したあと"]);
    view.rerender(
      <PageCommandsProvider>
        <Probe />
      </PageCommandsProvider>,
    );
    expect(seen?.commands()).toEqual([]);
  });

  it("does nothing outside the provider", () => {
    expect(() => render(<Page label="外" />)).not.toThrow();
  });
});
