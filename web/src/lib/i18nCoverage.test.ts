/// <reference types="vite/client" />
import ts from "typescript";
import { describe, expect, it } from "vitest";

const sources = import.meta.glob<string>(["../app/**/*.tsx", "../ui/**/*.tsx", "../list/**/*.tsx", "!**/*.test.tsx"], { query: "?raw", import: "default", eager: true });

// A phrase: capitalised, two or more words. A lone word is a name, a unit or a key, and is left to review.
const phrase = /^[A-Z][a-z]+[.,:;!?]?(?: [A-Za-z0-9,'’.:;"“”/()%&+!?—–…-]+)+$/;
const word = /^[A-Z][a-z]{3,}…?$/;
const shown = new Set([
  "label", "help", "description", "hint", "placeholder", "title", "aria-label", "alt", "emptyText", "message", "heading", "tooltip",
  "confirmLabel", "saveLabel", "submitLabel", "subtitle", "summary", "caption", "empty", "header", "text", "tip",
]);

// Counts the English the screens write into JSX, props, labelled properties and conditional branches instead of lib/i18n.
function hardcodedStrings(path: string, text: string): string[] {
  const file = ts.createSourceFile(path, text, ts.ScriptTarget.ES2022, true, ts.ScriptKind.TSX);
  const found: string[] = [];
  const visit = (node: ts.Node) => {
    if (ts.isJsxText(node)) {
      const value = node.text.trim().replace(/\s+/g, " ");
      if (phrase.test(value) || word.test(value)) found.push(value);
    }
    if (ts.isJsxAttribute(node) && shown.has(node.name.getText(file)) && node.initializer && ts.isStringLiteral(node.initializer) && (phrase.test(node.initializer.text) || word.test(node.initializer.text))) {
      found.push(node.initializer.text);
    }
    if (ts.isPropertyAssignment(node) && shown.has(node.name.getText(file)) && ts.isStringLiteral(node.initializer) && (phrase.test(node.initializer.text) || word.test(node.initializer.text))) {
      found.push(node.initializer.text);
    }
    if (ts.isConditionalExpression(node)) {
      for (const branch of [node.whenTrue, node.whenFalse]) {
        if (ts.isStringLiteral(branch) && phrase.test(branch.text)) found.push(branch.text);
      }
    }
    ts.forEachChild(node, visit);
  };
  visit(file);
  return found;
}

describe("i18n coverage", () => {
  it("leaves no English phrase written into a screen: it comes from lib/i18n", () => {
    const actual: Record<string, string[]> = {};
    for (const [path, text] of Object.entries(sources)) {
      const found = hardcodedStrings(path, text);
      if (found.length > 0) actual[path.replace("../", "")] = found;
    }
    expect(actual).toEqual({});
  });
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
