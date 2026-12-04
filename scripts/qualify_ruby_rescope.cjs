'use strict';

const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { createHash } = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const [repo, candidate, output] = process.argv.slice(2);
const fixturePath = path.join(repo, 'scripts/queue_me_suppressions.test.js');
const fixtureSource = fs.readFileSync(fixturePath, 'utf8');
const testName = "test('Ruby pattern binding across conditions, arguments and scopes'";
const testStart = fixtureSource.indexOf(testName);
assert.ok(testStart >= 0);
const constants = fixtureSource.indexOf('  const metadata = ', testStart);
const fixtureEnd = fixtureSource.indexOf('\n  ];', constants);
assert.ok(constants > testStart && fixtureEnd > constants && fixtureEnd - constants < 16000);
const fixtures = JSON.parse(vm.runInNewContext(
  fixtureSource.slice(constants, fixtureEnd + '\n  ];'.length) + '\nJSON.stringify(fixtures)',
  Object.create(null), { timeout: 200, contextCodeGeneration: { strings: false, wasm: false } },
));
assert.equal(fixtures.length, 35);
const plain = '# ' + 'no' + 'qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends';
const sonar = plain.replace('no' + 'qa', 'NOSO' + 'NAR');
const labelArithmetic = '  amount = bound %q; ';
fixtures.push(
  ...[
    ['alias', ['  alias', '    end original']],
    ['undef', ['  undef', '    end']],
  ].map(([kind, declaration]) => ({
    file: `ruby-continued-${kind}-operand-keeps-pattern-local.rb`, lines: [
      'def original; 3; end', 'def measure', '  q = 3', '  [4] in [bound]',
      ...declaration, labelArithmetic + plain, '  ;', 'end',
    ], found: [7], commentColumns: [[7, labelArithmetic.length]],
  })),
  ...[
    ['ordinary-terminator', ['    begin original', 'end'], 9],
    ['semicolon-terminator', ['    begin original; end'], 8],
  ].map(([kind, declaration, closingComment]) => ({
    file: `ruby-continued-alias-${kind}.rb`, lines: [
      'def original; 3; end', 'def bound(text); text; end', 'def measure', '  [4] in [bound]',
      '  alias', ...declaration, 'text = bound %q;ordinary text;', plain,
    ], found: [closingComment], commentColumns: [[closingComment, 0]],
  })),
  ...[
    ['alias', '    reader `; [4] in [bound]; alias writer `'],
    ['undef', '    `; [4] in [bound]; alias writer `'],
  ].map(([kind, declaration]) => ({
    file: `ruby-pattern-between-continued-${kind}-backtick-names.rb`, lines: [
      'def original; 3; end', 'def measure', '  q = 3', '  ' + kind,
      declaration, labelArithmetic + plain, '  ;', 'end',
    ], found: [6], commentColumns: [[6, labelArithmetic.length]],
  })),
  ...['begin', 'case'].map(name => ({
    file: `ruby-continued-def-${name}-scope.rb`, lines: [
      'def bound(text); text; end', 'def', '  ' + name, '  [4] in [bound]', 'end',
      'text = bound %q;ordinary text;', plain,
    ], found: [7], commentColumns: [[7, 0]],
  })),
  { file: 'ruby-continuing-code-after-def-name.rb', lines: [
    'def', '  begin; q = 3; [4] in [bound]', labelArithmetic + plain, '  ;', 'end',
  ], found: [3], commentColumns: [[3, labelArithmetic.length]] },
  { file: 'ruby-command-regex-before-true-remainder.rb', lines: [
    'def accept(value); value; end', 'q = 3', '[4] in [bound]',
    'accept /ordinary words/', labelArithmetic + plain, ';',
  ], found: [5], commentColumns: [[5, labelArithmetic.length]] },
  { file: 'ruby-operator-adjacent-regex-text-does-not-bind.rb', lines: [
    'def phantom(text); text; end', 'truth = true', 'truth&&/ [4] in [phantom] /',
    'text = phantom %q;ordinary text;', plain,
  ], found: [5], commentColumns: [[5, 0]] },
  { file: 'ruby-continued-endless-scope-ends-before-ordinary-command.rb', lines: [
    'def bound(text); text; end', 'def', '  measure = ([4] in [bound]; q = 3;',
    labelArithmetic + plain, '  ; amount)', 'text = bound %q;ordinary text;', plain,
  ], found: [4, 7], commentColumns: [[4, labelArithmetic.length], [7, 0]] },
  { file: 'ruby-unhandled-percent-declines-later-optional-scope.rb', lines: [
    '[4] in [bound]', 'q = 3', labelArithmetic + plain, ';',
    'message = %x(ordinary words)', '[4] in [after]',
    '  amount = after %q; ' + plain, ';',
  ], found: [3, 7], commentColumns: [[3, labelArithmetic.length], [7, labelArithmetic.length]] },
  { file: 'ruby-unhandled-percent-stops-current-operator-row.rb', lines: [
    '[4] in [bound]', 'q = 3', labelArithmetic + plain, ';',
    '  amount = bound %q; payload = %x(ordinary words); ' + plain, ';',
  ], found: [3, 5], commentColumns: [[3, labelArithmetic.length], [5, '  amount = bound %q; payload = %x(ordinary words); '.length]] },
  { file: 'ruby-unsupported-continued-singleton-endless-actual-comments.rb', lines: [
    'def', '  self.estimate = ([4] in [bound]; q = 3;',
    labelArithmetic + plain, '  ; amount)', plain,
  ], found: [3, 5], commentColumns: [[3, labelArithmetic.length], [5, 0]] },
  { file: 'ruby-unsupported-continued-singleton-block-actual-comments.rb', lines: [
    'def', '  self.estimate', '  q = 3', '  [4] in [bound]',
    labelArithmetic + plain, '  ;', 'end', plain,
  ], found: [5, 8], commentColumns: [[5, labelArithmetic.length], [8, 0]] },
  { file: 'ruby-unclosed-assigned-regex-preserves-real-comments.rb', lines: [
    '[4] in [bound]', 'q = 3', labelArithmetic + plain, ';',
    'message = /ordinary words', 'another row/', '[4] in [after]',
    '  amount = after %q; ' + plain, ';',
  ], found: [3, 8], commentColumns: [[3, labelArithmetic.length], [8, labelArithmetic.length]] },
  { file: 'ruby-end-label-keeps-pattern-local.rb', lines: [
    'def measure', '  q = 3', '  [4] in [bound]', '  options = {end: 3}',
    labelArithmetic + plain, '  ;', 'end',
  ], found: [5], commentColumns: [[5, labelArithmetic.length]] },
  ...['begin', 'case', 'for'].map(label => ({
    file: `ruby-${label}-label-leaves-method-binding-behind.rb`, lines: [
      'def bound(text); text; end', 'def measure', '  [4] in [bound]',
      '  options = {', '    ' + label + ': 3', '  }', 'end',
      'text = bound %q;ordinary text;', plain,
    ], found: [9], commentColumns: [[9, 0]],
  })),
  { file: 'ruby-original-case-remainder.rb', lines: [
    'case [4]', 'in [n]', '  q = 3', '  ratio = n %q; ' + sonar, '  ;', 'end',
  ], found: [4] },
  { file: 'ruby-original-rightward-remainder.rb', lines: [
    '[4] => [n]', 'q = 3', 'ratio = n %q; ' + sonar, ';',
  ], found: [3] },
  { file: 'ruby-mixed-pattern-local-method.rb', lines: [
    'def text(s = nil); s; end', 'def probe', '  case [4]', '  in [text]',
    '    q = 3', '    amount = text %q; ' + plain, '    ;', '  end', 'end',
    'payload = text %q!ordinary opening words', plain, '!;', plain,
  ], found: [6, 13] },
  { file: 'ruby-nested-pattern-does-not-bind-key.rb', lines: [
    'def decoy(s = nil); s; end', 'known = 3',
    'case {decoy: [3, 4]}', 'in {decoy: [^known, bound]}', '  q = 3',
    '  ratio = bound %q; ' + plain, '  ;', 'end',
    'payload = decoy %q!ordinary opening words', plain, '!;', plain,
  ], found: [6, 12] },
  { file: 'ruby-explicit-receiver-matches-binding.rb', lines: [
    'class Example', '  def n(text); text; end', 'end', 'object = Example.new', '[4] => [n]',
    'object. n %q!"!', plain,
    'object&. n %q!"!', plain,
    'object.', '  n %q!"!', plain,
    'object. \\', '  n %q!"!', plain,
  ], found: [7, 9, 12, 15] },
  { file: 'ruby-continued-backtick-method.rb', lines: [
    'class Example', '  def `(command); command; end', 'end', 'object = Example.new',
    'object.', '  `("foo") ' + plain,
    'object.', '  `("bar") ' + plain,
  ], found: [6, 8] },
  { file: 'ruby-comment-punctuation-is-not-receiver.rb', lines: [
    '[4] => [n]', 'q = 3 # ordinary prose.', 'n %q; ' + plain, ';',
  ], found: [3] },
  ...[
    ['ruby-multiline-hash-unquoted-key.rb', 'decoy:'],
    ['ruby-multiline-hash-quoted-key.rb', '"decoy": # explicit value follows'],
  ].map(([file, label]) => ({ file, lines: [
    'def decoy(text = nil); text; end', 'q = 3', 'case {decoy: 4}', `in {${label}`, '  n}', 'end',
    'text = decoy %q!"!', plain, 'ratio = n %q; ' + plain, ';',
  ], found: [8, 9] })),
  { file: 'ruby-multiline-hash-shorthand.rb', lines: [
    'q = 3', 'case {n: 4}', 'in {n:', '  # hash value is omitted', '}',
    '  ratio = n %q; ' + plain, '  ;', 'end',
  ], found: [6] },
  { file: 'ruby-parameterless-brace-block.rb', lines: [
    'def decoy(text = nil); text; end', 'q = 3', '1.times {', '  [4] in [decoy]',
    '  ratio = decoy %q; ' + plain, '  ;', '}', 'text = decoy %q!"!', plain,
  ], found: [5, 9] },
  { file: 'ruby-comment-before-backtick-receiver.rb', lines: [
    'class Example', '  def `(command); command; end', 'end', 'object = Example.new',
    'object. # keep receiver context', '# another comment', '  `("foo") ' + plain,
    'object. # keep receiver context', '  `("bar") ' + plain,
  ], found: [7, 9] },
  { file: 'ruby-comment-before-backtick-declaration.rb', lines: [
    'class Example', '  def # method name follows', '    `(command)', '    command ' + plain, '  end',
    '  def # method name follows', '    `(command)', '    command ' + plain, '  end', 'end',
  ], found: [4, 8] },
  ...[
    ['hexadecimal', '0xdead', 'xdead'],
    ['binary', '0b1010', 'b1010'],
    ['exponent', '1e10', 'e10'],
    ['rational', '2r', 'r'],
    ['imaginary', '3i', 'i'],
  ].map(([kind, number, name]) => ({ file: `ruby-numeric-${kind}.rb`, lines: [
    `def ${name}(text = nil); text; end`, `[4] in [${number}]`, `text = ${name} %q!"!`, plain,
  ], found: [4] })),
  { file: 'ruby-backtick-alias-operands.rb', lines: [
    'class Example', '  alias foo', '    `', '  value = 1 ' + plain,
    '  alias bar', '    `', '  value = 2 ' + plain, 'end',
  ], found: [4, 7] },
  { file: 'ruby-backtick-undef-operands.rb', lines: [
    'class First', '  undef to_s,', '    `', '  value = 1 ' + plain, 'end',
    'class Second', '  undef to_s,', '    `', '  value = 2 ' + plain, 'end',
  ], found: [4, 9] },
  { file: 'ruby-backtick-setter-alias-operands.rb', lines: [
    'class Example', '  alias foo= `', '  value = 1 ' + plain,
    '  alias bar= `', '  value = 2 ' + plain, 'end',
  ], found: [3, 5] },
  { file: 'ruby-continued-command-hash.rb', lines: [
    'def accept(value); value; end', 'def decoy(text = nil); text; end', 'accept \\', '  [4] => [decoy]',
    'text = decoy %q!"!', plain,
  ], found: [6] },
  { file: 'ruby-comment-backslash.rb', lines: [
    'q = 3 # the backslash is comment text \\', '[4] => [n]', 'ratio = n %q; ' + plain, ';',
  ], found: [3] },
  ...[
    ['ruby-implicit-command-hash.rb', 'accept 0,'],
    ['ruby-implicit-command-hash-comment.rb', 'accept 0, # command continues'],
  ].map(([file, opener]) => ({ file, lines: [
    'def accept(*values); values; end', 'def decoy(text = nil); text; end', opener, '  [4] => [decoy]',
    'text = decoy %q!"!', plain,
  ], found: [6] })),
  { file: 'ruby-comment-comma.rb', lines: [
    'q = 3 # the comma is comment text,', '[4] => [n]', 'ratio = n %q; ' + plain, ';',
  ], found: [3] },
  ...[
    ['ruby-operator-command-hash.rb', 'accept [] +'],
    ['ruby-operator-command-hash-comment.rb', 'accept [] + # expression continues'],
  ].map(([file, opener]) => ({ file, lines: [
    'def accept(*values); values; end', 'def decoy(text = nil); text; end', opener, '  [4] => [decoy]',
    'text = decoy %q!"!', plain,
  ], found: [6] })),
  { file: 'ruby-continued-backtick-setter-alias.rb', lines: [
    'class Example', '  alias', '    foo= `', '  value = 1 ' + plain,
    '  alias', '    bar= `', '  value = 2 ' + plain, 'end',
  ], found: [4, 7] },
  { file: 'ruby-ordinary-command-backtick-no-pattern.rb', lines: [
    'run = false', 'if run', '  payload = `ordinary text', '  ' + plain,
    '  literal end`', 'end', plain,
  ], found: [7] },
  ...['private', 'protected', 'public'].map(visibility => ({
    file: `ruby-${visibility}-endless-definition.rb`, lines: [
      'def decoy(text = nil); text; end', `${visibility} def probe = ([4] in [decoy])`, 'text = decoy %q!"!', plain,
    ], found: [4],
  })),
  { file: 'ruby-parenthesized-for-target.rb', lines: [
    'def decoy(text = nil); text; end', 'for(n, x) in [[decoy, 0]]; end', 'text = decoy %q!"!', plain,
  ], found: [4] },
  { file: 'ruby-continued-parenthesized-for-target.rb', lines: [
    'def decoy(text = nil); text; end', 'result = for', '  (n, x) in [[decoy, 0]]', 'end',
    'text = decoy %q!"!', plain, 'q = 3', '[4] in [bound]', 'ratio = bound %q; ' + plain, ';',
  ], found: [6, 9] },
  { file: 'ruby-continued-command-trivia.rb', lines: [
    'def accept(*values); values; end', 'def decoy(text = nil); text; end', 'accept 0,', '  # the command continues',
    '  [4] => [decoy]', 'text = decoy %q!"!', plain,
  ], found: [7] },
  { file: 'ruby-continued-operator-trivia.rb', lines: [
    'def accept(*values); values; end', 'def decoy(text = nil); text; end', 'accept [] +', '', '  # the expression continues',
    '', '  # the continuation is still pending', '  [4] => [decoy]', 'text = decoy %q!"!', plain,
  ], found: [10] },
  { file: 'ruby-true-match-after-continuation.rb', lines: [
    'def accept(*values); values; end', 'accept 0,', '  # the command continues', '  1',
    '[4] => [n]', 'q = 3', 'ratio = n %q; ' + plain, ';',
  ], found: [7] },
  { file: 'ruby-semicolon-ends-continuation.rb', lines: [
    'def accept(*values); values; end', 'accept 0,', '', '  # the command continues',
    '  1; [4] => [n]', 'q = 3', 'ratio = n %q; ' + plain, ';',
  ], found: [7] },
  { file: 'ruby-unary-command-hash.rb', lines: [
    'def accept(*values); values; end', 'def decoy(text = nil); text; end', 'accept !', '  [4] => [decoy]',
    'text = decoy %q!"!', plain,
  ], found: [6] },
  { file: 'ruby-bang-method-before-match.rb', lines: [
    'def predicate!; true; end', 'predicate!', '[4] => [n]', 'q = 3', 'ratio = n %q; ' + plain, ';',
  ], found: [5] },
  { file: 'ruby-for-as-command-argument.rb', lines: [
    'def decoy(text = nil); text; end', 'def probe', '  puts for', '    (n, x) in [[decoy, 0]]',
    '    text = decoy %q!"!', '    ' + plain, '  end', 'end',
  ], found: [6] },
  { file: 'ruby-for-member-before-match.rb', lines: [
    'def Object.for; 4; end', 'Object . for', '[4] in [n]', 'q = 3', 'ratio = n %q; ' + plain, ';',
  ], found: [5] },
  { file: 'ruby-endless-method-statement-separator.rb', lines: [
    'def decoy(text = nil); text; end', 'def probe = ([4] in [decoy]); text = decoy %q!"!', plain,
  ], found: [3] },
  { file: 'ruby-endless-method-nested-separator.rb', lines: [
    'def decoy(text = nil); text; end', 'def probe(q = 3) = (([4] in [decoy]); ratio = decoy %q; ' + plain,
    '  ; ratio); text = decoy %q!"!', plain,
  ], found: [2, 4] },
  { file: 'ruby-true-match-after-endless-method.rb', lines: [
    'def decoy(text = nil); text; end', 'def probe = ([4] in [decoy]); [4] => [n]',
    'q = 3', 'ratio = n %q; ' + plain, ';',
  ], found: [4] },
  { file: 'ruby-match-on-line-after-endless-method.rb', lines: [
    'def decoy(text = nil); text; end', 'def probe = ([4] in [decoy])',
    '[4] => [n]; q = 3; ratio = n %q; ' + plain, ';',
  ], found: [3] },
  { file: 'ruby-regex-command-argument.rb', lines: [
    'def decoy(text = nil); text; end', 'puts /[4] in [decoy];/', 'text = decoy %q!"!', plain,
  ], found: [4] },
  { file: 'ruby-division-before-real-pattern.rb', lines: [
    'q = 3; value = 8; ratio = value / 2; [4] => [n]', 'ratio = n %q; ' + plain, ';',
  ], found: [2] },
  { file: 'ruby-endless-with-nested-control.rb', lines: [
    'def decoy(text = nil); text; end', 'def probe = (', '  begin', '    [4] in [decoy]', '  end', ')',
    'text = decoy %q!"!', plain,
  ], found: [8] },
  { file: 'ruby-endless-binding-survives-inner-end.rb', lines: [
    'def decoy(text = nil); text; end', 'def probe(q = 3) = (', '  begin', '    [4] in [decoy]', '  end',
    '  ratio = decoy %q; ' + plain, '  ; ratio)', 'text = decoy %q!"!', plain,
  ], found: [6, 9] },
  { file: 'ruby-command-quoted-percent-no-pattern.rb', lines: [
    'def payload(text); text; end', "text = payload %q!'", plain, '!;', plain,
  ], found: [5] },
  { file: 'ruby-backtick-method-names-are-code.rb', lines: [
    'class Example', '  def `(command)', '    command ' + plain, '  end', 'end',
  ], found: [3] },
  { file: 'ruby-hash-rockets-are-associations.rb', lines: [
    'def decoy(text = nil); text; end', 'value = {', '  [4] => [decoy],',
    '  :message => (decoy %q!', plain, '  !)', '}', plain,
  ], found: [8] },
  { file: 'ruby-named-rest-and-alias-remainder.rb', lines: [
    'def decoy(text = nil); text; end', 'known = 3', 'q = 3',
    'case {decoy: [3, 4, 5], named: 6, extra: 7}',
    'in {decoy: [^known, bound, *middle], "named":, **rest} => whole',
    '  x = bound %q; ' + plain, '  x = middle %q; ' + plain,
    '  x = named %q; ' + plain, '  x = rest %q; ' + plain,
    '  x = whole %q; ' + plain, '  ;', 'end',
    'text = decoy %q!ordinary opening words', plain,
    'ordinary closing words', '!; ' + plain,
  ], found: [6, 7, 8, 9, 10, 16] },
);

const controls = [
    ['backtick-command-argument', ['def decoy(text = nil); text; end', 'puts `[4] in [decoy];`', 'text = decoy %q!"!', plain], [4]],
    ['real-pattern-after-backtick', [
      'q = 3; puts `literal`; [4] in [n]', 'ratio = n %q; ' + plain, ';',
    ], [2]],
    ['endless-with-multiline-parameters', [
      'def decoy(text = nil); text; end', 'def probe(', ') = ([4] in [decoy])', 'text = decoy %q!"!', plain,
    ], [5]],
    ['endless-binding-after-multiline-parameters', [
      'def decoy(text = nil); text; end', 'def probe(', '  q = (3)', ') = ([4] in [decoy];',
      '  ratio = decoy %q; ' + plain, '  ; ratio)', 'text = decoy %q!"!', plain,
    ], [5, 8]],
    ['ordinary-method-with-multiline-parameters', [
      'def decoy(text = nil); text; end', 'def probe(', '  q = (3)', ')', '  [4] in [decoy]',
      '  ratio = decoy %q; ' + plain, '  ;', 'end', 'text = decoy %q!"!', plain,
    ], [6, 10]],
    ['division-crosses-method-end', [
      'def decoy(text = nil); text; end', 'def probe; [4] in [decoy]; value = 8; x = value /2; end; y = 8 /2',
      'text = decoy %q!"!', plain,
    ], [4]],
    ['proven-regex-keeps-bindings', [
      'q = 3; [4] in [n]; value = /; end;/; ratio = n %q; ' + plain, ';',
    ], [1]],
    ['endless-delimiter-character', [
      'def decoy(text = nil); text; end', 'def probe = ([4] in [decoy]; puts ?{)', 'text = decoy %q!"!', plain,
    ], [4]],
    ['endless-remainder-after-character', [
      'def decoy(text = nil); text; end', 'def probe = ([4] in [decoy]; puts ?{; q = 3;',
      '  ratio = decoy %q; ' + plain, '  ; ratio)', 'text = decoy %q!"!', plain,
    ], [3, 6]],
    ['endless-operator-with-multiline-parameters', [
      'def decoy(text = nil); text; end', 'def +(', '  other', ') = ([4] in [decoy])', 'text = decoy %q!"!', plain,
    ], [6]],
    ['endless-operator-remainder', [
      'def decoy(text = nil); text; end', 'def +(', '  other', ') = ([4] in [decoy]; q = 3;',
      '  ratio = decoy %q; ' + plain, '  ; ratio)', 'text = decoy %q!"!', plain,
    ], [5, 8]],
    ...[
      ['control', '\\C-{'], ['meta', '\\M-{'], ['short-control', '\\c{'], ['nested-control', '\\M-\\C-{'],
    ].map(([kind, character]) => [`endless-character-${kind}`, [
      'def decoy(text = nil); text; end', `def probe = ([4] in [decoy]; puts ?${character})`, 'text = decoy %q!"!', plain,
    ], [4]]),
    ['endless-remainder-after-control-character', [
      'def decoy(text = nil); text; end', 'def probe = ([4] in [decoy]; puts ?\\C-{; q = 3;',
      '  ratio = decoy %q; ' + plain, '  ; ratio)', 'text = decoy %q!"!', plain,
    ], [3, 6]],
    ...[['backtick', '`'], ['regex', '/']].map(([kind, delimiter]) => [`multiline-command-${kind}`, [
      'def decoy(text = nil); text; end', `puts ${delimiter}literal`, '[4] in [decoy];', delimiter, 'text = decoy %q!"!', plain,
    ], [6]]),
    ['local-before-uncertain-command', [
      'def decoy(text = nil); text; end', 'q = 3; [4] in [n]; ratio = n %q; ' + plain,
      'puts `literal', '[4] in [decoy];', '`', 'text = decoy %q!"!', plain,
    ], [2, 7]],
    ['local-division-keeps-pattern-evidence', [
      'q = 3; [4] => [n]', 'n /2', 'ratio = n %q; ' + plain, ';',
    ], [3]],
    ...[
      ['begin-question', 'begin?'], ['case-question', 'case?'], ['for-question', 'for?'], ['begin-bang', 'begin!'],
    ].map(([kind, name]) => [`control-prefix-method-${kind}`, [
      'def decoy(text = nil); text; end', `def ${name}; true; end`, 'def probe', '  [4] in [decoy]', `  ${name}`, 'end',
      'text = decoy %q!"!', plain,
    ], [8]]),
    ['backtick-parenthesized-command-argument', [
      'def decoy(text = nil); text; end', 'puts(`[4] in [decoy];`)', 'text = decoy %q!"!', plain,
    ], [4]],
    ['real-pattern-after-parenthesized-backtick', [
      'q = 3; puts(`literal`); [4] in [n]', 'ratio = n %q; ' + plain, ';',
    ], [2]],
    ['backtick-adjacent-to-binary-operator', [
      'def decoy(text = nil); text; end', 'puts "" +`[4] in [decoy];`', 'text = decoy %q!"!', plain,
    ], [4]],
    ['real-pattern-between-backtick-method-calls', [
      'class Example', '  def `(command); command; end', 'end', 'object = Example.new', 'q = 3',
      'object.`("one"); [4] in [n]; object.`("two")', 'ratio = n %q; ' + plain, ';',
    ], [7]],
    ['same-line-backtick-alias-operands', [
      'def decoy(text = nil); text; end', 'def probe; [4] in [decoy]; alias foo `; end; alias bar `', 'text = decoy %q!"!', plain,
    ], [4]],
    ['real-pattern-between-backtick-alias-operands', [
      'q = 3', 'alias foo `; [4] in [n]; alias bar `', 'ratio = n %q; ' + plain, ';',
    ], [3]],
];
controls.push(
  ['narrow-local-statement-end', ['q = 3', '[4] => [n]', 'result = n %q; ' + plain, ';'], [3]],
  ['narrow-command-semicolon-string', ['def label(text); text; end', '[4] => [n]', 'text = label %q;ordinary text;', plain], [4]],
  ['narrow-explicit-receiver-semicolon-string', ['class Fixture', '  def label(text); text; end', 'end',
    '[4] => [label]', 'text = Fixture.new.label %q;ordinary text;', plain], [6]],
  ['narrow-ordinary-method-operand', ['def q!; 3; end', '[4] => [n]', 'result = n %q! # ordinary remainder', plain], [4]],
  ['narrow-parenthesized-operand', ['q = 3', '[4] => [n]', 'result = (n %q)', plain], [4]],
  ['narrow-newline-terminator', ['q = 3', '[4] => [n]', 'result = n %q', plain], [4]],
);
controls.push(
  ['narrow-chained-addition', ['q = 3', '[4] => [n]', 'result = n %q+2 ' + plain, 'total = result + 1', 'raise unless total == 4'], [3]],
  ['narrow-grouped-product', ['q = 3', '[4] => [n]', 'result = ((n %q) * ' + plain, '  2)', 'raise unless result == 2'], [3]],
  ['narrow-argument-commas', ['q = 3', '[4] => [n]', 'values = [n %q, # arithmetic remainder', '  2, 3] ' + plain, 'raise unless values == [1, 2, 3]'], [4]],
  ['narrow-method-operand-with-product', ['def q!; 3; end', 'def ready!; true; end', '[4] => [n]', 'result = n %q! * 2 ' + plain,
    'raise unless result == 2 && ready!'], [4]],
  ['narrow-grouped-method-chain', ['q = 3', '[4] => [n]', 'result = ((n %q).to_s + ' + plain, '  String(2))', 'raise unless result == "12"'], [3]],
);
controls.push(
  ['continued-endless-definition', [
    'def decoy(text = nil); text; end', 'def', '  probe = ([4] in [decoy])', 'text = decoy %q!"!', plain,
  ], [5]],
  ['remainder-inside-continued-endless-definition', [
    'def decoy(text = nil); text; end', 'def', '  probe = ([4] in [decoy]; q = 3;',
    '    ratio = decoy %q; ' + plain, '    ; ratio)', 'text = decoy %q!"!', plain,
  ], [4, 7]],
);
controls.push(
  ...['begin', 'case', 'for'].map((label) => [`control-prefix-hash-label-${label}`, [
    'def decoy(s); s; end', 'def probe', '  [4] in [decoy]', '  value = {', `    ${label}: 3`, '  }', 'end',
    'text = decoy %q;";', plain,
  ], [9]]),
  ['real-pattern-after-control-prefix-hash-label', [
    'def decoy(s); s; end', 'def probe', '  value = {', '    begin: 3', '  }', '  q = 3; [4] in [n]',
    '  ratio = n %q; ' + plain, '  ;', 'end', 'text = decoy %q;";', plain,
  ], [7, 11]],
);
for (const [name, lines, found] of controls) fixtures.push({ file: `ruby-${name}.rb`, lines, found });

const reconciliationMarker = '# ' + 'no' + 'qa rationale=verify scanner evidence; owner=@fixture; remove-when=fixture ends';
fixtures.push({
  file: 'ruby-reconciled-crlf.rb',
  ending: '\r\n',
  lines: [
    'def decoy(text); text; end', 'def probe', '  [4] in [decoy]', '  q = 3',
    '  ratio = decoy %q; ' + reconciliationMarker, '  ;', '  value = {', '    begin: 3', '  }', 'end',
    'payload = decoy %q!ordinary opening words', reconciliationMarker, 'ordinary closing words', '!;',
    'text = decoy %q;";', 'check = "rationale=wrong; owner=@decoy; remove-when=wrong";\t' + reconciliationMarker,
  ],
  found: [5, 16],
});

const quoteMarker = '# ' + 'no' + 'qa rationale=verify evidence; owner=@fixture; remove-when=fixture ends';
const inertQuoteMarker = '# ' + 'no' + 'qa rationale=wrong; owner=@decoy; remove-when=wrong';
for (const [kind, quote] of [['single', "'"], ['double', '"']]) {
  fixtures.push({
    file: `ruby-reconciled-${kind}-quote.rb`,
    lines: [
      'q = 3; [4] => [n]', 'ratio = n %q; ' + quoteMarker,
      `label = ${quote}a;b ${inertQuoteMarker}${quote}; ${quoteMarker}`,
      `text = ${quote}a;b`, inertQuoteMarker, `c${quote}`, quoteMarker,
    ],
    found: [2, 3, 7],
  });
}
fixtures.push({
  file: 'ruby-reconciled-interpolation.rb',
  lines: [
    'q = 3; [4] => [n]', 'ratio = n %q; ' + quoteMarker,
    'description = "a;b #{', '  value = 1 ' + quoteMarker, '  value', '}"', quoteMarker,
  ],
  found: [2, 4, 7],
});

for (const [kind, quote] of [['single', "'"], ['double', '"']]) {
  fixtures.push({
    file: `ruby-reconciled-${kind}-column.rb`,
    lines: [
      'q = 3; [4] => [n]',
      `ratio = n %q; label = ${quote}a;b ${inertQuoteMarker}${quote}; ${quoteMarker}`,
      quoteMarker,
    ],
    found: [2, 3],
  });
}

fixtures.push({
  file: 'ruby-command-percent-after-division.rb',
  lines: [
    'def accept(text); text; end', 'amount = 8 / 2', 'payload = accept %q!ordinary opening words',
    plain, 'ordinary closing words', '!; ' + plain,
  ],
  found: [6],
});

const { testables: tracker } = require(path.join(repo, 'scripts/inline_suppression_tracker.js'));
const { testables: queue } = require(path.join(repo, 'scripts/queue_me_suppressions.js'));
const markers = ['# ' + 'no' + 'qa ', '# ' + 'NOSO' + 'NAR '];
const sourceByFile = new Map(fixtures.map(({ file, lines, ending = '\n' }) => {
  assert.match(file, /^ruby-[a-z-]+\.rb$/);
  const source = lines.join(ending) + ending;
  assert.ok(Buffer.byteLength(source) < 4096, file);
  return [file, source];
}));
assert.equal(sourceByFile.size, fixtures.length);

function run(bin, args, options = {}) {
  return execFileSync(bin, args, { cwd: repo, encoding: 'utf8', timeout: 10000, maxBuffer: 65536, ...options });
}

function nativeRuby(source) {
  const syntax = run('ruby', ['-c'], { input: source }).trim();
  assert.equal(syntax, 'Syntax OK');
  const tokens = JSON.parse(run('ruby', ['-rripper', '-rprism', '-rjson', '-e', [
    'source = STDIN.read',
    'ripper = Ripper.lex(source).filter_map { |position, event, text, _| [position.first, text, position.last] if event == :on_comment }',
    'parsed = Prism.parse(source)',
    'abort parsed.errors.map(&:message).join("\\n") unless parsed.success?',
    'prism = parsed.comments.map { |comment| [comment.location.start_line, comment.location.slice, comment.location.start_column] }',
    'puts JSON.generate({ ripper: ripper, prism: prism })',
  ].join('\n')], { input: source }));
  return Object.fromEntries(Object.entries(tokens).map(([parser, comments]) => [parser, {
    comments: comments.map(([line]) => line),
    commentColumns: comments.map(([line, , column]) => [line, column]),
    suppressions: comments.filter(([, text]) => markers.some(marker => text.startsWith(marker))).map(([line]) => line),
  }]));
}

async function trackerPositions(file, lines, source) {
  const records = new Map();
  const patch = [`@@ -0,0 +1,${lines.length} @@`, ...lines.map(line => '+' + line)].join('\n');
  const data = { type: 'file', encoding: 'base64', content: Buffer.from(source).toString('base64') };
  const github = { rest: { repos: { getContent: async () => ({ data }) } } };
  await tracker.scanPatch(records, { github, file, patch, context: { repo: { owner: 'octo', repo: 'lopper' } }, headSHA: candidate });
  return [...records.values()].map(({ line, owner }) => ({ line, owner }));
}

function stagedPositions() {
  run('git', ['init', '-q']);
  for (const [file, source] of sourceByFile) fs.writeFileSync(path.join(repo, file), source);
  run('git', ['add', '--', ...sourceByFile.keys()]);
  const stagedPath = path.join(repo, 'staged.json');
  const env = { ...process.env, GH_BIN: '/bin/false', SUPPRESSION_TRACKING_MODE: 'detect', SUPPRESSION_TRACKING_OUTPUT: stagedPath };
  run('bash', ['scripts/check-inline-suppressions.sh'], { env });
  return JSON.parse(fs.readFileSync(stagedPath, 'utf8')).suppressions;
}

// Record the inferred scan's published data at marker offsets for the optional
// baseline preservation experiment. This probe never changes scanner output.
function rowsCoveredAsData(source, file) {
  const spans = [];
  tracker.scanLexicalSourceComments(source, file, () => {}, (start, end) => spans.push([start, end]));
  let offset = 0;
  return source.split(String.fromCharCode(10)).flatMap((row, index) => {
    const at = Math.max(...markers.map(marker => row.indexOf(marker)));
    const covered = at >= 0 && spans.some(([start, end]) => start <= offset + at && offset + at < end);
    offset += row.length + 1;
    return covered ? [index + 1] : [];
  });
}

async function qualify() {
  const report = { candidate, ruby: run('ruby', ['--version']).trim(), node: process.version, fixtures: [] };
  let staged;
  try {
    staged = stagedPositions();
  } catch (error) {
    report.stagedError = error.message;
  }
  for (const { file, lines, found, commentColumns } of fixtures) {
    const source = sourceByFile.get(file);
    const checks = { file, sourceSHA256: createHash('sha256').update(source).digest('hex'), expected: found };
    if (commentColumns !== undefined) checks.expectedCommentColumns = commentColumns;
    report.fixtures.push(checks);
    try {
      checks.native = nativeRuby(source);
      checks.rowsCoveredAsData = rowsCoveredAsData(source, file);
      if ([
        'ruby-pattern-bindings.rb',
        'ruby-operator-adjacent-regex-text-does-not-bind.rb',
        'ruby-continued-endless-scope-ends-before-ordinary-command.rb',
        'ruby-remainder-inside-continued-endless-definition.rb',
        'ruby-unhandled-percent-declines-later-optional-scope.rb',
        'ruby-unhandled-percent-stops-current-operator-row.rb',
        'ruby-unsupported-continued-singleton-endless-actual-comments.rb',
        'ruby-unsupported-continued-singleton-block-actual-comments.rb',
        'ruby-unclosed-assigned-regex-preserves-real-comments.rb',
      ].includes(file)) {
        const observer = { index: -1 };
        const comments = [];
        const admitted = [];
        tracker.scanLexicalSourceComments(source, file, ({ line, column }) => {
          comments.push({ line, column });
          if (observer.operatorLine === line) admitted.push({ line, column });
        }, undefined, observer);
        checks.directObserver = {
          firstOperator: observer.index, finalOperatorLine: observer.operatorLine ?? null, admitted, comments,
        };
      }
      if (file === 'ruby-command-regex-before-true-remainder.rb') {
        const observer = { index: -1 };
        tracker.scanLexicalSourceComments(source, file, () => {}, undefined, observer);
        checks.expectedOperatorOffset = source.indexOf('%q;');
        checks.observedOperatorOffset = observer.index;
      }
      checks.fullFile = tracker.scanFullFileMarkers(source, file);
      checks.trackerRecords = await trackerPositions(file, lines, source);
      checks.tracker = checks.trackerRecords.map(({ line }) => line);
      checks.queue = queue.scanFile({ path: file, body: Buffer.from(source), mode: '100644' })
        .map(({ line }) => line).sort((a, b) => a - b);
      checks.staged = staged?.filter(entry => entry.file === file).map(({ line }) => line);
      for (const [method, actual] of Object.entries({
        ripper: checks.native.ripper.suppressions, prism: checks.native.prism.suppressions,
        tracker: checks.tracker, fullFile: checks.fullFile, queue: checks.queue, staged: checks.staged,
      })) assert.deepEqual(actual, found, `${file} / ${method}`);
      if (/^ruby-reconciled-(?:single|double)-(?:quote|column)\.rb$/.test(file)) {
        assert.deepEqual(checks.trackerRecords.map(({ owner }) => owner), found.map(() => '@fixture'));
      }
      checks.pass = true;
    } catch (error) {
      checks.error = error.message;
      checks.pass = false;
    }
  }
  report.passed = report.fixtures.filter(check => check.pass).length;
  const json = JSON.stringify(report, null, 2) + '\n';
  fs.writeFileSync(output, json);
  process.stdout.write(json);
  if (report.passed !== fixtures.length) process.exitCode = 1;
}

qualify().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
