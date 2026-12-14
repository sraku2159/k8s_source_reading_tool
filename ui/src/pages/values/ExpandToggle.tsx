import { ActionIcon } from "@mantine/core";

/**
 * 中を開いたり閉じたりする小さなボタン。開いていれば ▾、閉じていれば ▸ を出す。label は読み上げの名前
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
      {open ? "▾" : "▸"}
    </ActionIcon>
  );
}
