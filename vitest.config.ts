import { mergeConfig } from 'vitest/config';
import dashboard from './apps/dashboard/vite.config.ts';

// Every unit test in the repository. Playwright owns the *.spec.ts files.
export default mergeConfig(dashboard, {
  root: import.meta.dirname,
  test: {
    include: ['{apps,packages,scripts,tests}/**/*.test.{ts,tsx}'],
    testTimeout: 20_000, // a screen test on a busy CI machine
    environment: './tests/client-environment.ts',
    coverage: {
      provider: 'v8',
      // Listing the sources counts files no test loads as uncovered.
      include: ['apps/{dashboard,desktop,web}/src/**/*.{ts,tsx,vue}', 'packages/**/*.ts'],
      exclude: [
        '**/*.d.ts',
        '**/*.test.{ts,tsx}',
        'apps/dashboard/src/features/coresearch/viewers/vendor/**',
        'apps/dashboard/src/data/emoji-data.ts',
        'packages/plugins/generated/**',
      ],
      reporter: ['text-summary', 'json-summary'],
      // CI fails below these; raise them, never lower them. Screens have their
      // own floor, so well-tested TypeScript cannot hide untested ones.
      thresholds: { statements: 84, '**/*.vue': { statements: 82 } },
    },
  },
});
