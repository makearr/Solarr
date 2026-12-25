/// <reference types="vite/client" />
import ts from "typescript";
import { describe, expect, it } from "vitest";

const sources = import.meta.glob<string>(["../**/*.{ts,tsx}", "!../**/*.test.{ts,tsx}", "!../api/schema.d.ts", "!./i18n.ts"], { query: "?raw", import: "default", eager: true });

/** JSX attributes and object properties whose string a person reads. */
const shown = new Set([
  "label", "help", "description", "hint", "placeholder", "title", "aria-label", "alt", "body", "emptyText", "emptyTitle", "emptyBody", "message", "heading",
  "tooltip", "confirmLabel", "saveLabel", "submitLabel", "subtitle", "summary", "caption", "empty", "header", "text", "tip", "holds", "unset",
]);

// Names, units and example values that read the same in every language.
const UNTRANSLATED = /^(KB|MB|GB|TB|KiB|MiB|GiB|TiB|kbps|Mbps|kHz|Hz|px|ms|FlareSolverr|TheTVDB|TMDB|MusicBrainz|IMDb|Jellyfin|Navidrome|Plex|Prowlarr|SABnzbd|qBittorrent|X-Api-Key|YouTube|AC3|E-AC3|MP3|AV1|VP9|MPEG-2|QP|CQ)$/;

/** Whether a source string holds words: not an address, a path, a catalogue key or a name. */
function says(value: string): boolean {
  const v = value.replace(/\s+/g, " ").trim();
  if (!/\p{L}{2,}/u.test(v)) return false;
  if (/^(https?|socks5?|ftp):\/\/\S*$/.test(v) || /^\/[\w./{}-]*$/.test(v)) return false;
  if (/^[a-z]\w*(\.\w+)+$/.test(v)) return false;
  return !UNTRANSLATED.test(v);
}

/** The strings an expression can show: itself, or a branch of a ternary, &&, || or ??. */
function branches(node: ts.Expression): string[] {
  if (ts.isStringLiteralLike(node)) return [node.text];
  if (ts.isTemplateExpression(node)) return [[node.head.text, ...node.templateSpans.map((span) => span.literal.text)].join(" ")];
  if (ts.isParenthesizedExpression(node)) return branches(node.expression);
  if (ts.isConditionalExpression(node)) return [...branches(node.whenTrue), ...branches(node.whenFalse)];
  if (ts.isBinaryExpression(node) && [ts.SyntaxKind.AmpersandAmpersandToken, ts.SyntaxKind.BarBarToken, ts.SyntaxKind.QuestionQuestionToken].includes(node.operatorToken.kind)) return branches(node.right);
  return [];
}

// A sentence wherever it is written: a capitalised word, then a lower-case one. Returned notes and messages have no attribute to go by.
const SENTENCE = /^(A|[A-Z][a-z]+)[,:]? [a-z*]/;

// A word as a person reads it, and the names tables of them go by.
const WORD = /^[A-Z][a-z]+( [a-z]+)*$/;
const LABELS = /(^|_)(LABELS?|VERBS|NAMES|PAST|WORDS?|TITLES|MESSAGES)$/;

// Data that reads like English: the shipped profile names and gender values the server stores, and a programming error nobody reads.
const DATA = /^(Ebook|Audiobook|Adult): |^Trans (woman|man)$|^usePlayer needs a PlayerProvider$/;

// Counts the English the screens write into JSX, props and labelled properties instead of lib/i18n.
function hardcodedStrings(path: string, text: string): string[] {
  const file = ts.createSourceFile(path, text, ts.ScriptTarget.ES2022, true, path.endsWith(".tsx") ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
  const found: string[] = [];
  const report = (values: string[]) => found.push(...values.filter(says).map((value) => value.replace(/\s+/g, " ").trim()));
  const visit = (node: ts.Node) => {
    // A word a plain function answers, and every value of a table of labels.
    if (ts.isReturnStatement(node) && node.expression) report(branches(node.expression).filter((value) => WORD.test(value) && !DATA.test(value)));
    if (ts.isVariableDeclaration(node) && LABELS.test(node.name.getText(file)) && node.initializer && ts.isObjectLiteralExpression(node.initializer)) {
      for (const property of node.initializer.properties) if (ts.isPropertyAssignment(property)) report(branches(property.initializer));
    }
    if (ts.isJsxText(node)) report([node.text]);
    else if (ts.isJsxExpression(node) && node.expression && (ts.isJsxElement(node.parent) || ts.isJsxFragment(node.parent))) report(branches(node.expression));
    else if (ts.isJsxAttribute(node) && shown.has(node.name.getText(file)) && node.initializer) {
      if (ts.isStringLiteral(node.initializer)) report([node.initializer.text]);
      else if (ts.isJsxExpression(node.initializer) && node.initializer.expression) report(branches(node.initializer.expression));
    } else if (ts.isPropertyAssignment(node) && shown.has(node.name.getText(file).replace(/["']/g, ""))) report(branches(node.initializer));
    if (ts.isStringLiteralLike(node) || ts.isTemplateExpression(node)) {
      const value = (branches(node)[0] ?? "").replace(/\s+/g, " ").trim();
      const compared = ts.isBinaryExpression(node.parent) && node.parent.operatorToken.kind === ts.SyntaxKind.EqualsEqualsEqualsToken;
      if (!compared && SENTENCE.test(value) && !DATA.test(value) && !found.includes(value)) found.push(value);
    }
    ts.forEachChild(node, visit);
  };
  visit(file);
  return found;
}

describe("i18n coverage", () => {
  it("finds English written as text, as a branch, in a template and in a labelled property", () => {
    const written = 'const a = <p title={x ? "one more" : t("a.b")}>left out {n}{`of ${n}`}</p>; const b = { label: "Name" };';
    expect(hardcodedStrings("x.tsx", written)).toEqual(["one more", "left out", "of", "Name"]);
  });

  it("finds a sentence returned or passed on", () => {
    expect(hardcodedStrings("x.ts", 'const f = () => { setNote("Refresh failed"); return `Imported by: ${x}`; };')).toEqual(["Refresh failed", "Imported by:"]);
  });

  it("finds a word a function answers, a table of labels and what a confirmation asks", () => {
    const written = 'const f = () => { return "Paused"; }; const DOWNLOAD_VERBS = { a: "Grabbed" }; const TONE = { a: "text-ok" }; ask({ title: "Sure?", confirmLabel: "Delete it" });';
    expect(hardcodedStrings("x.ts", written)).toEqual(["Paused", "Grabbed", "Sure?", "Delete it"]);
  });

  it("leaves names, addresses, units and catalogue keys alone", () => {
    expect(hardcodedStrings("x.tsx", 'const a = <p title="setup.downloader">GB <span placeholder="https://example.com" />{"/data/music"}</p>;')).toEqual([]);
  });

  it("leaves no English written into a screen: it comes from lib/i18n", () => {
    const actual: Record<string, string[]> = {};
    for (const [path, text] of Object.entries(sources)) {
      const found = hardcodedStrings(path, text);
      if (found.length > 0) actual[path.replace("../", "")] = found;
    }
    expect(Object.keys(sources).length).toBeGreaterThan(200);
    expect(actual).toEqual({});
    // Parsing every screen takes seconds while other checks share the machine.
  }, 60_000);
});

const catalogueSource = import.meta.glob<string>("./i18n.ts", { query: "?raw", import: "default", eager: true })["./i18n.ts"] ?? "";

describe("the catalogue", () => {
  // A bulk move once carried JSX expressions and comments into messages, which then showed as code on screen.
  it("holds text, not code", () => {
    const entries = catalogueSource.split("\nexport type MessageKey")[0]?.split("\n").filter((line) => /^\s+"[\w.]+": /.test(line)) ?? [];
    const code = entries.filter((line) => /`|\$\{|\?\.|\*\/|\/\*|=>|\breturn \(|\bconst \{/.test(line.replace(/^\s+"[\w.]+": /, "")));
    expect(entries.length).toBeGreaterThan(1000);
    expect(code).toEqual([]);
  });
});
