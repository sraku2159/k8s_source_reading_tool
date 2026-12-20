import { ActionIcon } from "@mantine/core";
import { DisclosureGlyph } from "../../ui/Glyph";

/**
 * 中を開いたり閉じたりする小さなボタン。閉じていれば右向き、開いていれば下向きの矢印を出す。label は読み上げの名前
 * （例: 「obj を開く」）。
 */
export function ExpandToggle({ open, label, onToggle }: { open: boolean; label: string; onToggle: () => void }) {
  return (
    <ActionIcon
      size="sm"
      variant="subtle"
      color="neutral"
      aria-expanded={open}
      aria-label={label}
      onClick={onToggle}
      style={{ verticalAlign: "middle" }}
    >
      <DisclosureGlyph open={open} size="small" />
    </ActionIcon>
  );
}
