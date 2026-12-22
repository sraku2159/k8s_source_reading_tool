import { useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { SourceEditAuthor } from "../../gen/ui/v1/ui_pb";
import { mergeSettings, noEdits, settingsErrorMessage } from "../component/settings";
import { useRebuild, type RebuildStatus, type RecordChoice } from "../component/useRebuild";
import { saveEditErrorMessage } from "./sourceEdit";

/** 版を残す中身。 */
export interface EditToSave {
  /** もとにする版の ID。空ならコミットのまま。 */
  base: string;
  /** 書き換えたあとのファイルの中身すべて。 */
  content: string;
  /** 版の一言（なくてもよい）。 */
  note: string;
}

/** 版を残してビルドし直す操作と、その進み具合。 */
export interface SaveAndRebuild {
  /** 設定値を読むか、版を残している最中か。 */
  saving: boolean;
  /** 設定値を読むか、版を残すのに失敗したとき（画面に出す文）。 */
  saveError?: string;
  /** ビルドし直しの進み具合。 */
  rebuild: RebuildStatus;
  /** 起動を最初から記録するかの選択と、記録できなかった知らせ。 */
  recording: RecordChoice;
  /** 進めている途中か（押せないようにする）。 */
  busy: boolean;
  /** edit を版に残し、残せたら onSaved に版の ID を渡してから、その版を重ねてビルドし直す。 */
  saveAndRebuild: (edit: EditToSave, onSaved: (id: string) => void) => void;
}

/**
 * 読む画面で書き換えた path のファイルを版に残し、その版を重ねて component をビルドし直す。
 * RebuildComponent は前の設定値を引き継がないので、最後のビルドの設定値をそのまま渡す。
 */
export function useSaveAndRebuild(component: string, path: string): SaveAndRebuild {
  const { cluster, sourceEdits } = useApi();
  const { rebuild, record, setRecord, unrecorded, ...rebuildStatus } = useRebuild(component);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string>();

  const saveAndRebuild = async ({ base, content, note }: EditToSave, onSaved: (id: string) => void) => {
    setSaving(true);
    setSaveError(undefined);
    try {
      const settings = await cluster.getComponentSettings({ component }).then(
        (res) => mergeSettings(res, noEdits),
        (err: unknown) => Promise.reject(new Error(settingsErrorMessage(err, component))),
      );
      const { id } = await sourceEdits
        .saveSourceEdit({ component, base, path, content, author: SourceEditAuthor.HUMAN, note })
        .catch((err: unknown) => Promise.reject(new Error(saveEditErrorMessage(err))));
      onSaved(id);
      rebuild(settings, id);
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  return {
    saving,
    saveError,
    rebuild: rebuildStatus,
    recording: { record, setRecord, unrecorded },
    busy: saving || rebuildStatus.sending || rebuildStatus.waiting,
    saveAndRebuild: (edit, onSaved) => void saveAndRebuild(edit, onSaved),
  };
}
