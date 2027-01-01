import { configDefaults, defineConfig, mergeConfig } from 'vitest/config';
import viteConfig from './vite.config.ts';

export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      // Playwright's specs live in e2e/ and also end in .spec.ts; Vitest must not
      // try to run them. Unit tests of e2e's own tools (e2e/*.test.mjs) do run.
      exclude: [...configDefaults.exclude, 'e2e/**/*.spec.ts', 'e2e/fixtures/**', 'e2e/support/**'],
      // A due date and a calendar day are local, so their tests run in several
      // time zones, and Node only honours a change of TZ outside a worker thread.
      // Every file runs in a process of its own: picking files by glob missed
      // them in a checkout under a dot folder (such as a git worktree in
      // .claude/), where `**` does not reach, and they then ran in one zone only.
      pool: 'forks',
      // Vitest empties every stylesheet a test imports, ?raw included. The colour
      // tokens are read as text by their contrast test (packages/ui/src/tokens.test.ts).
      css: { include: [/packages\/ui\/src\/tokens\.css/] },
      // Node 25 and later have a localStorage of their own, which is empty
      // without --localstorage-file and hides happy-dom's, so a test's page has
      // no storage. Tests run with the browser's, as on older Node. Vitest 5
      // handles this itself (vitest-dev/vitest#10293).
      execArgv: Number(process.versions.node.split('.')[0]) >= 25 ? ['--no-webstorage'] : [],
    },
  })
);
