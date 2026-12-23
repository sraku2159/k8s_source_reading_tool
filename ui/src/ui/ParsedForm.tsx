import { Button, Group, Stack, TextInput } from "@mantine/core";
import type { ComponentProps, ReactNode } from "react";
import { Glyph } from "./Glyph";
import type { useParsedForm } from "./useParsedForm";

/**
 * 1つの文字の入力を読んで送るフォームの見た目。状態は useParsedForm で作って form に渡す。children は入力の上に、
 * footer は送るボタンの下に出す。
 */
export function ParsedForm({
  form,
  name,
  input,
  submit,
  children,
  footer,
}: {
  form: ReturnType<typeof useParsedForm>;
  /** フォームの読み上げの名前。 */
  name: string;
  /** 文字の入力の項目名と例と、読めなかったときの知らせの読み上げの名前。 */
  input: { label: string; placeholder: string; errorName: string };
  /** 送るボタン。disabled は、送っている途中のほかに押せなくする条件。 */
  submit: { label: string; icon: ComponentProps<typeof Glyph>["icon"]; disabled: boolean };
  children: ReactNode;
  footer: ReactNode;
}) {
  return (
    <form aria-label={name} onSubmit={form.submit}>
      <Stack gap="xs">
        {children}
        <TextInput
          label={input.label}
          size="xs"
          data-autofocus
          value={form.text}
          placeholder={input.placeholder}
          onChange={(e) => form.setText(e.currentTarget.value)}
          styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
          error={
            form.inputError ? (
              <span role="alert" aria-label={input.errorName}>
                {form.inputError}
              </span>
            ) : undefined
          }
        />
        <Group justify="flex-end">
          <Button leftSection={<Glyph icon={submit.icon} />} type="submit" disabled={form.busy || submit.disabled}>
            {submit.label}
          </Button>
        </Group>
        {footer}
      </Stack>
    </form>
  );
}
