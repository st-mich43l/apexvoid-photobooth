import { afterAll } from "vitest";

// Importing @wailsio/runtime starts a 50 ms poll. A test file that ends sooner takes `window` away
// before the poll fires, which fails the whole run although every test passed. Stop what is left.
const started = new Set<ReturnType<typeof setInterval>>();
const start = globalThis.setInterval;
globalThis.setInterval = ((...args: Parameters<typeof setInterval>) => {
  const id = start(...args);
  started.add(id);
  return id;
}) as typeof setInterval;

afterAll(() => {
  for (const id of started) clearInterval(id);
  started.clear();
});
