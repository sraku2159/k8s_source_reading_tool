// vitest の準備。jsdom にない、部品ライブラリ（Mantine）が使うブラウザの API を足す。Node の環境で動くテスト
// （yamlWorker.contract.test.ts など）には window がないので、何もしない。
if (typeof window !== "undefined") {
  if (!window.matchMedia) {
    window.matchMedia = (query: string): MediaQueryList => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    });
  }
  // jsdom は配置を計算しないので、見えるところまで動かす操作は何もしない。
  window.Element.prototype.scrollIntoView ??= () => {};
  if (typeof window.ResizeObserver === "undefined") {
    window.ResizeObserver = class {
      observe() {}
      unobserve() {}
      disconnect() {}
    };
  }
}
