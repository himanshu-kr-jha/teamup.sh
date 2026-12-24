#!/usr/bin/env node
// Splits the browser tests into parts that take about the same time.
//
//   node web/e2e/shards.mjs <part> <parts>     the spec files of one part, space-separated
//   node web/e2e/shards.mjs --plan <parts>     every part with its expected minutes
//   node web/e2e/shards.mjs --update < logs    rewrite shard-times.json from Playwright list output
//
// Playwright's own --shard cuts the alphabetical file list into parts with the
// same number of tests, which left one part with 33 files and 22 minutes and
// another with 12. This cuts the same alphabetical list, still in order, where
// the time each file took in CI (shard-times.json) says the parts are even. A
// file not in shard-times.json yet counts as the median file. Run --update with
// the logs of a green CI run when the parts drift apart (make e2e-times).
import { readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const timesFile = join(here, 'shard-times.json');

// The order Playwright runs them in: plain code-unit order of the file names.
export function specFiles(dir = here) {
  return readdirSync(dir).filter((f) => f.endsWith('.spec.ts')).sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
}

// The smallest "longest part" that cuts files, in order, into at most `parts` runs.
export function split(files, seconds, parts) {
  const fits = (limit) => {
    let used = 1, sum = 0;
    for (const f of files) {
      if (sum + seconds[f] > limit) { used++; sum = 0; }
      sum += seconds[f];
    }
    return used <= parts;
  };
  let lo = Math.max(...files.map((f) => seconds[f])), hi = files.reduce((s, f) => s + seconds[f], 0);
  while (lo < hi) { const mid = Math.floor((lo + hi) / 2); if (fits(mid)) hi = mid; else lo = mid + 1; }
  const out = [[]];
  let sum = 0;
  files.forEach((f, i) => {
    // Start a new part when this file would overflow, or when the files left are
    // exactly enough to give each remaining part one, so no part is empty.
    const left = files.length - i, partsLeft = parts - out.length;
    if (out[out.length - 1].length && (sum + seconds[f] > lo || left <= partsLeft)) { out.push([]); sum = 0; }
    out[out.length - 1].push(f);
    sum += seconds[f];
  });
  while (out.length < parts) out.push([]);
  return out;
}

export function timesFor(files, known) {
  const values = Object.values(known).sort((a, b) => a - b);
  const median = values.length ? values[Math.floor(values.length / 2)] : 30;
  return Object.fromEntries(files.map((f) => [f, known[f] ?? median]));
}

function parseLog(text) {
  const out = {};
  const line = /\[chromium\] › e2e\/(\S+?\.spec\.ts):\d+:\d+ .*\((\d+(?:\.\d+)?)(ms|s|m)\)\s*$/;
  for (const raw of text.split('\n')) {
    const m = line.exec(raw.replace(/\x1b\[[0-9;]*m/g, ''));
    if (!m) continue;
    const v = Number(m[2]) * (m[3] === 'ms' ? 0.001 : m[3] === 'm' ? 60 : 1);
    out[m[1]] = (out[m[1]] ?? 0) + v;
  }
  return out;
}

function main(argv) {
  if (argv[0] === '--update') {
    const seen = parseLog(readFileSync(0, 'utf8'));
    if (Object.keys(seen).length < 10) { console.error(`only ${Object.keys(seen).length} spec files in the input; nothing written`); process.exit(1); }
    const sorted = Object.fromEntries(Object.keys(seen).sort().map((f) => [f, Math.round(seen[f])]));
    writeFileSync(timesFile, JSON.stringify(sorted, null, 1) + '\n');
    console.log(`${Object.keys(sorted).length} files, ${Math.round(Object.values(sorted).reduce((a, b) => a + b, 0) / 60)} minutes in all`);
    return;
  }
  const plan = argv[0] === '--plan';
  const parts = Number(plan ? argv[1] : argv[1]);
  const part = plan ? 0 : Number(argv[0]);
  if (!Number.isInteger(parts) || parts < 1 || (!plan && (!Number.isInteger(part) || part < 1 || part > parts))) {
    console.error('usage: shards.mjs <part> <parts> | --plan <parts> | --update < logs');
    process.exit(2);
  }
  const files = specFiles();
  const seconds = timesFor(files, JSON.parse(readFileSync(timesFile, 'utf8')));
  const chunks = split(files, seconds, parts);
  if (plan) {
    chunks.forEach((c, i) => console.log(`${i + 1}/${parts}  ${(c.reduce((s, f) => s + seconds[f], 0) / 60).toFixed(1)} min  ${c.length} files  ${c[0] ?? ''} .. ${c[c.length - 1] ?? ''}`));
    return;
  }
  console.log(chunks[part - 1].map((f) => `e2e/${f}`).join(' '));
}

if (process.argv[1] === fileURLToPath(import.meta.url)) main(process.argv.slice(2));
