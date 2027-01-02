import { Anchor, Group, Text } from "@mantine/core";
import { useEffect, useRef, useState } from "react";

/**
 * フォームのフィールドの説明。フォームが長くならないよう1行だけ出し、1行に収まらないときは全文を開くボタンを添える。
 * path はフィールドの位置で、ボタンの名前に使う。説明がなければ何も出さない。
 */
export function FieldDescription({ path, text }: { path: string; text: string | undefined }) {
  const [open, setOpen] = useState(false);
  const [cut, setCut] = useState(false);
  const ref = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    const el = ref.current;
    // 全文を出しているあいだは折り返すので、1行に収まるかを測れない。1行に戻したときに測り直す。
    if (!el || open) {
      return;
    }
    const observer = new ResizeObserver(() => setCut(el.scrollWidth > el.clientWidth));
    observer.observe(el);
    return () => observer.disconnect();
  }, [open, text]);
  if (!text) {
    return null;
  }
  return (
    <Group gap="xs" wrap="nowrap" align="flex-start">
      <Text
        ref={ref}
        size="xs"
        c="dimmed"
        truncate={open ? undefined : "end"}
        style={{ flex: 1, minWidth: 0, ...(open ? { whiteSpace: "pre-wrap", overflowWrap: "anywhere" } : {}) }}
      >
        {text}
      </Text>
      {open || cut ? (
        <Anchor
          component="button"
          type="button"
          size="xs"
          aria-label={`${path} の説明を${open ? "1行に戻す" : "すべて読む"}`}
          onClick={() => setOpen(!open)}
          style={{ flexShrink: 0 }}
        >
          {open ? "1行に戻す" : "すべて読む"}
        </Anchor>
      ) : null}
    </Group>
  );
}
