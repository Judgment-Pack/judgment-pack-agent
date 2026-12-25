import { defineConfig } from 'vitest/config'

// The helper runs in a host's Node process: no DOM, and a stub front on a loopback port per test.
export default defineConfig({
  test: {
    environment: 'node',
    include: ['**/*.test.ts'],
    exclude: ['node_modules/**', 'dist/**'],
    maxWorkers: 2,
    testTimeout: 20_000
  }
})
