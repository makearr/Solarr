import { expect, test } from "vitest";

import css from "../index.css?raw";
import { SCHEMES } from "./theme";

type Tokens = Readonly<Record<string, string>>;
type Colour = readonly [number, number, number, number];

interface Rule {
  readonly selector: string;
  readonly tokens: Tokens;
}

/** The token blocks of index.css, in the order they are written. */
function rules(source: string): Rule[] {
  const bare = source.replace(/\/\*[\s\S]*?\*\//g, "");
  const found: Rule[] = [];
  for (const match of bare.matchAll(/([^{};]+)\{([^{}]*)\}/g)) {
    const tokens = Object.fromEntries([...match[2]!.matchAll(/(--color-[\w-]+):\s*([^;]+);/g)].map((m) => [m[1]!.slice(8), m[2]!.trim()]));
    if (Object.keys(tokens).length > 0) found.push({ selector: match[1]!.trim(), tokens });
  }
  return found;
}

/** What one theme's page, or one region of it, sees. */
function tokensFor(theme: string, region?: "sidebar" | "header"): Tokens {
  let tokens: Tokens = {};
  for (const rule of rules(css)) {
    const own = rule.selector === "@theme" || rule.selector.includes(`"${theme}"`);
    const scoped = /\[data-region="(\w+)"\]/.exec(rule.selector)?.[1];
    if (rule.selector.endsWith("option")) continue;
    if (own && (scoped === undefined || scoped === region)) tokens = { ...tokens, ...rule.tokens };
  }
  return tokens;
}

function linear(channel: number): number {
  return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
}

function parse(value: string | undefined, tokens: Tokens): Colour {
  if (value === undefined) throw new Error(`a token is missing: ${JSON.stringify(tokens)}`);
  const reference = /^var\(--color-([\w-]+)\)$/.exec(value);
  if (reference) return parse(tokens[reference[1]!], tokens);
  if (value.startsWith("#")) {
    const hex = value.length === 4 ? [...value.slice(1)].map((c) => c + c).join("") : value.slice(1);
    return [0, 2, 4].map((at) => parseInt(hex.slice(at, at + 2), 16) / 255).concat(1) as unknown as Colour;
  }
  const rgb = /^rgb\((\d+) (\d+) (\d+) \/ ([\d.]+)\)$/.exec(value);
  if (rgb) return [Number(rgb[1]) / 255, Number(rgb[2]) / 255, Number(rgb[3]) / 255, Number(rgb[4])];
  const oklch = /^oklch\(([\d.]+)% ([\d.]+) ([\d.]+)\)$/.exec(value);
  if (!oklch) throw new Error(`cannot read the colour ${value}`);
  const [L, C, h] = [Number(oklch[1]) / 100, Number(oklch[2]), (Number(oklch[3]) * Math.PI) / 180];
  const [a, b] = [C * Math.cos(h), C * Math.sin(h)];
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3;
  const encode = (c: number) => Math.min(1, Math.max(0, c <= 0.0031308 ? c * 12.92 : 1.055 * c ** (1 / 2.4) - 0.055));
  return [
    encode(4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s),
    encode(-1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s),
    encode(-0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s),
    1,
  ];
}

function over(top: Colour, under: Colour): Colour {
  return ([0, 1, 2] as const).map((i) => top[i] * top[3] + under[i] * (1 - top[3])).concat(1) as unknown as Colour;
}

function luminance([r, g, b]: Colour): number {
  return 0.2126 * linear(r) + 0.7152 * linear(g) + 0.0722 * linear(b);
}

function ratio(a: Colour, b: Colour): number {
  const [one, two] = [luminance(a), luminance(b)];
  return (Math.max(one, two) + 0.05) / (Math.min(one, two) + 0.05);
}

const THEME_IDS = [...new Set(SCHEMES.flatMap((scheme) => [scheme.light, scheme.dark]).filter((id): id is string => id !== undefined))];

function failures(theme: string): string[] {
  const failed: string[] = [];
  const page = tokensFor(theme);
  const sidebarRegion = css.includes(`[data-theme="${theme}"]`) && ["lidarr", "sonarr", "radarr"].includes(theme);
  const check = (where: string, tokens: Tokens, ink: string, ground: string, under: Colour) => {
    const background = over(parse(tokens[ground], tokens), under);
    const got = ratio(over(parse(tokens[ink], tokens), background), background);
    if (got < 4.5) failed.push(`${theme} ${where}: ${ink} on ${ground} ${got.toFixed(2)}`);
  };
  const scopes: [string, Tokens, string[]][] = [["page", page, ["canvas", "surface", "raised", ...(sidebarRegion ? [] : ["sidebar"])]]];
  if (sidebarRegion) scopes.push(["sidebar", tokensFor(theme, "sidebar"), ["canvas", "surface", "raised", "sidebar"]]);
  for (const [where, tokens, grounds] of scopes) {
    const canvas = parse(tokens.canvas, tokens);
    for (const ground of grounds) for (const ink of ["ink", "ink-muted"]) check(where, tokens, ink, ground, canvas);
    for (const ground of ["canvas", "surface"]) check(where, tokens, "accent", ground, canvas);
    check(where, tokens, "accent-ink", "accent-fill", canvas);
    check(where, tokens, "active-ink", "active", canvas);
    if (where === "page") for (const ink of ["ok", "warn", "danger", "busy"]) check(where, tokens, ink, "surface", canvas);
  }
  const header = tokensFor(theme, "header");
  const bar = parse(header.header, header);
  for (const ground of ["header", "canvas", "surface"]) for (const ink of ["ink", "ink-muted"]) check("header", header, ink, ground, bar);
  return failed;
}

test("every theme's text reaches 4.5:1 on the grounds it is written on", () => {
  expect(THEME_IDS).toHaveLength(9);
  expect(THEME_IDS.flatMap(failures)).toEqual([]);
});
