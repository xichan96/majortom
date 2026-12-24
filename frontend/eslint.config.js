import js from '@eslint/js'
import tseslint from 'typescript-eslint'
import reactHooks from 'eslint-plugin-react-hooks'

// Flat config. Only correctness-oriented rules are on: type-checked linting and
// formatting/whitespace rules are deliberately left out so the gate stays fast
// and never fights `tsc --noEmit`.
//
// From eslint-plugin-react-hooks we enable the two classic rules only. The
// plugin also ships React-Compiler rules (refs, set-state-in-effect, …): they
// flag the deliberate "latest closure ref" pattern in App.tsx and two
// state-sync effects, so they stay off until that tree is refactored.
export default tseslint.config(
  { ignores: ['dist/**', 'node_modules/**', 'scripts/**'] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    files: ['src/**/*.{ts,tsx}'],
    plugins: { 'react-hooks': reactHooks },
    rules: {
      'react-hooks/rules-of-hooks': 'error',
      'react-hooks/exhaustive-deps': 'warn',
      '@typescript-eslint/no-unused-vars': ['error', { argsIgnorePattern: '^_', varsIgnorePattern: '^_' }],
    },
  },
)