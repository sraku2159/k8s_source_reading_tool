import { Code } from "@connectrpc/connect";
import { failureNotice, type FailureNotice } from "../../api/failure";
import { NumberSettingId, type NumberSetting } from "../../gen/ui/v1/settings_pb";
import type { Parsed } from "../../ui/useParsedForm";

/** 整数の設定1つの、画面での説明。 */
export interface NumberSettingText {
  id: NumberSettingId;
  label: string;
  unit: string;
  /** 何の値か、変えると何が変わるか。 */
  description: string;
  /** 変えた値を、いつから使うか。 */
  effect: string;
}

/** 整数の設定をまとめて出すときの、見出しと中身。 */
export interface NumberSettingGroup {
  title: string;
  settings: readonly NumberSettingText[];
}

const nextRecording = "次に始める記録から使います。記録の途中で変えても、その記録は前の値のまま続きます。";

/** 画面に出す順の、整数の設定のすべて。 */
export const numberSettingGroups: readonly NumberSettingGroup[] = [
  {
    title: "記録を自動で終える条件",
    settings: [
      {
        id: NumberSettingId.QUIET_PERIOD,
        label: "新しいステップが届かなくなってから記録を終えるまでの時間",
        unit: "秒",
        description:
          "長くすると、間を空けて始まる処理のステップまで記録できます。短くすると、記録が早く終わり、すぐに読み始められます。",
        effect: nextRecording,
      },
      {
        id: NumberSettingId.MAX_DURATION,
        label: "記録の長さの上限",
        unit: "分",
        description:
          "新しいステップが届き続けていても、この時間がたつと記録を終えます。長い処理を最後まで記録したいときに長くします。ブレークポイントで止まっていた時間は数えません。",
        effect: nextRecording,
      },
    ],
  },
  {
    title: "関数の入口で取るスナップショット",
    settings: [
      {
        id: NumberSettingId.CAPTURE_BUDGET,
        label: "コンポーネントごとに残すスナップショットの大きさの上限",
        unit: "GiB",
        description:
          "大きくすると、スナップショットを多く残せますが、そのぶんディスクを使います。小さくすると、次に「データの送信」のページから送信したときに、ゴールに結んでいない古いスナップショットが消えることがあります。消えるスナップショットは送信する前にそのページに表示します。",
        effect: nextRecording,
      },
      {
        id: NumberSettingId.CAPTURE_LIMIT,
        label: "1回の記録でスナップショットを取る回数（関数を指定するときの初めの値）",
        unit: "回",
        description:
          "「詳しく記録する関数」のページで関数を指定するときに、はじめに選ばれている回数です。回数は関数ごとにそのページで変えられます。",
        effect: "次に指定する関数から使います。すでに指定した関数の回数は変わりません。",
      },
    ],
  },
  {
    title: "追跡のオーバーヘッドの測定",
    settings: [
      {
        id: NumberSettingId.OVERHEAD_RUNS,
        label: "追跡するときとしないときに、それぞれ送る回数（測るときの初めの値）",
        unit: "回",
        description:
          "「追跡のオーバーヘッドを測る」を開いたときに、はじめに入っている回数です。多くすると測定に時間がかかりますが、結果のばらつきが小さくなります。回数は測るたびに変えられます。",
        effect: "次に「データの送信」のページを開いたときから使います。",
      },
    ],
  },
  {
    title: "正式リリースの一覧",
    settings: [
      {
        id: NumberSettingId.RELEASE_INTERVAL,
        label: "GitHub に正式リリースを確かめ直す間隔",
        unit: "時間",
        description:
          "「クラスタを起動」で選べる Kubernetes と etcd のバージョンの一覧を、GitHub に確かめ直す間隔です。短くすると、新しいリリースに早く気づけます。長くすると、通信が減ります。",
        effect: "次に全体図を開いたときから使います。",
      },
    ],
  },
  {
    title: "リーダーを失ったコンポーネントの起動し直し",
    settings: [
      {
        id: NumberSettingId.RESTART_LIMIT,
        label: "1分のあいだに自動で起動し直す回数の上限",
        unit: "回",
        description:
          "kube-controller-manager と kube-scheduler は、ブレークポイントで長く止めると、リーダーを失って終わることがあります。そのときに、このツールが自動で起動し直す回数の上限です。上限に達すると、コンポーネントは終わったままになります。0 にすると、自動では起動し直しません。終わったコンポーネントは全体図の「クラスタを起動」で起動し直せます。",
        effect: "次にリーダーを失ったときから使います。",
      },
    ],
  },
];

/** いまの値と、どこの値か（例: 10 秒（デフォルト））。 */
export function describeNumber(setting: NumberSetting, unit: string): string {
  return `${setting.value} ${unit}（${setting.saved ? "この画面で保存した値" : "デフォルト"}）`;
}

/** 打った値を読む。整数で、範囲の中でなければ、エラーの文を返す。 */
export function parseNumber(text: string, { min, max }: { min: number; max: number }): Parsed<number> {
  const value = /^\d+$/.test(text.trim()) ? Number(text) : Number.NaN;
  return value >= min && value <= max
    ? { ok: true, value }
    : { ok: false, message: `${min} から ${max} までの整数で入れてください` };
}

/** 変えられなかったときの通知。 */
export function describeNumberError(label: string, err: unknown): FailureNotice {
  return failureNotice(`「${label}」の変更`, err, {
    [Code.InvalidArgument]: "保存できない値です。前の値のままです",
    [Code.FailedPrecondition]: "設定を保存するファイルを読めないか、書けません。前の値のままです",
  });
}
