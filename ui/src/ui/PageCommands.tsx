import { useHotkeys } from "@mantine/hooks";
import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { shortcutBindings, type Command } from "./commands";

/*
 * ページが操作の一覧（Cmd+K）に足す操作。ページは usePageCommands で今の操作を渡し、Layout の操作の一覧は
 * 開くたびに pageCommands で集める。操作は描くたびに作り直されるので、登録するのは「今の操作を返す関数」だけにし、
 * 描くたびに登録し直さない。
 */

/** 操作を集める先。add は外す関数を返す。 */
export type PageCommandRegistry = {
  add: (source: () => readonly Command[]) => () => void;
  commands: () => Command[];
};

/** 新しい集める先。足した順に操作を並べる。 */
export function createPageCommandRegistry(): PageCommandRegistry {
  const sources = new Set<() => readonly Command[]>();
  return {
    add: (source) => {
      sources.add(source);
      return () => {
        sources.delete(source);
      };
    },
    commands: () => [...sources].flatMap((s) => s()),
  };
}

const RegistryContext = createContext<PageCommandRegistry | undefined>(undefined);

/** ページの操作を集める範囲。Layout が置く。 */
export function PageCommandsProvider({ children }: { children: ReactNode }) {
  const [registry] = useState(createPageCommandRegistry);
  return <RegistryContext value={registry}>{children}</RegistryContext>;
}

/** 今のページが足した操作。範囲の外では空。 */
export function usePageCommandRegistry(): PageCommandRegistry | undefined {
  return useContext(RegistryContext);
}

/**
 * 今のページの操作を、操作の一覧に足す。ページを離れると外す。範囲の外（部品だけのテストなど）では一覧には足さない。
 * shortcut を付けた操作は、キーを押すだけでも run する。入力フィールドとエディタ（Monaco の入力は textarea）で打っているあいだは
 * 反応しない（useHotkeys のデフォルト）。
 */
export function usePageCommands(commands: readonly Command[]): void {
  const registry = useContext(RegistryContext);
  const latest = useRef(commands);
  useEffect(() => {
    latest.current = commands;
  });
  useEffect(() => registry?.add(() => latest.current), [registry]);
  useHotkeys(shortcutBindings(commands));
}
