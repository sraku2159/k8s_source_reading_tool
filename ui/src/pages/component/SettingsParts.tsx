import type { ReactNode } from "react";
import type { GetComponentSettingsResponse } from "../../gen/ui/v1/ui_pb";
import type { ComponentSettings } from "./useComponentSettings";
import type { Rebuild } from "./useRebuild";

/**
 * 設定値を読めたら children に渡して表示し、読めていなければ取得中か読めなかった理由を出す。読めたあとで
 * 取り直しに失敗したときは、前の一覧を残したまま理由を出す。
 */
export function SettingsLoad({
  settings,
  children,
}: {
  settings: ComponentSettings;
  children: (res: GetComponentSettingsResponse) => ReactNode;
}) {
  const alert = settings.error ? <p role="alert">{settings.error}</p> : null;
  if (!settings.res) {
    return alert ?? <p>設定値を取得中</p>;
  }
  return (
    <>
      {alert}
      {children(settings.res)}
    </>
  );
}

/** 動いていないときの、起動時に読んだ値がないことの断り。 */
export function NotRunningNote({ running }: { running: boolean }) {
  return running ? null : <p>コンポーネントが動いていないので、起動時に読んだ値はありません。</p>;
}

/** ビルドし直すボタンと、変えた値の数、ビルドし直しの結果。 */
export function RebuildControls({
  rebuild,
  count,
  onRebuild,
}: {
  rebuild: Rebuild;
  count: number;
  onRebuild: () => void;
}) {
  return (
    <div>
      <p aria-label="変えた値">
        {count > 0 ? `${count} 件の値を変えています。` : "値は変えていません。"}
        ほかの値は、最後のビルドの指定のままビルドし直します。
      </p>
      <button type="button" onClick={onRebuild} disabled={rebuild.sending}>
        ビルドし直す
      </button>
      {rebuild.notice ? <p role="status">{rebuild.notice}</p> : null}
      {rebuild.error ? (
        <p role="alert" aria-label="ビルドし直しの失敗">
          {rebuild.error}
        </p>
      ) : null}
    </div>
  );
}

/** 起動時に読んだ値と、それが指定と違うときの断り（色だけに頼らず文で示す）。 */
export function LoadedCell({ running, loaded, pending }: { running: boolean; loaded?: string; pending: boolean }) {
  return (
    <td>
      {running && loaded !== undefined ? loaded : "—"}
      {pending ? <strong>（指定と違います。まだ反映されていません）</strong> : null}
    </td>
  );
}
