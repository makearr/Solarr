import js from "@eslint/js";
import tseslint from "typescript-eslint";
import reactHooks from "eslint-plugin-react-hooks";

// The rules of hooks are invisible to tsc. See documentation/web-interface.md.
export default tseslint.config(
  // e2e/ is the Playwright suite: its own package, its own dependencies, not
  // part of the bundle this config lints.
  { ignores: ["src/api/schema.d.ts", "e2e/**"] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    files: ["src/**/*.{ts,tsx}"],
    plugins: { "react-hooks": reactHooks },
    // v7's recommended set adds the React Compiler rules; the code is not written for the compiler, so the v5 pair stays.
    rules: {
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "warn",
    },
  },
);
