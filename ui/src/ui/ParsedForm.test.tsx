import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { actionIcons } from "./icons";
import { ParsedForm } from "./ParsedForm";
import { UiProvider } from "./UiProvider";
import { useParsedForm, type Parsed } from "./useParsedForm";

afterEach(cleanup);

const parseNumber = (text: string): Parsed<number> =>
  /^\d+$/.test(text) ? { ok: true, value: Number(text) } : { ok: false, message: "数で書いてください" };

function NumberForm({ send, disabled = false }: { send: (n: number) => Promise<boolean>; disabled?: boolean }) {
  const form = useParsedForm(parseNumber, send, "1");
  return (
    <ParsedForm
      form={form}
      name="数を送る"
      input={{ label: "数", placeholder: "例: 3", errorName: "数のエラー" }}
      submit={{ label: "送る", icon: actionIcons.placeBreakpoint, disabled }}
      footer={<p>下の知らせ</p>}
    >
      <p>上の入力</p>
    </ParsedForm>
  );
}

const show = (send: (n: number) => Promise<boolean>, disabled?: boolean) =>
  render(
    <UiProvider>
      <NumberForm send={send} disabled={disabled} />
    </UiProvider>,
  );
const input = () => screen.getByLabelText<HTMLInputElement>("数");
const button = () => screen.getByRole<HTMLButtonElement>("button", { name: "送る" });
const type = (value: string) => fireEvent.change(input(), { target: { value } });
const submit = () => fireEvent.submit(screen.getByRole("form", { name: "数を送る" }));

describe("ParsedForm", () => {
  it("puts the children, the input, the button and the footer in this order", () => {
    show(vi.fn());
    const order = [screen.getByText("上の入力"), input(), button(), screen.getByText("下の知らせ")];
    order.slice(1).forEach((next, i) => {
      expect(order[i].compareDocumentPosition(next) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });
    expect(input().value).toBe("1");
  });

  it("shows why the text cannot be read without sending, until it is read", async () => {
    const send = vi.fn(async () => true);
    show(send);
    type("三");
    submit();
    expect(screen.getByRole("alert", { name: "数のエラー" }).textContent).toBe("数で書いてください");
    expect(send).not.toHaveBeenCalled();
    type("3");
    await act(async () => submit());
    expect(screen.queryByRole("alert")).toBeNull();
    expect(send).toHaveBeenCalledExactlyOnceWith(3);
  });

  it.each([
    { ok: true, left: "" },
    { ok: false, left: "3" },
  ])("cannot be sent twice at a time, and leaves '$left' when the result is $ok", async ({ ok, left }) => {
    let finish: (ok: boolean) => void = () => {};
    show(() => new Promise((resolve) => (finish = resolve)));
    type("3");
    submit();
    expect(button().disabled).toBe(true);
    expect(input().value).toBe("3");
    await act(async () => finish(ok));
    expect(button().disabled).toBe(false);
    expect(input().value).toBe(left);
  });

  it("cannot be sent while the caller disables it", () => {
    show(vi.fn(), true);
    expect(button().disabled).toBe(true);
  });
});
