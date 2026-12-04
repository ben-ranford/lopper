'use strict';

const { writeFileSync } = require('node:fs');
const { join } = require('node:path');

const [repo, output] = process.argv.slice(2);
const { scanLexicalSourceComments } = require(join(repo, 'scripts/inline_suppression_tracker.js')).testables;
const literal = ['%q!plain text', 'second row', '!'].join('\n');
const command = `text = identity ${literal};`;
const cases = {
  ordinaryCommand: command,
  unclassifiedCommandPercent: `command = %x(plain words)\n${command}`,
  unclassifiedBarePercent: `identity %(plain words)\n${command}`,
  spacedModulo: `quotient = 8 % 3\n${command}`,
  compactModulo: `quotient = 8%3\n${command}`,
  confirmedAfterRawPercent: `command = %x(plain words)\ntext = ${literal};`,
  knownPatternRemainder: `[4] in [bound]\nq = 3\namount = bound %q; # ordinary arithmetic\n;\n${command}`,
};
const proof = {};
for (const [name, source] of Object.entries(cases)) {
  const data = [];
  const observer = { index: -1 };
  scanLexicalSourceComments(source, 'fixture.rb', () => {}, (start, end) => data.push(source.slice(start, end)), observer);
  proof[name] = { supplementalSpan: data.includes(literal), operatorOffset: observer.index };
}
writeFileSync(output, JSON.stringify(proof, null, 2) + '\n');
