import { expect, it } from "vitest";
import { holdsCleanup, unreadableTitle } from "./unreadable";

it.each([
  [["goal"], "読めないゴールが 1 件あります", true],
  [["trace", "goal", "trace"], "読めないゴールとトレースが 3 件あります", true],
  [["edit"], "読めない書き換えのバージョンが 1 件あります", false],
  [["later"], "読めないlaterが 1 件あります", false],
])("titles %j as %s", (kinds, title, holds) => {
  const items = kinds.map((kind) => ({ kind }));
  expect(unreadableTitle(items)).toBe(title);
  expect(holdsCleanup(items)).toBe(holds);
});
