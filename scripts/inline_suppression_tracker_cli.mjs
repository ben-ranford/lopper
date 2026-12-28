import { readFileSync } from 'node:fs';
import tracker from './inline_suppression_tracker.js';

try {
  // The shell opens the source bundle on stdin and the diff on descriptor 3.
  const diff = readFileSync(3, 'utf8');
  await tracker.scanLocalDiffBundle(process.stdin.setEncoding('utf8'), diff, process.stdout);
} catch (err) {
  console.error(err.message);
  process.exitCode = 1;
}
