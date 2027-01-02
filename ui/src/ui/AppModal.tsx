import { Modal, Stack } from "@mantine/core";
import type { ReactNode } from "react";

/**
 * 画面で使うモーダルの見た目をそろえる部品。モーダルに置いてよいもの（確認、参照、条件を満たす補足的な操作の入力）は
 * docs/decisions/0028-ui-design-rules.md の 6 と 0023 の 7。中身は縦に並べる。
 * monospaceTitle は、題名が設定値や関数の名前のときに等幅のフォントにする。busy は、途中で閉じると困る操作をしていること。
 * 終わるまで、閉じるボタンを外し、外側を押しても Esc を押しても閉じない（やめるボタンは中身に置く）。
 */
export function AppModal({
  opened,
  title,
  onClose,
  monospaceTitle = false,
  busy = false,
  children,
}: {
  opened: boolean;
  title: string;
  onClose: () => void;
  monospaceTitle?: boolean;
  busy?: boolean;
  children: ReactNode;
}) {
  return (
    <Modal
      opened={opened}
      onClose={onClose}
      title={title}
      size="lg"
      centered
      withCloseButton={!busy}
      closeOnEscape={!busy}
      closeOnClickOutside={!busy}
      radius="md"
      transitionProps={{ transition: "pop", duration: 160 }}
      styles={{
        title: monospaceTitle
          ? { fontFamily: "var(--mantine-font-family-monospace)", fontWeight: 600 }
          : { fontWeight: 600 },
      }}
    >
      <Stack gap="md">{children}</Stack>
    </Modal>
  );
}
