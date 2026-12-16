import { Alert } from "@mantine/core";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ThemeScope } from "./ThemeScope";
import { defaultTokens } from "./tokens";
import { UiProvider } from "./UiProvider";

afterEach(cleanup);

/** surfaces.css で、明るい色の範囲の Alert の本文を黒にする規則のセレクタ。 */
const lightAlertMessage =
  '[data-kd-theme-scope][data-mantine-color-scheme="light"] .mantine-Alert-message:not([data-variant="filled"], [data-variant="white"])';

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
      </ThemeScope>
    </UiProvider>,
  );
}

describe("ThemeScope", () => {
  it("lets the light-scope rule pick the message of a light Alert but not of a filled one", () => {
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
