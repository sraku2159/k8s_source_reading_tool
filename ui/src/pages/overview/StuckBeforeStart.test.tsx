import { create } from "@bufbuild/protobuf";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { ComponentStateSchema } from "../../gen/ui/v1/ui_pb";
import { UiProvider } from "../../ui/UiProvider";
import { StuckBeforeStart } from "./StuckBeforeStart";

afterEach(cleanup);

const show = (process: string, reason: string) =>
  render(
    <UiProvider>
      <StuckBeforeStart states={[create(ComponentStateSchema, { component: "etcd", process, reason })]} />
    </UiProvider>,
  );

it("names the component that cannot finish stopping and what holds it", () => {
  show("shutting-down", "not stopped until process 42 (dlv), which is attached, ends");
  const alert = screen.getByRole("alert", { name: "停止が完了しないコンポーネントがあります" });
  expect(alert.textContent).toContain("そこで起動に失敗し");
  expect(alert.textContent).toContain("etcd: dlv（PID 42）がアタッチしているので");
});

it("says nothing while the component is still being stopped", () => {
  show("shutting-down", "");
  expect(screen.queryByRole("alert")).toBeNull();
});
