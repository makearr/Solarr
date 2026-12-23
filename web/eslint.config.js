import js from "@eslint/js";
import tseslint from "typescript-eslint";
import reactHooks from "eslint-plugin-react-hooks";

// The rules of hooks are invisible to tsc. See documentation/contributing/web-interface.md.
export default tseslint.config(
  // e2e/ is the Playwright suite: its own package, its own dependencies, not
  // part of the bundle this config lints.
  { ignores: ["src/api/schema.d.ts", "e2e/**"] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    files: ["src/**/*.{ts,tsx}"],
    plugins: { "react-hooks": reactHooks },
    // Every rule an error, the React Compiler ones of v7 included: a warning does not fail the build, so it would only pile up.
    rules: {
      ...Object.fromEntries(Object.keys(reactHooks.configs.flat.recommended.rules).map((name) => [name, "error"])),
      // TanStack Virtual's functions cannot be memoised by the compiler; the rule only restates that.
      "react-hooks/incompatible-library": "off",
    },
  },
  {
    // A test probe captures the hook's value in a module variable on purpose.
    files: ["src/**/*.test.tsx"],
    rules: { "react-hooks/globals": "off" },
  },
);
