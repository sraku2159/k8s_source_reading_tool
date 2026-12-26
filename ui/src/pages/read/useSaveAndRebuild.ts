import { useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { SourceEditAuthor } from "../../gen/ui/v1/ui_pb";
import { lastBuildSettings } from "../component/lastBuildSettings";
import { useRebuild, type RebuildResult, type RecordChoice } from "../component/useRebuild";
import { saveEditNotice } from "./sourceEdit";
import { FailureError, noticeOf, type FailureNotice } from "../../api/failure";

/** バージョンを残す中身。 */
export interface EditToSave {
  /** もとにするバージョンの ID。空ならコミットのまま。 */
  base: string;
  /** 書き換えたあとのファイルの中身すべて。 */
  content: string;
  /** バージョンの一言（なくてもよい）。 */
  note: string;
}

/** バージョンを残してビルドし直す操作と、その進み具合。 */
export interface SaveAndRebuild {
  /** 設定値を読むか、バージョンを残している最中か。 */
  saving: boolean;
  /** 設定値を読むか、バージョンを残すのに失敗したときの通知。 */
  saveError?: FailureNotice;
  /** ビルドし直しの進み具合。 */
  rebuild: RebuildResult;
  /** 起動を最初から記録するかの選択と、記録できなかった通知。 */
  recording: RecordChoice;
  /** 進行中のクラスタの操作の名前（なければ空）。 */
  operation: string;
  /** 進めている途中か、別の操作が進行中か（押せないようにする）。 */
  busy: boolean;
  /** edit をバージョンに残し、残せたら onSaved にバージョンの ID を渡してから、そのバージョンを重ねてビルドし直す。 */
  saveAndRebuild: (edit: EditToSave, onSaved: (id: string) => void) => void;
}

/**
 * 読む画面で書き換えた path のファイルをバージョンに残し、そのバージョンを重ねて component をビルドし直す。
 * RebuildComponent は前の設定値を引き継がないので、最後のビルドの設定値をそのまま渡す。
 */
export function useSaveAndRebuild(component: string, path: string): SaveAndRebuild {
  const { cluster, sourceEdits } = useApi();
  const { rebuild, record, setRecord, unrecorded, operation, ...rebuildStatus } = useRebuild(component);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<FailureNotice>();

  const saveAndRebuild = async ({ base, content, note }: EditToSave, onSaved: (id: string) => void) => {
    setSaving(true);
    setSaveError(undefined);
    try {
      const settings = await lastBuildSettings(cluster, component);
      const { id } = await sourceEdits
        .saveSourceEdit({ component, base, path, content, author: SourceEditAuthor.HUMAN, note })
        .catch((err: unknown) => Promise.reject(new FailureError(saveEditNotice(err))));
      onSaved(id);
      rebuild(settings, id);
    } catch (err) {
      setSaveError(noticeOf("バージョンを残してビルドし直すこと", err));
    } finally {
      setSaving(false);
    }
  };

  return {
    saving,
    saveError,
    rebuild: rebuildStatus,
    recording: { record, setRecord, unrecorded },
    operation,
    busy: operation !== "" || saving || rebuildStatus.sending || rebuildStatus.waiting,
    saveAndRebuild: (edit, onSaved) => void saveAndRebuild(edit, onSaved),
  };
}
