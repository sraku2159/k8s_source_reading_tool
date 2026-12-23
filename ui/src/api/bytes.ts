const units = ["バイト", "KiB", "MiB", "GiB", "TiB"] as const;

/** バイト数の表示（例: 1536 は 1.5 KiB）。1024 未満はそのまま、それ以上は小数1桁まで。 */
export function formatBytes(bytes: bigint): string {
  let value = Number(bytes);
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return unit === 0 ? `${value} ${units[0]}` : `${value.toFixed(1)} ${units[unit]}`;
}
