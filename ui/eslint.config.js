import js from "@eslint/js";
import reactHooks from "eslint-plugin-react-hooks";
import { defineConfig, globalIgnores } from "eslint/config";
import globals from "globals";
import tseslint from "typescript-eslint";

export default defineConfig([
  globalIgnores([
    "dist",
    "src/gen",
    "e2e/dist",
    "e2e/report",
    "e2e/results",
    "scenarios/report*",
    "scenarios/results*",
  ]),
  {
    files: ["**/*.{ts,tsx}"],
    extends: [js.configs.recommended, tseslint.configs.recommended, reactHooks.configs.flat.recommended],
    languageOptions: {
      ecmaVersion: 2023,
      globals: globals.browser,
    },
  },
  {
    files: ["src/pages/**/*.{ts,tsx}", "src/cluster/**/*.{ts,tsx}"],
    ignores: ["**/*.test.{ts,tsx}"],
    rules: {
      // バックエンドのエラーの文は英語なので、そのまま画面に出さない（#1036）。日本語の理由と分けて持つ failure.ts を通す。
      "no-restricted-properties": [
        "error",
        {
          property: "rawMessage",
          message:
            "バックエンドのエラーの文は英語です。画面には failureNotice などの日本語の理由を出し、元の文は originalError で detail に入れてください。",
        },
      ],
    },
  },
  {
    files: ["src/**/*.tsx"],
    rules: {
      // Mantine の Alert は title があると aria-labelledby で title を名前にし、ブラウザは aria-label を使わない。
      // 単体テストは aria-label の属性を直接見るので通ってしまうため、ここで止める（#755 の Mac での確かめで見つかった）。
      "no-restricted-syntax": [
        "error",
        {
          selector:
            "JSXOpeningElement[name.name='Alert']:has(JSXAttribute[name.name='title']):has(JSXAttribute[name.name='aria-label'])",
          message:
            "title のある Alert の名前は title になり、aria-label は使われません。aria-label を消し、title で名前を付けてください。",
        },
      ],
    },
  },
]);
