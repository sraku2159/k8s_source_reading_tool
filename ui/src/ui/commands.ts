/*
 * 操作の一覧（Cmd+K、Windows と Linux では Ctrl+K）の中身。docs/decisions/0028-ui-design-rules.md の「これからの順番」の 4。
 * 操作の一覧の作り方と、打った語での絞り込みは純粋な関数にし、画面の部品（CommandList.tsx）は描くだけにする。
 */

/** 操作のまとまり。一覧の中の見出しになる。 */
export type CommandGroup = "このページ" | "移動" | "表示";

/**
 * 操作1つ。label は一覧に出す名前、keywords は label にないが絞り込みで当てたい語。run は選んだときにすること。
 * shortcut はキーボードのショートカット（Mantine の useHotkeys の書き方。例: "J"）。ページの操作に付けると、そのページを
 * 開いているあいだ、キーを押すだけで run する。一覧では名前の右に出す。
 */
export type Command = {
  id: string;
  group: CommandGroup;
  label: string;
  keywords?: readonly string[];
  shortcut?: string;
  run: () => void;
};

/** ショートカットを付けた操作を、useHotkeys に渡す並びにする。同じキーが2つあれば、先の操作を使う。 */
export function shortcutBindings(commands: readonly Command[]): [string, () => void][] {
  const seen = new Set<string>();
  return commands.flatMap((c): [string, () => void][] => {
    const key = c.shortcut?.toLowerCase();
    if (key === undefined || seen.has(key)) {
      return [];
    }
    seen.add(key);
    return [[key, c.run]];
  });
}

/** 打った語の比べ方をそろえる。大文字と小文字、全角と半角の英数字を同じに扱い、前後の空白を外す。 */
export function normalizeQuery(s: string): string {
  return s.normalize("NFKC").toLowerCase().trim();
}

/**
 * 打った語で操作を絞る。空白で区切った語がすべて、label か keywords のどれかに入っている操作を残す。並びは元の
 * 並びのまま、label の頭から始まる操作を前に出す。何も打っていないときは全部を返す。
 */
export function filterCommands(commands: readonly Command[], query: string): Command[] {
  const words = normalizeQuery(query).split(/\s+/).filter(Boolean);
  if (words.length === 0) {
    return [...commands];
  }
  const texts = (c: Command) => [c.label, ...(c.keywords ?? [])].map(normalizeQuery);
  const matched = commands.filter((c) => words.every((w) => texts(c).some((t) => t.includes(w))));
  const startsWith = (c: Command) => normalizeQuery(c.label).startsWith(words[0]);
  return [...matched.filter(startsWith), ...matched.filter((c) => !startsWith(c))];
}

/** 一覧で選んでいる位置を、件数の中で上下に動かす。端を越えたら反対の端に回る。件数が 0 のときは 0。 */
export function moveSelection(index: number, delta: number, count: number): number {
  if (count === 0) {
    return 0;
  }
  return (((index + delta) % count) + count) % count;
}

/** 操作の一覧を作るのに使うもの。どれも Layout が持っている。 */
export type CommandSources = {
  pages: readonly { to: string; label: string }[];
  /** クラスタのページから戻る、開いていたゴール。クラスタのページを開いているときだけある。 */
  returnGoal?: { to: string; label: string };
  navigate: (to: string) => void;
  colorSchemes: readonly { value: string; label: string }[];
  setColorScheme: (value: string) => void;
  tones: readonly { id: string; label: string }[];
  setTone: (id: string) => void;
  menuCollapsed: boolean;
  toggleMenu: () => void;
};

/** 画面の色の選び方ごとの、操作の名前。 */
const colorSchemeLabel = (value: string, label: string) =>
  value === "auto" ? "画面の色を OS に合わせる" : `画面を${label}色にする`;

/**
 * 今の画面でできる操作の一覧。開いていたゴールに戻る（あるときだけ）、ページの移動、画面の色、色調、メニューの開閉の順に
 * 並べる。
 */
export function buildCommands(s: CommandSources): Command[] {
  const back = s.returnGoal;
  return [
    ...(back
      ? [
          {
            id: "return-goal",
            group: "移動",
            label: `「${back.label}」に戻る`,
            keywords: ["ゴールに戻る", back.to],
            run: () => s.navigate(back.to),
          } satisfies Command,
        ]
      : []),
    ...s.pages.map((p): Command => ({
      id: `page:${p.to}`,
      group: "移動",
      label: `${p.label}を開く`,
      keywords: [p.label, p.to],
      run: () => s.navigate(p.to),
    })),
    ...s.colorSchemes.map((c): Command => ({
      id: `scheme:${c.value}`,
      group: "表示",
      label: colorSchemeLabel(c.value, c.label),
      keywords: ["画面の色", c.label],
      run: () => s.setColorScheme(c.value),
    })),
    ...s.tones.map((t): Command => ({
      id: `tone:${t.id}`,
      group: "表示",
      label: `色調を${t.label}にする`,
      keywords: ["色調", t.label],
      run: () => s.setTone(t.id),
    })),
    {
      id: "menu",
      group: "表示",
      label: s.menuCollapsed ? "メニューを広げる" : "メニューを畳む",
      keywords: ["メニュー", "ナビ"],
      run: s.toggleMenu,
    },
  ];
}
