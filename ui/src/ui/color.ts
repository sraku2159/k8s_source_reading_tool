import type { MantineColorsTuple } from "@mantine/core";

/*
 * 色の計算。テーマの色（10 個の色の並び）を基準の色から作る関数と、文字と背景のコントラスト比を測る関数を置く。
 * どれも引数だけで結果が決まる純粋な関数で、React にも Mantine の実行時の値にも依存しない。
 *
 * 色の明るさは OKLCH（人の目に近い明るさ L、鮮やかさ C、色相 h）で扱う。HSL と違い、色相を替えても同じ L なら
 * ほぼ同じ明るさに見えるので、役割ごとの色の並びの明るさをそろえやすい。
 */

/** 0 から 255 の sRGB の値と、0 から 1 の不透明度。 */
export type Rgba = { r: number; g: number; b: number; a: number };

/** OKLCH の値。l は 0 から 1、c は 0 から 0.4 ほど、h は度。 */
export type Oklch = { l: number; c: number; h: number };

const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));

/** `#rgb`、`#rrggbb`、`#rrggbbaa`、`rgb(...)`、`rgba(...)` を読む。読めない形はエラーにする。 */
export function parseColor(color: string): Rgba {
  const s = color.trim().toLowerCase();
  const hex = /^#([0-9a-f]{3}|[0-9a-f]{6}|[0-9a-f]{8})$/.exec(s);
  if (hex) {
    const h = hex[1].length === 3 ? [...hex[1]].map((c) => c + c).join("") : hex[1];
    const byte = (i: number) => parseInt(h.slice(i, i + 2), 16);
    return { r: byte(0), g: byte(2), b: byte(4), a: h.length === 8 ? byte(6) / 255 : 1 };
  }
  const fn = /^rgba?\(([^)]+)\)$/.exec(s);
  if (fn) {
    const [r, g, b, a = 1] = fn[1].split(/[\s,/]+/).map(Number);
    if ([r, g, b, a].every((v) => Number.isFinite(v))) {
      return { r, g, b, a };
    }
  }
  throw new Error(`読めない色: ${color}`);
}

const byteHex = (v: number) =>
  Math.round(clamp(v, 0, 255))
    .toString(16)
    .padStart(2, "0");

/** `#rrggbb` の形にする。不透明度は捨てる。 */
export function toHex({ r, g, b }: Rgba): string {
  return `#${byteHex(r)}${byteHex(g)}${byteHex(b)}`;
}

/** `#rrggbbaa` の形にする（Monaco のテーマの色はこの形で不透明度を書く）。 */
export function toHexWithAlpha({ r, g, b, a }: Rgba): string {
  return `${toHex({ r, g, b, a })}${byteHex(a * 255)}`;
}

/** color を不透明度 a にした `rgba(...)`。 */
export function withAlpha(color: string, a: number): string {
  const { r, g, b } = parseColor(color);
  return `rgba(${r}, ${g}, ${b}, ${a})`;
}

/** 半透明の色 top を、不透明な背景 bottom の上に重ねた色。 */
export function composite(top: string, bottom: string): string {
  const t = parseColor(top);
  const b = parseColor(bottom);
  const mix = (x: number, y: number) => x * t.a + y * (1 - t.a);
  return toHex({ r: mix(t.r, b.r), g: mix(t.g, b.g), b: mix(t.b, b.b), a: 1 });
}

const toLinear = (v: number) => {
  const c = v / 255;
  return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
};
const fromLinear = (v: number) => 255 * (v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055);

/** WCAG 2 の相対輝度。 */
export function relativeLuminance(color: string): number {
  const { r, g, b } = parseColor(color);
  return 0.2126 * toLinear(r) + 0.7152 * toLinear(g) + 0.0722 * toLinear(b);
}

/**
 * WCAG 2 のコントラスト比（1 から 21）。半透明の色は、それぞれ下の色に重ねてから測る。text が半透明なら
 * background に、background が半透明なら呼ぶ側で composite してから渡す。
 */
export function contrastRatio(text: string, background: string): number {
  const fg = composite(text, background);
  const [hi, lo] = [relativeLuminance(fg), relativeLuminance(background)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

/** 線形の sRGB を OKLab にする（Björn Ottosson の式）。 */
function linearToOklab(r: number, g: number, b: number): [number, number, number] {
  const l = Math.cbrt(0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b);
  const m = Math.cbrt(0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b);
  const s = Math.cbrt(0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b);
  return [
    0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s,
    1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s,
    0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s,
  ];
}

function oklabToLinear(L: number, A: number, B: number): [number, number, number] {
  const l = (L + 0.3963377774 * A + 0.2158037573 * B) ** 3;
  const m = (L - 0.1055613458 * A - 0.0638541728 * B) ** 3;
  const s = (L - 0.0894841775 * A - 1.291485548 * B) ** 3;
  return [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ];
}

/** 色を OKLCH にする。 */
export function toOklch(color: string): Oklch {
  const { r, g, b } = parseColor(color);
  const [L, A, B] = linearToOklab(toLinear(r), toLinear(g), toLinear(b));
  const h = (Math.atan2(B, A) * 180) / Math.PI;
  return { l: L, c: Math.hypot(A, B), h: h < 0 ? h + 360 : h };
}

const inGamut = (rgb: readonly number[]) => rgb.every((v) => v >= -1e-4 && v <= 1 + 1e-4);

/**
 * OKLCH を `#rrggbb` にする。sRGB で出せない色は、明るさと色相を保ったまま鮮やかさを下げて出せる色にする
 * （明るさをそろえるのが目的なので、明るさは変えない）。
 */
export function oklchToHex({ l, c, h }: Oklch): string {
  const rad = (h * Math.PI) / 180;
  const linear = (chroma: number) => oklabToLinear(l, chroma * Math.cos(rad), chroma * Math.sin(rad));
  let chroma = c;
  if (!inGamut(linear(chroma))) {
    // 出せる鮮やかさの上限を二分探索で探す。
    let [lo, hi] = [0, c];
    for (let i = 0; i < 24; i++) {
      const mid = (lo + hi) / 2;
      [lo, hi] = inGamut(linear(mid)) ? [mid, hi] : [lo, mid];
    }
    chroma = lo;
  }
  const [r, g, b] = linear(chroma).map((v) => fromLinear(clamp(v, 0, 1)));
  return toHex({ r, g, b, a: 1 });
}

/**
 * 色の並びの、0 番（いちばん明るい）から 9 番（いちばん暗い）までの明るさ（OKLCH の L）。どの役割も同じ明るさの
 * 並びにするので、番号が同じなら役割が違ってもほぼ同じ明るさに見える。Mantine は明るい色の画面で 1 番を淡い背景に、
 * 7 番（primaryShade.light）を塗りに、暗い色の画面で 4 番（primaryShade.dark）を塗りと文字に使う（theme.ts）。
 */
export const rampLightness = [0.97, 0.93, 0.87, 0.8, 0.73, 0.65, 0.57, 0.5, 0.43, 0.36] as const;

/**
 * 番号ごとの鮮やかさの倍率。基準の色の鮮やかさにかける。両端（ほぼ白とほぼ黒の近く）は鮮やかさを抑え、
 * 真ん中を基準の色の鮮やかさにする。
 */
const rampChroma = [0.25, 0.45, 0.7, 0.9, 1, 1, 0.95, 0.85, 0.75, 0.65] as const;

/**
 * 基準の色から 10 個の色の並びを作る。基準の色の色相と鮮やかさを使い、明るさは rampLightness の並びにする。
 * 基準の色の明るさは使わない（どの役割も同じ明るさの並びにするため）。
 */
export function rampFromColor(base: string): MantineColorsTuple {
  const { c, h } = toOklch(base);
  const shades = rampLightness.map((l, i) => oklchToHex({ l, c: c * rampChroma[i], h }));
  return shades as unknown as MantineColorsTuple;
}

/** 灰色の並びを作る。lightness は 0 番から 9 番までの明るさ（OKLCH の L）。色相 h にわずかな鮮やかさ c を付ける。 */
export function grayRamp(lightness: readonly number[], h: number, c: number): MantineColorsTuple {
  if (lightness.length !== 10) {
    throw new Error(`灰色の並びは 10 個の明るさで作る: ${lightness.length} 個`);
  }
  return lightness.map((l) => oklchToHex({ l, c, h })) as unknown as MantineColorsTuple;
}
