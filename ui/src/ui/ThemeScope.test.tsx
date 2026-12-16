import { Alert } from "@mantine/core";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ThemeScope } from "./ThemeScope";
import { defaultTokens } from "./tokens";
import { UiProvider } from "./UiProvider";

afterEach(cleanup);

/** CSS の中の、ほかの規則を含まない規則（セレクタと宣言）。コメントは先に外す。 */
function innermostRules(css: string): { selector: string; body: string }[] {
  const withoutComments = css.replace(/\/\*[\s\S]*?\*\//g, "");
  return [...withoutComments.matchAll(/([^{};]+)\{([^{}]*)\}/g)].map(([, selector = "", body = ""]) => ({
    selector: selector.trim().replace(/\s+/g, " "),
    body,
  }));
}

/** surfaces.css のうち、Alert の本文の色を決める規則。テストはセレクタを書き写さず、ファイルの規則そのものを使う（vitest は CSS の import を空にするので、ファイルを読む）。 */
const alertMessageRules = innermostRules(readFileSync(join(import.meta.dirname, "surfaces.css"), "utf8")).filter((r) =>
  r.selector.includes(".mantine-Alert-message"),
);
const lightAlertMessage = alertMessageRules[0]?.selector ?? "";

function renderScope(colorScheme: "light" | "dark") {
  return render(
    <UiProvider>
      <ThemeScope tokens={defaultTokens} colorScheme={colorScheme} label="範囲">
        <Alert title="題" variant="light">
          明るい背景の本文
        </Alert>
        <Alert title="題" variant="filled">
          色の背景の本文
        </Alert>
        <Alert title="題" variant="white">
          白い背景の本文
        </Alert>
      </ThemeScope>
    </UiProvider>,
  );
}

describe("ThemeScope", () => {
  it("has one rule in surfaces.css that turns Alert messages black", () => {
    expect(alertMessageRules).toHaveLength(1);
    expect(alertMessageRules[0]?.body).toMatch(/color:\s*var\(--mantine-color-black\)/);
  });

  it("lets the light-scope rule pick the message of a light Alert but not of a filled or white one", () => {
    renderScope("light");
    const picked = [...document.querySelectorAll(lightAlertMessage)].map((e) => e.textContent);
    expect(picked).toEqual(["明るい背景の本文"]);
  });

  it("leaves Alert messages in a dark scope to Mantine", () => {
    renderScope("dark");
    expect(screen.getByRole("region", { name: "範囲" })).toBeTruthy();
    expect(document.querySelectorAll(lightAlertMessage)).toHaveLength(0);
  });
});
