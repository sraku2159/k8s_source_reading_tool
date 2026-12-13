import { useState } from "react";

/**
 * 消すボタン。押し間違えで消さないよう、1度押すと confirm の文と確かめるボタンに変わり、もう1度押すと消す。
 */
export function RemoveButton({ confirm, onRemove }: { confirm: string; onRemove: () => void }) {
  const [confirming, setConfirming] = useState(false);
  if (!confirming) {
    return (
      <button type="button" onClick={() => setConfirming(true)}>
        消す
      </button>
    );
  }
  return (
    <span aria-label="削除の確認">
      {confirm}{" "}
      <button
        type="button"
        onClick={() => {
          setConfirming(false);
          onRemove();
        }}
      >
        消してよい
      </button>{" "}
      <button type="button" onClick={() => setConfirming(false)}>
        やめる
      </button>
    </span>
  );
}
