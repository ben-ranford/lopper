'use strict';

const assert = require('node:assert/strict');
const test = require('node:test');

const trackInlineSuppressions = require('./inline_suppression_tracker.js');
const { testables } = trackInlineSuppressions;

function scanCommentLocations(content, file) {
  const comments = [];
  testables.scanLexicalSourceComments(content, file, ({ index, end, line }) => {
    comments.push([line, content.slice(index, end)]);
  });
  return comments;
}

test('keeps regexp operands after prefix updates on new JavaScript lines', () => {
  const lines = [
    'let count = 4;',
    'count',
    '++/["q]/.lastIndex; // prefix increment',
    'count /* a note',
    '*/ --/["q]/.lastIndex; // prefix decrement',
    'const ratio = count++ / 2; // postfix division',
  ];
  for (const ending of ['\n', '\r\n']) {
    const carriageReturn = ending === '\r\n' ? '\r' : '';
    assert.deepEqual(scanCommentLocations(lines.join(ending), 'updates.cjs'), [
      [3, '// prefix increment' + carriageReturn], [4, ['/* a note', '*/'].join(ending)],
      [5, '// prefix decrement' + carriageReturn], [6, '// postfix division'],
    ]);
  }
});

test('recognizes JavaScript regexp statements after block-bodied arrows', () => {
  const lines = [
    'const callback = () => {}',
    '/["q]/.test("q"); // after a top-level arrow',
    '(() => {',
    '  const nested = () => {}',
    '  /["q]/.test("q"); // after a nested arrow',
    '})();',
    'const ratio = (() => {})',
    '/ 2; // division after a parenthesized arrow',
  ];
  for (const ending of ['\n', '\r\n']) {
    const carriageReturn = ending === '\r\n' ? '\r' : '';
    assert.deepEqual(scanCommentLocations(lines.join(ending), 'arrows.cjs'), [
      [2, '// after a top-level arrow' + carriageReturn], [5, '// after a nested arrow' + carriageReturn],
      [8, '// division after a parenthesized arrow'],
    ]);
  }
});

test('classifies ambiguous JavaScript files by CommonJS syntax', () => {
  const fixtures = [
    ['script.js', [
      '#!/usr/bin/env node',
      'globalThis.await = 4;',
      'if (true) { const ratio = await / 2; // script division',
      'if (ratio !== 2) throw new Error("wrong ratio"); }',
      'async function inspect() { return await /[// data]/.test("d"); }',
    ], [[3, '// script division']]],
    ['module.js', [
      'const matched = await /[// data]/.test("d");',
      'const ratio = 4 / 2; // module division',
      'export { matched, ratio };',
    ], [[2, '// module division']]],
    ['module.mjs', [
      'const matched = await /[// data]/.test("d");',
      'const ratio = 4 / 2; // explicit module division',
    ], [[2, '// explicit module division']]],
  ];
  for (const [file, lines, expected] of fixtures) {
    const content = lines.join('\n');
    assert.deepEqual(scanCommentLocations(content, file), expected, file);
  }
});

test('retains callable grammar on private and generic methods', () => {
  const javascript = [
    'class PrivateMethods {',
    `  async #check() { return await /['"]/.test('x'); // private async method`, '  }',
    `  *#generate() { yield /['"]/.test('x'); // private generator method`, '  }',
    `  static async *#both() { yield await /['"]/.test('x'); // private async generator`, '  }',
    '}',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(javascript, 'private.cjs'), [
    [2, '// private async method'], [4, '// private generator method'], [6, '// private async generator'],
  ]);

  const typescript = [
    'class GenericMethods {',
    '  async check<T extends { async<U>(value: U): U }, R = Array<T>,>(value: T): Promise<boolean> {',
    `    return await /['"]/.test(value.async('x')); // generic async method`, '  }',
    `  async *#both<T,>() { yield await /['"]/.test('x'); // generic private method`, '  }',
    '}',
    'const object = {',
    `  *produce<T,>() { yield /['"]/.test('x'); // generic object generator`, '  },',
    '};',
  ].join('\n');
  for (const file of ['methods.ts', 'methods.tsx']) {
    assert.deepEqual(scanCommentLocations(typescript, file), [
      [3, '// generic async method'], [5, '// generic private method'], [9, '// generic object generator'],
    ], file);
  }
});

test('uses ordinary default-parameter grammar for synchronous static methods', () => {
  const source = [
    'const await = 4;',
    'async function outer() {',
    '  class Example {',
    '    static evaluate(value = await / 2 // static default',
    '    ) { return value; }',
    '    static #inspect(value = await / 2 // private static default',
    '    ) { return value; }',
    '    static [0](value = await / 2 // computed static default',
    '    ) { return value; }',
    '  }',
    '}',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'static.cjs'), [
    [4, '// static default'], [6, '// private static default'], [8, '// computed static default'],
  ]);
});

test('uses ordinary default-parameter grammar for synchronous setters', () => {
  const source = [
    'const await = 4;',
    'async function outer() {',
    '  const example = {',
    '    set value(argument = await / 2 // object default',
    '    ) {}',
    '  };',
    '  class Example {',
    '    static set [0](argument = await / 2 // static setter default',
    '    ) {}',
    '    set #value(argument = await / 2 // private setter default',
    '    ) {}',
    '  }',
    '  return example;',
    '}',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'setters.cjs'), [
    [4, '// object default'], [8, '// static setter default'], [10, '// private setter default'],
  ]);
});

test('recognizes TypeScript method prefixes from the enclosing class position', () => {
  const source = [
    'const await = 4;',
    'async function outer() {',
    '  class Parent { protected run(value = 0) { return value; } }',
    '  class Example extends Parent {',
    '    readonly field = twice(await / 2 // field call',
    '    );',
    `    @dec.mark<boolean>(await /['"]/.test('plain') // decorator argument`,
    '    )',
    '    public override run(value = await / 2 // public override default',
    '    ) { return value; }',
    '    private static hidden(value = await / 2 // private static default',
    '    ) { return value; }',
    `    [choose(await /['"]/.test('plain') // computed name call`,
    '    )](value = await / 2 // computed method default',
    '    ) { return value; }',
    '  }',
    '}',
  ].join('\n');
  for (const file of ['positions.ts', 'positions.tsx']) {
    assert.deepEqual(scanCommentLocations(source, file), [
      [5, '// field call'], [7, '// decorator argument'], [9, '// public override default'],
      [11, '// private static default'], [13, '// computed name call'], [14, '// computed method default'],
    ], file);
  }
});

test('retains callable grammar through optional TypeScript method headers', () => {
  const source = [
    'class OptionalMethods {',
    `  async inspect?() { return await /['"]/.test('sample'); // optional method`, '  }',
    `  async *produce? <T>(value: T): AsyncGenerator<boolean> { yield await /["']/.test(String(value)); // optional generic`, '  }',
    `  async 2?() { return await /['"]/.test('sample'); // optional numeric method`, '  }',
    `  async ['computed'] ? () { return await /["']/.test('sample'); // optional computed method`, '  }',
    '  optionalValue?: number;',
    '  static value = 1 > 0 ? (8 / 2) : 6; // field conditional',
    '}',
  ].join('\n');
  for (const file of ['optional.ts', 'optional.tsx']) {
    assert.deepEqual(scanCommentLocations(source, file), [
      [2, '// optional method'], [4, '// optional generic'], [6, '// optional numeric method'],
      [8, '// optional computed method'], [11, '// field conditional'],
    ], file);
  }
});

test('keeps control-keyword method names separate from statement headers', () => {
  for (const name of ['if', 'while', 'for', 'switch', 'catch', 'with']) {
    const source = [
      'const await = 8;', 'async function create() {', '  return { ' + name + '() {',
      '    return await / 2 // division comment', '    ;', '  } };', '}',
    ].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'methods.cjs'), [[4, '// division comment']], name);
  }
  const staticBlock = ['class Sample { static {', '  if (true) {}',
    `  /['"]/.test('plain'); // regexp comment`, '} }'].join('\n');
  assert.deepEqual(scanCommentLocations(staticBlock, 'methods.cjs'), [[3, '// regexp comment']]);
});

test('retains callable grammar on escaped JavaScript method names', () => {
  const source = [
    'const await = 8;',
    String.raw`class \u{004d}ethods {`,
    String.raw`  async \u{006f}pen() { return await /['"]/.test('plain'); // escaped prefix`, '  }',
    String.raw`  async clos\u0065() { return await /["']/.test('plain'); // escaped suffix`, '  }',
    String.raw`  async *#\u{10400}\u006d() { yield await /['"]/.test('plain'); // escaped private name`, '  }',
    String.raw`  \u0061sync() { return await / 2; // ordinary method`, '  }',
    '}',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'escaped.cjs'), [
    [3, '// escaped prefix'], [5, '// escaped suffix'], [7, '// escaped private name'], [9, '// ordinary method'],
  ]);
});

test('uses outer TypeScript var bindings before their declarations', () => {
  const scripts = [
    ['await = 8;', 'const ratio = await / 2 // division comment', ';', 'var await: number;'],
    ['yield = 8;', 'const ratio = yield / 2 // division comment', ';', 'var yield: number;'],
    ['const ratio = await / 2 // division comment', ';', 'var await: number;'],
    ['await = 8;', 'const ratio = await / 2 // division comment', ';', 'if (false) { var await: number; }'],
  ];
  for (const file of ['script.ts', 'script.tsx']) {
    for (const lines of scripts) {
      const line = lines.findIndex((source) => source.includes('// division comment')) + 1;
      assert.deepEqual(scanCommentLocations(lines.join('\n'), file), [[line, '// division comment']], lines);
    }
    const module = [
      'const hint = "var await";',
      `const result = await /['"]/.test('plain'); // operator comment`,
      'export {};',
    ].join('\n');
    assert.deepEqual(scanCommentLocations(module, file), [[2, '// operator comment']]);
  }
});

test('decodes escaped TypeScript contextual bindings without changing token grammar', () => {
  const bindings = [
    [String.raw`const \u0061wait: number = 8;`, 'await'],
    [String.raw`let first = true, \u{79}ield = 8;`, 'yield'],
    [String.raw`const { value: \u0061wait } = { value: 8 };`, 'await'],
    [String.raw`const [\u{0061}wait] = [8];`, 'await'],
  ];
  for (const [binding, reference] of bindings) {
    const source = [binding, `const ratio = ${reference} / 2 // division comment`, ';'].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'binding.ts'), [[2, '// division comment']], binding);
  }

  const names = [
    'const options = { await: 8 };',
    String.raw`const ratio = options.\u0061wait / 2; // property comment`,
    `async function sample() { return await /['"]/.test('plain'); /* operand comment */ }`,
    'const text = "// data";',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(names, 'names.ts'), [
    [2, '// property comment'], [3, '/* operand comment */'],
  ]);
});

test('recognizes JavaScript regexp statements after escaped identifiers', () => {
  const source = [
    String.raw`var \u0078`,
    `/['"]/.test('plain'); // after bare declaration`,
    String.raw`let mixed\u0061, \u{0062}`,
    `/['"]/.test('plain'); // after declarator list`,
    String.raw`\u006cabel: for (;;) {`,
    String.raw`  break \u006cabel`,
    `  /['"]/.test('plain'); // after labelled break`,
    '}',
    String.raw`var \u0063ount = 8`,
    '  / 2; // division continuation',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'boundaries.cjs'), [
    [2, '// after bare declaration'], [4, '// after declarator list'],
    [7, '// after labelled break'], [10, '// division continuation'],
  ]);
});

test('recognizes JavaScript regexp statements after bare trailing declarators', () => {
  const source = [
    'let first = 1, second',
    `/['"]/.test('plain'); // after mixed declaration`,
    String.raw`var \u0066irstVar = [1, 2].reduce((a, b) => a + b, 0), \u0073econdVar`,
    `/['"]/.test('plain'); // after nested initializer`,
    'let value = 8, ratio = 8',
    '  / 2; // initialized division continuation',
    'for (let start = 1, stop; start < 0; start++) {}',
    `/['"]/.test('plain'); // after for statement`,
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'declarators.cjs'), [
    [2, '// after mixed declaration'], [4, '// after nested initializer'],
    [6, '// initialized division continuation'], [8, '// after for statement'],
  ]);
});

test('starts a TypeScript regexp statement after an uninitialized typed binding', () => {
  const declarations = [
    'let value: number',
    'let first = 1, value: number',
    'let value: Array<Readonly<{ count: number }>>',
    'let value: number | string',
    'let value: { count: number }',
  ];
  for (const declaration of declarations) {
    const source = [declaration, `/['"]/.test('plain'); // regexp statement`].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'binding.ts'), [[2, '// regexp statement']], declaration);
  }
  const initialized = ['let value: number = 8', '/ 2; // division continuation'].join('\n');
  assert.deepEqual(scanCommentLocations(initialized, 'binding.ts'), [[2, '// division continuation']]);
});

test('retains grammar across numeric method names and Ruby logical operands', () => {
  const javascript = [
    'class NumericMethods {',
    `  async 0xA() { return await /['"]/.test('plain'); // async property`, '  }',
    `  *1_000() { yield /['"]/.test('plain'); // generator property`, '  }',
    `  async *.5() { yield await /['"]/.test('plain'); // async generator property`, '  }',
    '}',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(javascript, 'numeric.cjs'), [
    [2, '// async property'], [4, '// generator property'], [6, '// async generator property'],
  ]);

  const ruby = [
    'def ready!; true; end',
    'def parity(count)',
    '  true && if true; 3; end',
    '  false || unless false; 3; end',
    '  true and if true; 3; end',
    '  ready! if count > 0',
    '  q = 2; count %q; # method arithmetic',
    'end',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(ruby, 'logical.rb'), [[7, '# method arithmetic']]);
});

test('retains async grammar through TypeScript generic headers', () => {
  const source = [
    `const direct = async <T,>() => await /['"]/.test('x'); // generic async body`,
    'const choose = async <T extends { input: string }, U = Array<T>,>(value: T): Promise<boolean> => {',
    `  return await /['"]/.test(value.input); // generic and annotated body`,
    '};',
    'const await = 4;',
    'const plain = <T,>(value: T) => { const ratio = await / 2; return { value, ratio }; }; // ordinary arrow',
  ].join('\n');
  for (const file of ['generic.ts', 'generic.tsx']) {
    assert.deepEqual(scanCommentLocations(source, file), [
      [1, '// generic async body'], [3, '// generic and annotated body'], [6, '// ordinary arrow'],
    ], file);
  }
});

test('preserves Ruby bindings around inline block and modifier conditionals', () => {
  const source = [
    'def ratio(n)',
    '  if true then if true; 1; end; end',
    '  q = 2; n %q; # after nested block',
    '  if false then 1 else unless true; 2; end; end',
    '  n %q; # after else block',
    '  if true then 1 if n > 0; end',
    '  n %q; # after modifier',
    'end',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'conditional.rb'), [
    [3, '# after nested block'], [5, '# after else block'], [7, '# after modifier'],
  ]);
});

test('keeps ordinary Ruby assignments in their block and recognizes begin statement starts', () => {
  const source = [
    'def render(value) = value',
    '[1].each { render = 4 }',
    `render %q!quote " is text!; # outside the block`,
    'def calculate(n)',
    '  begin if true; 1; end; end',
    '  begin unless false; 1; end; end',
    '  1.times { n += 4 }',
    '  q = 3; n %q; # after nested conditionals',
    'end',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'blocks.rb'), [
    [3, '# outside the block'], [8, '# after nested conditionals'],
  ]);
});

test('tracks Ruby assignment bindings through escaped physical lines', () => {
  const source = [
    'number \\',
    '  \\',
    '  = 8; q = 3; number %q; # continued assignment',
  ].join('\r\n');
  assert.deepEqual(scanCommentLocations(source, 'assignment.rb'), [[3, '# continued assignment']]);
});

test('tracks Ruby parallel assignment targets across a continued separator', () => {
  const slash = String.fromCodePoint(92);
  const lines = ['left, right ' + slash, '  = 8, 5; q = 3; left %q; # ordinary remainder'];
  for (const ending of ['\n', '\r\n']) {
    assert.deepEqual(scanCommentLocations(lines.join(ending), 'parallel.rb'), [[2, '# ordinary remainder']]);
  }
});

test('keeps Ruby loop do tokens with continued conditions', () => {
  const bodies = [
    ['  while false &&', '    true do', '  end'],
    ['  while false or', '    true do', '    break', '  end'],
    ['  while (', '    false', '  ) do', '  end'],
    ['  while check!', '    consume do', '      1', '    end', '  end'],
  ];
  for (const body of bodies) {
    const source = [
      'count = 8', 'def sample', ...body, 'end',
      'q = 3; count %q; # enclosing variable',
    ].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'continued-loop.rb'), [
      [body.length + 4, '# enclosing variable'],
    ], body.join('\n'));
  }
});

test('keeps Ruby BEGIN and END locals in the enclosing scope', () => {
  const source = [
    'BEGIN { total = 8 }',
    'END { eventual = 8 }',
    'q = 3; total %q; # after BEGIN',
    'if false; eventual %q; # after END',
    'end',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'lifecycle.rb'), [
    [3, '# after BEGIN'], [4, '# after END'],
  ]);
});

test('collects Ruby rescue bindings after exception expressions', () => {
  const headers = [
    'rescue *errors => caught',
    'rescue (ArithmeticError) => caught',
    'rescue error_class(:primary => ArithmeticError) => caught',
    'rescue ArgumentError,\n       (ArithmeticError) => caught',
    'rescue (ArithmeticError) =>\n       caught',
  ];
  for (const header of headers) {
    const source = [
      'begin', '  raise ArithmeticError', header, '  caught %q; # caught remainder', 'end',
    ].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'rescue.rb'), [
      [header.split('\n').length + 3, '# caught remainder'],
    ], header);
  }
  const noBinding = [
    'begin; raise',
    'rescue (StandardError) then',
    '  [8, 3] => [count, q]',
    '  count %q; # pattern remainder',
    'end',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(noBinding, 'rescue.rb'), [[4, '# pattern remainder']]);
});

test('keeps Ruby conditional operands and postfix modifiers in their proper scopes', () => {
  const expressions = [
    '7 + if true; 2; end',
    '7 ^ unless false; 2; end',
    '(2.. if true; 5; end)',
    'true ? if true; 2; end : 0',
    'false ? :if :if true; 2; end',
    'false ? 0 :+ if true; 2; end',
    '7 + if true; 2; end unless false',
    'Object.new.+ if false',
    ':+ if true',
    '%q;item; if true',
    '4.zero? if true',
  ];
  for (const expression of expressions) {
    const source = [
      'def read(value) = value',
      'def check(read)', '  ' + expression, '  q = 3; read %q; # method remainder', 'end',
      'read %q{', '  # literal text', '} # outside the method',
    ].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'operands.rb'), [
      [4, '# method remainder'], [8, '# outside the method'],
    ], expression);
  }
});

test('reads Ruby alias operands as names without closing keyword scopes', () => {
  const declarations = [
    'alias end puts',
    'alias logger end',
    'alias + end',
    'alias end :puts',
    'alias end\n    puts',
    'alias %s{logger} end',
    'alias $alias_global $PROGRAM_NAME',
  ];
  for (const declaration of declarations) {
    const source = [
      'alias :end :puts', 'def check(n)', '  ' + declaration,
      '  q = 3; n %q; # method remainder', 'end',
    ].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'alias.rb'), [
      [3 + declaration.split('\n').length, '# method remainder'],
    ], declaration);
  }
  const dynamic = [
    'alias :end :puts',
    'def check(n)',
    '  alias :"#{',
    '    :logger # alias name',
    '  }" end',
    '  q = 3; n %q; # method remainder',
    'end',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(dynamic, 'alias.rb'), [
    [4, '# alias name'], [6, '# method remainder'],
  ]);
});

test('reads Ruby undef lists as method names without changing the enclosing scope', () => {
  const declarations = [
    'undef end',
    'undef end, begin',
    'undef end, # remaining names\n    begin',
    'undef +, end',
    'undef :"end", begin',
    'undef %s{end}, begin',
  ];
  for (const declaration of declarations) {
    const source = [
      'def check(n)', '  ' + declaration,
      '  q = 3; n %q; # method remainder', 'end',
      'value = 2 # outside the method',
    ].join('\n');
    const remainderLine = 2 + declaration.split('\n').length;
    const expected = [[remainderLine, '# method remainder'], [remainderLine + 2, '# outside the method']];
    if (declaration.includes('#')) expected.unshift([2, '# remaining names']);
    assert.deepEqual(scanCommentLocations(source, 'undef.rb'), expected, declaration);
  }
});

test('collects Ruby parallel assignments at branch statement starts', () => {
  const branches = [
    'if true then left, right = 8, 3; end',
    'if false then 0 else left, right = 8, 3; end',
    'case 1; when 1 then left, right = 8, 3; end',
    'case [1]; in [1] then left, right = 8, 3; end',
    'begin; raise ArgumentError; rescue ArgumentError then left, right = 8, 3; end',
    'if true then (left, right), rest = [8, 3], 1; end',
  ];
  for (const branch of branches) {
    const source = ['def check', '  ' + branch, '  q = 3; left %q; # branch remainder', 'end'].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'branch.rb'), [[3, '# branch remainder']], branch);
  }
});

test('keeps local bindings when Ruby parallel targets include indexes and attributes', () => {
  const source = [
    'def receiver(value = nil) = value || [0]',
    'n, receiver[%q{key}][0] = 8, 3',
    'q = 3; n %q; # local before indexed target',
    'target[0], count, spare = 3, 8, 1',
    'count %q; # local after indexed target',
    '(item, target.value), rest = [8, 3], 1',
    'item %q; # grouped local beside attribute',
    'receiver %q{',
    '  # receiver still takes a string argument',
    '} # receiver command ends',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'mixed.rb'), [
    [3, '# local before indexed target'], [5, '# local after indexed target'],
    [7, '# grouped local beside attribute'], [10, '# receiver command ends'],
  ]);
});

test('keeps local bindings beside Ruby for targets with indexed or attribute receivers', () => {
  const source = [
    'def count(value) = value',
    '1.times do',
    '  outputs = [0]',
    '  target = Struct.new(:value).new(0)',
    '  for count, outputs[0] in [[8, 3]] do; end',
    '  for amount, target.value in [[8, 3]]; end',
    '  q = 3; count %q; # block local after indexed loop',
    '  amount %q; # block local after attribute loop',
    'end',
    `count %q!a quote " is text!; # outside the block`,
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'loops.rb'), [
    [7, '# block local after indexed loop'], [8, '# block local after attribute loop'], [10, '# outside the block'],
  ]);
});

test('collects Ruby grouped assignments inside calls without binding ordinary arguments', () => {
  const source = [
    'def consume(*) = nil',
    'def token(value = nil) = value || 3',
    '(first, second = 8, 3)',
    'consume((count, spare = 8, 3))',
    'q = 3; first %q; # standalone grouping',
    'count %q; # explicit grouping inside a call',
    'consume(token, extra = 8, 3)',
    `token %q!a quote " is text!; # ordinary arguments`,
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'grouped.rb'), [
    [5, '# standalone grouping'], [6, '# explicit grouping inside a call'], [8, '# ordinary arguments'],
  ]);
});

test('tracks async TypeScript arrows through return annotations', () => {
  const text = [
    `const direct = async (): Promise<boolean> => await /['"]/.test('x'); // annotated expression`,
    'const nested = async (): Promise<(value: string) => boolean> => {',
    `  const match = await /['"]/.test('x'); // annotated block`,
    '  return value => match || value === "chosen";',
    '};',
    'const await = 8;',
    'const choose = (check: boolean, async: (n: number) => (v: number) => number): ((v: number) => number) =>',
    '  check ? async(await) : value => await / 2 + value / 2; // ordinary conditional branch',
  ].join('\n');
  for (const file of ['annotations.ts', 'annotations.tsx']) {
    assert.deepEqual(scanCommentLocations(text, file), [
      [1, '// annotated expression'], [3, '// annotated block'], [8, '// ordinary conditional branch'],
    ], file);
  }
});

test('tracks nested Ruby assignment targets without consuming comments or leaking locals', () => {
  const text = [
    '(a, b), c = [4, 3], 2; q = 2; a %q; # first nested target',
    '(left, # assignment comment',
    ' (_, right), *), rest = [4, [3, 2], 1], 8',
    'q = 2; right %q; # nested local after assignment',
    'def number(value); value; end',
    '1.times { (number, b), c = [4, 3], 2; number %q; # block local',
    '}; number %q{# string outside the block} # after outer call',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(text, 'assignments.rb'), [
    [1, '# first nested target'], [2, '# assignment comment'], [4, '# nested local after assignment'],
    [6, '# block local'], [7, '# after outer call'],
  ]);
});

test('keeps class field grammar separate from surrounding async grammar', () => {
  const text = [
    'const await = 4;',
    'async function build() {',
    '  class Panel {',
    '    width = await / 2; // field division',
    '    static size = { value: await / 2 // object in a field',
    '    }',
    '    #height = await / 2; // private field division',
    '    [await /[// computed]/.test("c") ? "small" : "large"] = await / 2; // computed field division',
    '    check = async () => ({ valid: await /[// async]/.test("a") });',
    '  }',
    '  return await /[// surrounding]/.test("s");',
    '}',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(text, 'fields.cjs'), [
    [4, '// field division'], [5, '// object in a field'],
    [7, '// private field division'], [8, '// computed field division'],
  ]);
});

test('recognizes Ruby bare parameters with lexical defaults', () => {
  const text = [
    'def ratio n, q = n / 2, pattern: /[,]#/.source # signature comment',
    '  n %q; # arithmetic in the method body',
    'end',
    'def continued n,',
    '    q: # required keyword at end of header',
    '  n %q; # continued parameter list remains local',
    'end',
    'def deferred n, q = 2, text = <<~TEXT',
    '  #{(n %q; # default interpolation',
    '  )}',
    'TEXT',
    '  n %q; # arithmetic after the default',
    'end',
    'def n(value); value; end',
    'n %q{# outside the method} # ordinary command argument',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(text, 'bare-parameters.rb'), [
    [1, '# signature comment'], [2, '# arithmetic in the method body'],
    [5, '# required keyword at end of header'], [6, '# continued parameter list remains local'],
    [9, '# default interpolation'], [12, '# arithmetic after the default'], [15, '# ordinary command argument'],
  ]);
});

test('preserves Ruby for bindings across continued separators', () => {
  const continuation = String.fromCodePoint(92);
  const lines = ['for n' + continuation, continuation,
    'in [8]; end; q = 3; result = n %q; # remainder comment'];
  for (const newline of ['\n', '\r\n']) {
    assert.deepEqual(scanCommentLocations(lines.join(newline), 'loop.rb'), [[3, '# remainder comment']]);
  }
});

test('keeps Ruby scope bindings after receiver names on a later line', () => {
  for (const qualifier of ['.', '&.', '::']) {
    const source = [
      'def end; self; end', 'def remainder(n)', '  self' + qualifier + ' # receiver comment',
      '    end', '  q = 3; n %q; # remainder comment', 'end',
    ].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'receiver.rb'), [
      [3, '# receiver comment'], [5, '# remainder comment'],
    ], qualifier);
  }
});

test('terminates a Ruby heredoc with an empty quoted label at the blank line', () => {
  for (const delimiter of ["''", '""', '``']) {
    const lines = ['value = <<' + delimiter, '%q;', '', '# after the heredoc'];
    for (const ending of ['\n', '\r\n']) {
      assert.deepEqual(scanCommentLocations(lines.join(ending), 'text.rb'), [[4, '# after the heredoc']], delimiter);
    }
  }
  assert.deepEqual(scanCommentLocations("value = []\nvalue <<''; # ordinary shift", 'text.rb'), [
    [2, '# ordinary shift'],
  ]);
});

test('reads Ruby singleton method names after continued receiver separators', () => {
  for (const receiver of ['self.', 'self::', '(Counter).']) {
    const source = [
      'class Counter; end', 'def ' + receiver + ' # receiver comment', '  ratio(n)',
      '  q = 3; n %q; # remainder comment', 'end',
    ].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'method.rb'), [
      [2, '# receiver comment'], [4, '# remainder comment'],
    ], receiver);
  }
});

test('reads Ruby method names after a continued def header', () => {
  const continuation = String.fromCodePoint(92);
  for (const method of ['ratio(n)', 'Counter.ratio(n)', '(Counter).ratio(n)']) {
    const source = [
      'class Counter; end', 'def ' + continuation, method,
      '  q = 3; result = n %q; # ordinary remainder comment',
      '  result', 'end',
    ].join('\n');
    assert.deepEqual(scanCommentLocations(source, 'method.rb'), [[4, '# ordinary remainder comment']], method);
  }
});

test('keeps Ruby declarations scoped to their headers and bodies', () => {
  const source = [
    'n = 4; q = 2',
    'class Parent < (n %q; # superclass expression',
    '  Object)',
    '  def self.n(value); value; end',
    '  n %q{# isolated class string}',
    '  def identity(x) = x',
    'end',
    'def calculate(value, scale) = (',
    '  [value].map { |v| v %scale; # nested endless body',
    '  }',
    ')',
    'n %q; # restored lexical bindings',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(source, 'declaration-scopes.rb'), [
    [2, '# superclass expression'], [9, '# nested endless body'], [12, '# restored lexical bindings'],
  ]);
});

test('uses enclosing bindings until a Ruby singleton class receiver is complete', () => {
  const text = [
    "n = '%s'; q = 'hello'",
    'class << String',
    '  .new(n %q) # receiver comment',
    '  def self.n(value); value; end',
    '  n %q{# class body string}',
    'end',
    'class << <<~NAME # heredoc declaration',
    '  #{(n %q; # heredoc receiver interpolation',
    '  )}',
    'NAME',
    '  def self.n(value); value; end',
    '  n %q{# second class body string}',
    'end',
    'n %q; # outer binding restored',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(text, 'singleton-class.rb'), [
    [3, '# receiver comment'], [7, '# heredoc declaration'],
    [8, '# heredoc receiver interpolation'], [14, '# outer binding restored'],
  ]);
});

test('tracks parameters after Ruby singleton method receivers', () => {
  const text = [
    'obj = Object.new',
    'def obj.value(n)',
    '  q = 2; n %q; # singleton parameter',
    'end',
    'def obj::other((n, q))',
    '  n %q; # destructured parameter',
    'end',
    'def ([")", obj].last).[](n)',
    '  q = 2; n %q; # operator parameter',
    'end',
    'def n(value); value; end',
    'n %q{# outside the method} # following comment',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(text, 'singleton.rb'), [
    [3, '# singleton parameter'], [6, '# destructured parameter'],
    [9, '# operator parameter'], [12, '# following comment'],
  ]);
});

test('inherits lexical context in JSX child and attribute expressions', () => {
  const fixtures = [
    ['bound-child.jsx', [
      'function Child(await) {',
      '  return <><span>{await / 2 /* half the value */}</span></>;',
      '}',
    ], ['/* half the value */']],
    ['bound-attribute.tsx', [
      'function Gauge(await) {',
      '  return <section><meter value={await / 4 /* quarter scale */} /></section>;',
      '}',
    ], ['/* quarter scale */']],
    ['arrow-attribute.tsx', [
      'function panel(await) {',
      '  return () => <aside size={<meter value={await / 3 /* one third */} />} />;',
      '}',
    ], ['/* one third */']],
    ['async-child.tsx', [
      'function panel(await) {',
      '  return async () => <><span>{await /[/*]/.test("*") /* checked punctuation */}</span></>;',
      '}',
    ], ['/* checked punctuation */']],
    ['generator-attribute.jsx', [
      'function* Panel() {',
      '  return <span value={yield /[/*]/.test("*") /* yielded result */} />;',
      '}',
    ], ['/* yielded result */']],
    ['plain.js', [
      'function divide(yield) { return yield / 2 /* ordinary division */; }',
    ], ['/* ordinary division */']],
  ];
  for (const [file, lines, expected] of fixtures) {
    const source = lines.join('\n');
    const comments = [];
    testables.scanLexicalSourceComments(source, file, ({ index, end }) => {
      comments.push(source.slice(index, end));
    });
    assert.deepEqual(comments, expected, file);
  }
});

test('keeps Ruby regexp captures local to the completed match and its scope', () => {
  const fixtures = [
    ['slash and percent matches', [
      'q = 3',
      `/(?<left>4)/ =~ '4'; left %q; # slash capture`,
      `%r{(?'right'4)}i =~`,
      "  '4' # trailing note.",
      'right %q; # percent capture',
    ], [[2, '# slash capture'], [4, '# trailing note.'], [5, '# percent capture']]],
    ['unassigned until the operand ends', [
      'q = 3',
      `/(?<number>4)/ =~ '4' +`,
      '  (number %q; # string argument',
      ';); number %q; # local after match',
    ], [[4, '# local after match']]],
    ['block scope', [
      'q = 3',
      `1.times { /(?<n>4)/ =~ '4'; n %q; # block local`,
      '}',
      'n %q; # outside is data',
      '; # after string',
    ], [[2, '# block local'], [5, '# after string']]],
    ['other regexp receivers and interpolation', [
      `'4' =~ /(?<right>4)/; right %q{# string}`,
      `(/(?<grouped>4)/) =~ '4'; grouped %q{# string}`,
      `/(?<dynamic>4)#{1}/ =~ '41'; dynamic %q{# string}`,
      `@suffix = '1'; /(?<variable>4)#@suffix/ =~ '41'; variable %q{# string}`,
      `'x' + /(?<compound>4)/ =~ '4'; compound %q{# string}`,
      '# actual comment',
    ], [[6, '# actual comment']]],
    ['ignored regexp text', [
      `/[](?<bracket>4)]/ =~ '4'; bracket %q{# string}`,
      `/a # (?<extended>4)`,
      `/x =~ 'a'; extended %q{# string}`,
      `/(?x:a # (?<scoped>4)`,
      `)/ =~ 'a'; scoped %q{# string}`,
      `/(?-x:(?<literal>4)#)/x =~ '4#'; q = 3; literal %q; # local in group`,
    ], [[6, '# local in group']]],
  ];
  for (const [name, lines, expected] of fixtures) {
    const text = lines.join('\n');
    assert.deepEqual(scanCommentLocations(text, 'captures.rb'), expected, name);
  }
});

test('scopes Ruby arrow lambda parameters to their body', () => {
  const fixtures = [
    ['brace-and-do', [
      'f = ->(samples, factor) {',
      '  samples /factor # brace arithmetic',
      '}',
      'g = ->(samples, factor) do',
      '  samples /factor # do arithmetic',
      'end',
      'raise unless f.call(9, 4) == 2 && g.call(9, 4) == 2',
    ], [[2, '# brace arithmetic'], [5, '# do arithmetic']]],
    ['bare-and-default', [
      'f = -> samples, factor = 4 {',
      '  samples /factor # bare arithmetic',
      '}',
      'g = ->(samples = 9,',
      '       factor = 4, meta: {value: [1, 2]}, label: %q(large)) do',
      '  samples /factor # default arithmetic',
      'end',
      'raise unless f.call(9) == 2 && g.call == 2',
    ], [[2, '# bare arithmetic'], [6, '# default arithmetic']]],
    ['destructured-and-nested', [
      'f = ->((samples, nested), factor = ->(value) { value }) {',
      '  result = ->(other) {',
      '    samples /other # captured arithmetic',
      '  }',
      '  nested /factor.call(4) # destructured arithmetic',
      '  result.call(factor.call(4))',
      '}',
      'raise unless f.call([9, 13]) == 2',
    ], [[3, '# captured arithmetic'], [5, '# destructured arithmetic']]],
    ['scope-restored', [
      'def echo(value); value; end',
      'limit = 4',
      'f = ->(echo) {',
      '  echo /limit # local arithmetic',
      '  extra = 1',
      '  echo /limit',
      '}',
      'raise unless f.call(9) == 2',
      'label = echo %q!label',
      '# part of the label',
      '!',
      'raise unless label.include?(\'part of the label\')',
      '# ordinary source note',
    ], [[4, '# local arithmetic'], [13, '# ordinary source note']]],
    ['method-and-block-controls', [
      'def measure(samples, factor)',
      '  samples %factor # ordinary method',
      'end',
      'result = [9].map { |samples| samples %4 }',
      'raise unless result.first == 1 && measure(9, 4) == 1',
      '# following source note',
    ], [[2, '# ordinary method'], [6, '# following source note']]],
    ['anonymous-rest-and-regex-default', [
      'f = -> samples:, factor: 4, ** {',
      '  samples /factor # anonymous rest arithmetic',
      '}',
      'g = -> samples = 9, factor = 4, sample = /x/ {',
      '  samples /factor # regexp default arithmetic',
      '}',
      'raise unless f.call(samples: 9) == 2 && g.call == 2',
    ], [[2, '# anonymous rest arithmetic'], [5, '# regexp default arithmetic']]],
  ];
  for (const [name, lines, expected] of fixtures) {
    const source = lines.join('\n') + '\n';
    assert.deepEqual(scanCommentLocations(source, name + '.rb'), expected, name);
  }
});

test('tracks destructured JavaScript bindings and multiline Ruby method parameters', () => {
  const fixtures = [
    ['continued-declarators.cjs', [
      'function calculate() {',
      '  const count = 4, {await} = {await: 16};',
      '  const ratio = await /count; // second declarator',
      '  return ratio;',
      '}',
      'if (calculate() !== 4) throw new Error(\'bad result\');',
    ], [[3, '// second declarator']]],
    ['continued-across-lines.cjs', [
      'function calculate() {',
      '  const sizes = [3]',
      '    .map(n => n + 1),',
      '    [yield] = [16];',
      '  const ratio = yield /sizes[0]; // declaration continues across lines',
      '  return ratio;',
      '}',
      'if (calculate() !== 4) throw new Error(\'bad result\');',
    ], [[5, '// declaration continues across lines']]],
    ['asi-separate-assignment.cjs', [
      'function calculate() {',
      '  globalThis.yield = 0;',
      '  const previous = 6',
      '  Number(previous), [yield] = [previous + 1];',
      '  return yield; // assignment stays outside the declaration',
      '}',
      'if (calculate() !== 7) throw new Error(\'bad result\');',
    ], [[5, '// assignment stays outside the declaration']]],
    ['asi-prefix-increment.cjs', [
      'function calculate() {',
      '  let count = 0;',
      '  globalThis.yield = 0;',
      '  const initial = 4',
      '  ++count, [yield] = [initial];',
      '  return count + yield; // separate prefix increment',
      '}',
      'if (calculate() !== 5) throw new Error(\'bad result\');',
    ], [[6, '// separate prefix increment']]],
    ['object-shorthand.cjs', [
      'function read() {',
      '  const {await} = {await: 8};',
      '  const half = await /2; // half the value',
      '  return half;',
      '}',
      'if (read() !== 4) throw new Error(\'bad result\');',
    ], [[3, '// half the value']]],
    ['nested-aliased-object.cjs', [
      'function read() {',
      '  const {[\'amount\']: [yield = 12], spare: other} = {amount: [], spare: 2};',
      '  const value = yield /other; // nested binding',
      '  return value;',
      '}',
      'if (read() !== 6) throw new Error(\'bad result\');',
    ], [[3, '// nested binding']]],
    ['array-and-escaping-var.cjs', [
      'function read() {',
      '  { var [, await] = [0, 12]; }',
      '  const half = await /3; // function-wide binding',
      '  return half;',
      '}',
      'if (read() !== 4) throw new Error(\'bad result\');',
    ], [[3, '// function-wide binding']]],
    ['rest-binding.cjs', [
      'function read() {',
      '  const {discard, ...await} = {discard: true, valueOf() { return 12; }};',
      '  const ratio = await /3; // rest binding',
      '  return ratio;',
      '}',
      'if (read() !== 4) throw new Error(\'bad result\');',
    ], [[3, '// rest binding']]],
    ['block-let.cjs', [
      'function read() {',
      '  let total;',
      '  {',
      '    let {count: await} = {count: 16};',
      '    total = await /4; // block-local alias',
      '  }',
      '  return total;',
      '}',
      'if (read() !== 4) throw new Error(\'bad result\');',
    ], [[5, '// block-local alias']]],
    ['property-key.mjs', [
      'const {await: amount} = {await: 12};',
      'const found = await /[/*]/.test(\'*\'); // actual comment',
      'if (amount !== 12 || !found) throw new Error(\'bad result\');',
    ], [[2, '// actual comment']]],
    ['ruby-multiline.rb', [
      'def calculate(',
      '  samples, factor',
      ')',
      '  samples /factor # method arithmetic',
      'end',
      'raise unless calculate(12, 3) == 4',
    ], [[4, '# method arithmetic']]],
    ['ruby-multiline-defaults.rb', [
      'def calculate(',
      '  (samples, scale), # destructured input',
      '  factor: 3, label: %q(plain), **other',
      ')',
      '  samples /factor # default arithmetic',
      'end',
      'raise unless calculate([12, 2]) == 4',
    ], [[2, '# destructured input'], [5, '# default arithmetic']]],
    ['ruby-keyword-rest-scope.rb', [
      'def label(value); value; end',
      'def calculate(',
      '  count,',
      '  label: 4, **rest',
      ')',
      '  count /label # method-local keyword',
      'end',
      'raise unless calculate(12) == 3',
      'text = label %q!label',
      '# part of the label',
      '!',
      'raise unless text.include?(\'part of the label\')',
      '# ordinary source note',
    ], [[6, '# method-local keyword'], [13, '# ordinary source note']]],
  ];
  for (const [file, lines, expected] of fixtures) {
    const source = lines.join('\n') + '\n';
    assert.deepEqual(scanCommentLocations(source, file), expected, file);
  }
});

test('applies the nested callable grammar to parameter defaults and typed return bodies', () => {
  const fixtures = [
    ['nested-parameters.cjs', [
      'const await = 4;',
      'async function outer() {',
      '  function divide(value = await / 2 // ordinary function default',
      '  ) { return value; }',
      '  const object = { ["halve"](value = await / 2 // ordinary method default',
      '  ) { return value; } };',
      '  const valid = Boolean(await /[// pattern text]/.test("p")); // enclosing await',
      '  return [divide(), object.halve(), valid];',
      '}',
    ], [[3, '// ordinary function default'], [5, '// ordinary method default'], [7, '// enclosing await']]],
    ['nested-generator.cjs', [
      'const yield = 8;',
      'function* outer() {',
      '  function divide(value = yield / 2 // ordinary function default',
      '  ) { return value; }',
      '  yield /[// pattern text]/.test("p"); // enclosing yield',
      '  return divide();',
      '}',
    ], [[3, '// ordinary function default'], [5, '// enclosing yield']]],
    ['annotated-returns.ts', [
      'function ratio(await: number): Readonly<{ value: number }> {',
      '  const value = await / 2; // ordinary annotated function',
      '  return { value };',
      '}',
      'class Value { divide(await: number): number {',
      '  return await / 2; // ordinary annotated method',
      '} }',
      'async function valid(): Promise<boolean> {',
      '  return await /[// pattern text]/.test("p"); // async annotated function',
      '}',
    ], [[2, '// ordinary annotated function'], [6, '// ordinary annotated method'], [9, '// async annotated function']]],
  ];
  for (const [file, lines, expected] of fixtures) {
    const source = lines.join('\n') + '\n';
    assert.deepEqual(scanCommentLocations(source, file), expected, file);
  }
});

test('retains named function and implicit Ruby block bindings', () => {
  const fixtures = [
    ['hoisted-function.cjs', [
      'function ratio() {',
      '  const first = await / 2; // declared later',
      '  { var await = 8; }',
      '  return first;',
      '}',
      'if (!Number.isNaN(ratio())) throw new Error("expected an uninitialized binding");',
    ], [[2, '// declared later']]],
    ['hoisted-method.cjs', [
      'const object = { ratio() {',
      '  const scale = () => yield / 2; // captured before declaration',
      '  const first = yield / 4; // local before declaration',
      '  var yield = 8;',
      '  return [first, scale()];',
      '} };',
      'const [first, second] = object.ratio();',
      'if (!Number.isNaN(first) || second !== 4) throw new Error("unexpected ratios");',
    ], [[2, '// captured before declaration'], [3, '// local before declaration']]],
    ['named-function-expression.cjs', [
      'const scale = function await() {',
      '  await.valueOf = () => 12;',
      '  const result = await /3; // self binding',
      '  return result;',
      '};',
      'if (scale() !== 4 || typeof await !== \'undefined\') throw new Error(\'bad result\');',
    ], [[3, '// self binding']]],
    ['named-generator-expression.cjs', [
      'const scale = function* /* generator */ await() {',
      '  await.valueOf = () => 12;',
      '  const result = await /3; // ordinary self binding in a generator',
      '  yield result;',
      '};',
      'if (scale().next().value !== 4) throw new Error(\'bad result\');',
    ], [[1, '/* generator */'], [3, '// ordinary self binding in a generator']]],
    ['named-async-expression.cjs', [
      'const scale = async function yield() {',
      '  yield.valueOf = () => 12;',
      '  const result = yield /3; // ordinary self binding in an async function',
      '  return await Promise.resolve(result);',
      '};',
      'scale().then(result => { if (result !== 4) throw new Error(\'bad result\'); });',
    ], [[3, '// ordinary self binding in an async function']]],
    ['nested-numbered-brace.rb', [
      'result = [12].map {',
      '  factor = 3',
      '  if factor > 0',
      '    _1 /factor # numbered parameter within a conditional',
      '  end',
      '}',
      'raise unless result == [4]',
    ], [[4, '# numbered parameter within a conditional']]],
    ['second-numbered-do.rb', [
      'result = [[7, 12]].map do',
      '  factor = 3',
      '  _2 /factor # second numbered parameter',
      'end',
      'raise unless result == [4]',
    ], [[3, '# second numbered parameter']]],
    ['numbered-lambda.rb', [
      'scale = -> {',
      '  factor = 3',
      '  _1 /factor # lambda argument',
      '}',
      'raise unless scale.call(12) == 4',
    ], [[3, '# lambda argument']]],
    ['numbered-hash-key.rb', [
      'result = [12].map { |value|',
      '  record = {_1: value}',
      '  record[:_1] # the number is a hash key',
      '}',
      'raise unless result == [12]',
    ], [[3, '# the number is a hash key']]],
    ['explicit-block-method-control.rb', [
      'receiver = Object.new',
      'receiver.define_singleton_method(:_1) { |text| text }',
      'result = [12].map { |value|',
      '  text = receiver._1 %q!sample',
      '# part of the string',
      '!',
      '  value /3 # explicit binding',
      '}',
      'raise unless result == [4]',
    ], [[7, '# explicit binding']]],
  ];
  for (const [file, lines, expected] of fixtures) {
    const source = lines.join('\n') + '\n';
    assert.deepEqual(scanCommentLocations(source, file), expected, file);
  }
});

function trackedLine(marker = 'nolint:staticcheck') {
  return `\t_ = 1 //${marker} // rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard`;
}

function patchFor(line) {
  return `@@ -0,0 +1,5 @@\n+package main\n+\n+func main() {\n+${line}\n+}\n`;
}

function reconstructFileFromPatch(patch) {
  if (typeof patch !== 'string') {
    return '';
  }
  const lines = [];
  for (const rawLine of (patch.endsWith('\n') ? patch.slice(0, -1) : patch).split('\n')) {
    if (rawLine.startsWith('@@ ') || rawLine.startsWith('\\')) {
      continue;
    }
    if (rawLine.startsWith('+') || rawLine.startsWith(' ')) {
      lines.push(rawLine.slice(1));
    }
  }
  return lines.join('\n');
}

function patchStats(patch) {
  const stats = { additions: 0, deletions: 0 };
  for (const rawLine of patch.split('\n')) {
    if (rawLine.startsWith('+++') || rawLine.startsWith('---')) {
      continue;
    }
    if (rawLine.startsWith('+')) {
      stats.additions += 1;
    } else if (rawLine.startsWith('-')) {
      stats.deletions += 1;
    }
  }
  return stats;
}

function withPatchStats(file) {
  if (typeof file.patch !== 'string') {
    return file;
  }
  const stats = patchStats(file.patch);
  return {
    additions: stats.additions,
    deletions: stats.deletions,
    ...file,
  };
}

function makeHarness(options = {}) {
  const pull = {
    number: 42,
    state: 'open',
    changed_files: options.changedFiles,
    base: { sha: 'base-sha', repo: { full_name: 'octo/lopper' } },
    head: {
      sha: 'head-sha',
      repo: {
        fork: true,
        full_name: 'fork/lopper',
      },
    },
    ...options.pull,
  };
  const files = (options.files || [
    {
      filename: 'main.go',
      status: 'added',
      patch: patchFor(trackedLine()),
    },
  ]).map(withPatchStats);
  if (!Number.isInteger(pull.changed_files)) {
    pull.changed_files = files.length;
  }
  const currentPull = {
    ...pull,
    changed_files: options.fetchedChangedFiles ?? pull.changed_files,
    head: {
      ...pull.head,
      sha: options.currentHeadSHA ?? pull.head.sha,
    },
    base: {
      ...pull.base,
      sha: options.currentBaseSHA ?? pull.base.sha,
    },
  };

  const calls = {
    created: [],
    gets: [],
    infos: [],
    paginated: 0,
    searches: [],
    updated: [],
  };
  const trustedIssue = (number, marker) => ({
    number,
    body: `<!-- ${marker} -->\n<!-- lopper-inline-suppression-pr:${pull.number} -->\n\n## Inline analysis suppression tracking`,
    user: { login: 'github-actions[bot]', type: 'Bot' },
  });
  const github = {
    rest: {
      issues: {
        create: async (input) => {
          calls.created.push(input);
          if (options.createError) {
            throw options.createError;
          }
          return { data: { number: 101 } };
        },
        update: async (input) => {
          calls.updated.push(input);
        },
      },
      pulls: {
        get: async (input) => {
          calls.gets.push(input);
          return { data: currentPull };
        },
        listFiles: async () => {},
      },
      repos: {
        getContent: async ({ path: filePath }) => {
          calls.contentFetches = (calls.contentFetches || 0) + 1;
          const file = files.find((candidate) => candidate.filename === filePath);
          // A real head file can contain content the diff's own 3-line
          // context window never reveals (e.g. a multi-line construct
          // opening many lines above a hunk); options.fullFileContents lets
          // a test simulate that gap instead of the content always being
          // exactly reconstructable from the patch alone.
          const content = options.fullFileContents?.[filePath] ?? reconstructFileFromPatch(file?.patch);
          if (options.oversizedContentFiles?.includes(filePath)) {
            return { data: { type: 'file', content: '', encoding: 'none', sha: `blob-sha:${filePath}` } };
          }
          return {
            data: { type: 'file', content: Buffer.from(content, 'utf8').toString('base64'), encoding: 'base64', sha: `blob-sha:${filePath}` },
          };
        },
      },
      git: {
        getBlob: async ({ file_sha: fileSha }) => {
          calls.blobFetches = (calls.blobFetches || 0) + 1;
          const filePath = fileSha.replace(/^blob-sha:/, '');
          const file = files.find((candidate) => candidate.filename === filePath);
          const content = options.fullFileContents?.[filePath] ?? reconstructFileFromPatch(file?.patch);
          return { data: { encoding: 'base64', content: Buffer.from(content, 'utf8').toString('base64') } };
        },
      },
      search: {
        issuesAndPullRequests: async (input) => {
          calls.searches.push(input);
          const marker = input.q.match(/lopper-inline-suppression:[0-9a-f]+/)?.[0];
          if (typeof options.searchItems === 'function') {
            return { data: { items: options.searchItems({ input, marker, calls }) } };
          }
          return {
            data: {
              items: options.existingIssue ? [trustedIssue(options.existingIssue, marker)] : [],
            },
          };
        },
      },
    },
    paginate: async (method) => {
      assert.equal(method, github.rest.pulls.listFiles);
      calls.paginated += 1;
      return files;
    },
  };
  return {
    args: {
      github,
      context: {
        repo: { owner: 'octo', repo: 'lopper' },
        payload: { pull_request: pull, action: options.action },
      },
      core: {
        info: (message) => calls.infos.push(message),
      },
    },
    calls,
  };
}

test('tracks fork pull request suppressions from trusted diff recomputation', async () => {
  const harness = makeHarness();

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.equal(harness.calls.updated.length, 0);
  const created = harness.calls.created[0];
  assert.equal(created.title, 'ci: track inline suppression in main.go:4');
  assert.match(created.body, /Location: `main\.go:4`/);
  assert.match(created.body, /Source: https:\/\/github\.com\/octo\/lopper\/blob\/head-sha\/main\.go#L4/);
  assert.match(created.body, /Rationale: temporary scanner false positive/);
  assert.match(harness.calls.infos.join('\n'), /Opened inline suppression tracking issue #101/);
});

test('detects an added suppression line that itself begins with ++', async () => {
  const line = '++counter; ' + trackedLine();
  const patch = patchFor(line);
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'added',
        patch,
        additions: 5,
        deletions: 0,
      },
    ],
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Location: `main\.go:4`/);
});

test('percent-encodes URL-significant characters in source links', async () => {
  const harness = makeHarness({
    files: [
      {
        filename: 'odd name#1.go',
        status: 'added',
        patch: patchFor(trackedLine()),
      },
    ],
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.match(
    harness.calls.created[0].body,
    /Source: https:\/\/github\.com\/octo\/lopper\/blob\/head-sha\/odd%20name%231\.go#L4/,
  );
});

test('falls back to the Git Blobs API when the Contents API omits inline content', async () => {
  // Files over the Contents API's 1 MiB limit come back with an empty
  // `content` and `encoding: "none"`; treating that as zero lines would
  // assign every occurrence 0 and desync from the trusted full-checkout
  // count. This must fetch the blob directly instead.
  const harness = makeHarness({
    files: [
      {
        filename: 'huge.go',
        status: 'added',
        patch: patchFor(trackedLine()),
      },
    ],
    oversizedContentFiles: ['huge.go'],
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.equal(harness.calls.blobFetches, 1);
  assert.match(harness.calls.created[0].body, /Location: `huge\.go:4`/);
});

test('ignores code-side assignments before the suppression marker when extracting metadata', async () => {
  const line = 'owner := service ' + trackedLine();
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'added',
        patch: patchFor(line),
      },
    ],
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  const { body } = harness.calls.created[0];
  assert.match(body, /Owner: @security/);
  assert.doesNotMatch(body, /Owner: = service/);
  assert.doesNotMatch(body, /Owner: service/);
});

test('recognizes supported inline suppression marker forms without matching quoted text', () => {
  const matchingLines = [
    '\t_ = 1 /' + '/no' + 'sec G404',
    '\t_ = 1 /' + '* NO' + 'SONAR */',
    '\t_ = 1 /' + '** NO' + 'SONAR */',
    '\t_ = 1 ' + '# no' + 'qa',
    '\t_ = 1 /' + '/ @ts-' + 'ignore',
    '\t_ = 1 /' + '/ @ts-' + 'expect-error',
    '\t_ = 1 /' + '/ eslint-' + 'disable-next-line no-console',
    '\t_ = 1 /' + '/ pragma: ' + 'no cover',
    '\t_ = 1 /' + '/ coverage: ' + 'ignore',
    // A comment delimiter needs no preceding whitespace: it can follow
    // code directly.
    'call();/' + '/no' + 'lint rationale=x; owner=y; remove-when=z',
    'value=1' + '# no' + 'qa rationale=x; owner=y; remove-when=z',
    // A comment delimiter immediately after a *closed* string literal is
    // real code, not text inside the string; only an *unterminated* quoted
    // region should suppress the match.
    '\t_ = "done" /' + '/no' + 'sec G404',
  ];
  for (const line of matchingLines) {
    assert.equal(testables.hasInlineSuppressionMarker(line), true, line);
  }

  const ignoredLines = [
    'const marker = "/' + '/no' + 'sec";',
    'const marker = "/' + '* NO' + 'SONAR */";',
    '\t_ = 1 /' + '/ no' + 'linter',
    '\t_ = 1 /' + '/ coverage: ' + 'ignored',
    '\t_ = 1 /' + '/ pragma: ' + 'no coverage',
    // A URL scheme must not be mistaken for a comment delimiter.
    'const url = "http:/' + '/no' + 'sec.example.com";',
    // The marker-shaped text is preceded by ordinary characters, not a
    // quote, but is still inside an unterminated string literal; checking
    // only the single preceding character misses this.
    'const help = "Use /' + '/no' + 'lint to suppress";',
  ];
  for (const line of ignoredLines) {
    assert.equal(testables.hasInlineSuppressionMarker(line), false, line);
  }
});

test('recognizes grammar-valid adjacent comments after a Go label', () => {
  // A Go label ends with a colon, but a URL scheme uses the same final
  // character. The Go-specific label boundary must therefore be explicit;
  // a blanket colon exception would regress the URL control below.
  const goLabel = 'retry://' + 'nolint:staticcheck rationale=x; owner=y; remove-when=z';
  assert.equal(testables.hasInlineSuppressionMarker(goLabel, 'retry.go'), true, goLabel);
  const goBlockLabel = 'retry:/*' + 'nolint rationale=x; owner=y; remove-when=z';
  assert.equal(testables.hasInlineSuppressionMarker(goBlockLabel, 'retry.go'), true, goBlockLabel);

  for (const line of ['retry://NOLINT', 'réessayer:/*NoSoNaR', 'default:/**NOSEC']) {
    assert.equal(testables.hasInlineSuppressionMarker(line, 'retry.go'), true, line);
  }

  // Go statement boundaries introduce same-line labels, including Unicode
  // identifiers. A real earlier comment still owns the rest of its line.
  assert.equal(testables.hasInlineSuppressionMarker('goto retry; retry://' + 'nolint', 'retry.go'), true);
  assert.equal(testables.hasInlineSuppressionMarker('réessayer://' + 'nolint', 'retry.go'), true);
  assert.equal(testables.hasInlineSuppressionMarker('case 1://' + 'nolint', 'retry.go'), true);
  assert.equal(testables.hasInlineSuppressionMarker('default:/*' + 'nolint', 'retry.go'), true);
  assert.equal(testables.hasInlineSuppressionMarker('// docs http://' + 'nolint.example.test', 'retry.go'), false);
  assert.equal(testables.hasInlineSuppressionMarker('retry:// docs http://' + 'nolint.example.test', 'retry.go'), false);
  assert.equal(testables.hasInlineSuppressionMarker('/* docs http://' + 'nolint.example.test */ _ = 1', 'retry.go'), false);
  assert.equal(testables.hasInlineSuppressionMarker('retry:/* docs http://' + 'nolint.example.test */ _ = 1', 'retry.go'), false);
  assert.equal(testables.hasInlineSuppressionMarker('`http://' + 'nolint.example.test`', 'retry.go'), false);
  assert.equal(testables.hasInlineSuppressionMarker('"http://' + 'nolint.example.test"', 'retry.go'), false);
  assert.equal(testables.hasInlineSuppressionMarker("'http://" + 'nolint.example.test' + "'", 'retry.go'), false);
  assert.equal(testables.hasInlineSuppressionMarker('echo hi#' + 'nolint', 'build.sh'), false);

});

test('recognizes shell comments after unescaped list operators', () => {
  const shellOperator = 'echo hi;#' + 'nolint rationale=x; owner=y; remove-when=z';
  assert.equal(testables.hasInlineSuppressionMarker(shellOperator, 'build.sh'), true, shellOperator);
  const escapedShellOperator = 'echo hi\\;#' + 'nolint rationale=x; owner=y; remove-when=z';
  assert.equal(testables.hasInlineSuppressionMarker(escapedShellOperator, 'build.sh'), false, escapedShellOperator);
  const doubleEscapedShellOperator = 'echo hi\\\\;#' + 'nolint rationale=x; owner=y; remove-when=z';
  assert.equal(testables.hasInlineSuppressionMarker(doubleEscapedShellOperator, 'build.sh'), true, doubleEscapedShellOperator);
  assert.equal(testables.hasInlineSuppressionMarker('echo hi#' + 'nolint', 'build.sh'), false);
});

test('carries Go colon comments across lines without reinterpreting comment prose', async () => {
  const marker = 'nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard';
  const harness = makeHarness({
    files: [{
      filename: 'retry.go',
      status: 'added',
      patch: `@@ -0,0 +1,2 @@\n+retry:// don't use this path\n+value := unsafe() //${marker}\n`,
    }],
  });
  await trackInlineSuppressions(harness.args);
  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Location: `retry\.go:2`/);

  const prose = makeHarness({
    files: [{
      filename: 'retry.go',
      status: 'added',
      patch: `@@ -0,0 +1,1 @@\n+retry:// docs http://${marker}\n`,
    }],
  });
  await trackInlineSuppressions(prose.args);
  assert.equal(prose.calls.created.length, 0);

  const blockProse = makeHarness({
    files: [{
      filename: 'retry.go',
      status: 'modified',
      patch: `@@ -0,0 +2 @@\n+http://${marker}\n`,
    }],
    fullFileContents: {
      'retry.go': `/* docs begin\nhttp://${marker}\n*/\nretry://${marker}\n`,
    },
  });
  await trackInlineSuppressions(blockProse.args);
  assert.equal(blockProse.calls.created.length, 0);

  const afterBlock = makeHarness({
    files: [{
      filename: 'retry.go',
      status: 'modified',
      patch: `@@ -0,0 +4 @@\n+retry://${marker}\n`,
    }],
    fullFileContents: {
      'retry.go': `/* docs begin\nhttp://${marker}\n*/\nretry://${marker}\n`,
    },
  });
  await trackInlineSuppressions(afterBlock.args);
  assert.equal(afterBlock.calls.created.length, 1);
  assert.match(afterBlock.calls.created[0].body, /Location: `retry\.go:4`/);

  const lineCommentWithBlockDelimiter = makeHarness({
    files: [{
      filename: 'retry.go',
      status: 'added',
      patch: `@@ -0,0 +1,2 @@\n+// docs /*\n+retry://${marker}\n`,
    }],
  });
  await trackInlineSuppressions(lineCommentWithBlockDelimiter.args);
  assert.equal(lineCommentWithBlockDelimiter.calls.created.length, 1);
  assert.match(lineCommentWithBlockDelimiter.calls.created[0].body, /Location: `retry\.go:2`/);
  assert.ok(lineCommentWithBlockDelimiter.calls.created[0].body.includes(`Source line:\n\n\`\`\`text\nretry://${marker}`));

  const apostropheInBlock = makeHarness({
    files: [{
      filename: 'retry.go',
      status: 'added',
      patch: `@@ -0,0 +1,3 @@\n+/* don't treat this prose as a quote\n+*/\n+retry://${marker}\n`,
    }],
  });
  await trackInlineSuppressions(apostropheInBlock.args);
  assert.equal(apostropheInBlock.calls.created.length, 1);
  assert.match(apostropheInBlock.calls.created[0].body, /Location: `retry\.go:3`/);

  const rawLiteralSeed = makeHarness({
    files: [{
      filename: 'retry.go',
      status: 'modified',
      patch: `@@ -5 +5 @@\n-old\n+retry://${marker}\n`,
    }],
    fullFileContents: {
      'retry.go': ['package retry', 'func f() {', 'raw := `literal backslash \\\\', 'closed`', `retry://${marker}`, '}'].join('\n'),
    },
  });
  await trackInlineSuppressions(rawLiteralSeed.args);
  assert.equal(rawLiteralSeed.calls.created.length, 1);
  assert.match(rawLiteralSeed.calls.created[0].body, /Location: `retry\.go:5`/);
});

test('seeds colon-line comment quote reset from the complete Go blob', async () => {
  const marker = 'nolint rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard';
  const target = `value := unsafe() //${marker}`;
  const harness = makeHarness({
    files: [{
      filename: 'retry.go',
      status: 'modified',
      patch: `@@ -5,0 +5 @@\n+${target}\n`,
    }],
    fullFileContents: {
      'retry.go': ['package retry', "retry:// don't use this path", 'var preserved = 1', 'var still = 2', target].join('\n'),
    },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Location: `retry\.go:5`/);
  assert.ok(harness.calls.created[0].body.includes(`Source line:\n\n\`\`\`text\n${target}`));
});

test('recognizes a marker following a Rust lifetime without treating it as an open string', () => {
  // Rust has no multi-character single-quoted strings, so a leading "'" is
  // either a self-contained char literal or a lifetime that never closes.
  // Treating every "'" as a generic string delimiter (as other languages
  // require) would make the unterminated lifetime swallow the rest of the
  // line, hiding the real suppression comment that follows it.
  const line = '\tlet value: &' + "'static str = \"x\"; //" + 'coverage: ignore';
  assert.equal(testables.hasInlineSuppressionMarker(line, 'src/lib.rs'), true, line);
  assert.equal(testables.hasInlineSuppressionMarker(line), false, line);

  // A genuine Rust char literal still masks its content as a quoted region.
  const charLiteralLine = "\tlet marker = '/'" + "; //" + 'coverage: ignore';
  assert.equal(testables.hasInlineSuppressionMarker(charLiteralLine, 'src/lib.rs'), true, charLiteralLine);

  // Non-Rust files keep the original behavior: a single quote still opens a
  // real multi-character string.
  const pythonLine = 'help = \'Use /' + '/no' + "lint to suppress'";
  assert.equal(testables.hasInlineSuppressionMarker(pythonLine, 'tool.py'), false, pythonLine);
});

test('recognizes C++ raw strings only for C++ source suffixes', () => {
  const c = [
    '#define R',
    'int main(void) { const char *value = R"("; // comment after an ordinary string',
    "  return value[0] != '(';",
    '}',
  ].join('\n');
  assert.deepEqual(scanCommentLocations(c, 'source.c'), [[2, '// comment after an ordinary string']]);

  const cpp = [
    'int main() {',
    '  const char *value = R"sample(first line',
    '  // text inside the raw string',
    '  last line)sample"; // comment after the raw string',
    "  return value[0] != 'f';",
    '}',
  ].join('\n');
  for (const file of ['source.cpp', 'source.C']) {
    assert.deepEqual(scanCommentLocations(cpp, file), [[4, '// comment after the raw string']], file);
  }
});

test('recognizes Rust code positions separately from nested comments and strings', () => {
  const source = [
    '#[doc(hidden)]',
    'fn show() {',
    '    /* outer note /* inner note */ rest of the outer note */',
    '    let _label = "#[doc(hidden)]";',
    '    let _example = r##"#[doc(hidden)]"##;',
    '    // final note',
    '}',
  ].join('\n');
  const comments = [];
  const attributes = [];
  testables.scanLexicalSourceComments(source, 'source.rs', ({ index, end, line }) => {
    comments.push([line, source.slice(index, end)]);
  }, (index, line) => {
    if (source.startsWith('#[doc', index)) attributes.push([line, index]);
  });
  assert.deepEqual(attributes, [[1, 0]]);
  assert.deepEqual(comments, [
    [3, '/* outer note /* inner note */ rest of the outer note */'],
    [6, '// final note'],
  ]);
});

test('distinguishes C-family include names from quoted literals', () => {
  const continuation = String.fromCodePoint(92);
  const lines = [
    '/* leading', " */ #include <temporary'header.h> // first include",
    '#inc' + continuation, "lude /* selector */ <temporary'header.h> // second include",
    "int main(void) { return (0 < ')') ? 0 : 1; } // comparison",
  ];
  for (const ending of ['\n', '\r\n']) {
    for (const file of ['source.c', 'source.cpp']) {
      assert.deepEqual(scanCommentLocations(lines.join(ending), file), [
        [1, ['/* leading', ' */'].join(ending)],
        [2, '// first include'], [4, '/* selector */'], [4, '// second include'], [5, '// comparison'],
      ], file);
    }
  }
});

test('reads angle header names in C-family availability conditions', () => {
  const continuation = String.fromCodePoint(92);
  const lines = [
    "#if (1 && __has_include(<temporary'header.h>)) // first condition",
    '#elif ' + continuation,
    '__has_inc' + continuation,
    "lude(/* argument */ <temporary'header.h>) // second condition",
    '#endif',
  ];
  for (const ending of ['\n', '\r\n']) {
    for (const file of ['source.c', 'source.cpp']) {
      assert.deepEqual(scanCommentLocations(lines.join(ending), file), [
        [1, '// first condition'], [4, '/* argument */'], [4, '// second condition'],
      ], file);
    }
  }
});

test('reads C-family directive digraphs before angle header names', () => {
  const continuation = String.fromCodePoint(92);
  const lines = [
    "%:include <temporary'header.h> // first include",
    '%' + continuation,
    ": include <temporary'header.h> // second include",
    "%:if __has_include(<temporary'header.h>) // condition",
    'int remainder = 5 % 2; // remainder',
    '%:endif',
  ];
  for (const ending of ['\n', '\r\n']) {
    for (const file of ['source.c', 'source.cpp']) {
      assert.deepEqual(scanCommentLocations(lines.join(ending), file), [
        [1, '// first include'], [3, '// second include'], [4, '// condition'], [5, '// remainder'],
      ], file);
    }
  }
});

test('reads legacy C directive introducers before angle header names', () => {
  const introducer = '??=';
  const lines = [
    '/* leading note */ ' + introducer + "include /* argument note */ <reader's-note.h> // include note",
    introducer + "if __has_include(<reader's-note.h>) // condition note",
    'int choice = (4 > 1) ? 2 : 3; // comparison note',
    introducer + 'endif',
  ];
  for (const ending of ['\n', '\r\n']) {
    for (const file of ['source.c', 'source.h']) {
      assert.deepEqual(scanCommentLocations(lines.join(ending), file), [
        [1, '/* leading note */'], [1, '/* argument note */'], [1, '// include note'],
        [2, '// condition note'], [3, '// comparison note'],
      ], file);
    }
  }
});

test('reads C++ raw encoding prefixes through physical line splices', () => {
  const continuation = String.fromCodePoint(92);
  const raw = ['auto value = u' + continuation, '8' + continuation, 'R' + continuation,
    '"tag(")tag"; // after the raw string'];
  const identifier = ['#define labelR', 'auto value = label' + continuation, 'R' + continuation,
    '"("; // after the ordinary string'];
  for (const newline of ['\n', '\r\n']) {
    assert.deepEqual(scanCommentLocations(raw.join(newline), 'source.cpp'), [[4, '// after the raw string']]);
    assert.deepEqual(scanCommentLocations(identifier.join(newline), 'source.cpp'), [[4, '// after the ordinary string']]);
  }
});

test('applies C-family line splices before interpreting quoted escapes', () => {
  const slash = String.fromCodePoint(92);
  const lines = [
    'const char *string = "start' + slash.repeat(2),
    'b"; // after the continued string',
    "const int character = '" + slash.repeat(2),
    slash,
    "b'; // after the continued character",
    'const char *data = "start' + slash.repeat(2),
    '"; // still data";',
    'const char *plain = "start' + slash,
    'end"; // after a simple splice',
  ];
  for (const ending of ['\n', '\r\n']) {
    for (const file of ['continued.c', 'continued.cpp']) {
      assert.deepEqual(scanCommentLocations(lines.join(ending), file), [
        [2, '// after the continued string'], [5, '// after the continued character'], [9, '// after a simple splice'],
      ], file);
    }
  }
});

test('keeps physical positions when C-family comment openers are split', () => {
  const continuation = String.fromCodePoint(92);
  const lines = ['/' + continuation, continuation,
    '* prose with a " quote */ int count = 0; // after the block',
    '/' + continuation, '/ a continued line comment', 'int result = 0; // after the line'];
  for (const newline of ['\n', '\r\n']) {
    for (const file of ['continued.c', 'continued.cpp']) {
      assert.deepEqual(scanCommentLocations(lines.join(newline), file), [
        [1, [...lines.slice(0, 2), '* prose with a " quote */'].join(newline)],
        [3, '// after the block'],
        [4, lines.slice(3, 5).join(newline)],
        [6, '// after the line'],
      ], file);
    }
  }
});

test('keeps physical positions when C-family block comment closers are split', () => {
  const source = [
    '/* header *\\',
    '\\',
    '/ int value = 0; // after the continued comment',
  ].join('\r\n');
  for (const file of ['continued.c', 'continued.cpp']) {
    assert.deepEqual(scanCommentLocations(source, file), [
      [1, '/* header *\\\r\n\\\r\n/'],
      [3, '// after the continued comment'],
    ], file);
  }
});

test('prefers a modern C block comment close and retains legacy physical positions', () => {
  const trigraph = '??/';
  const slash = String.fromCodePoint(92);
  for (const ending of ['\n', '\r\n']) {
    const legacy = ['/* first note *' + trigraph, '/ int first; // first trailing note',
      '/* second note *' + slash, trigraph, '/ int second; // second trailing note'];
    assert.deepEqual(scanCommentLocations(legacy.join(ending), 'source.c'), [
      [1, ['/* first note *' + trigraph, '/'].join(ending)], [2, '// first trailing note'],
      [3, ['/* second note *' + slash, trigraph, '/'].join(ending)], [5, '// second trailing note'],
    ]);

    const modern = ['/* original note *' + trigraph, '/ note remains in the block',
      '*/ int modern; // trailing note'];
    assert.deepEqual(scanCommentLocations(modern.join(ending), 'source.c'), [
      [1, [...modern.slice(0, 2), '*/'].join(ending)], [3, '// trailing note'],
    ]);
  }
});

test('keeps C++ digit separators inside continued preprocessing numbers', () => {
  const continuation = String.fromCodePoint(92);
  const cases = [
    ['int value = 1' + continuation, "'000; // numeric comment"],
    ["int value = 1'" + continuation, '000; // numeric comment'],
    ['int value = 1' + continuation, "'0" + continuation, '00; // numeric comment'],
  ];
  for (const newline of ['\n', '\r\n']) {
    for (const lines of cases) {
      assert.deepEqual(scanCommentLocations(lines.join(newline), 'number.cpp'), [[lines.length, '// numeric comment']]);
    }
  }
});

test('preserves adjacent C character tokens and modern number separators', () => {
  const traditional = [
    '#define LABEL(value) #value',
    "const char *name = LABEL(7'b'); // character token",
  ].join('\n');
  for (const file of ['source.c', 'source.h']) {
    assert.deepEqual(scanCommentLocations(traditional, file), [[2, '// character token']], file);
  }

  const modern = [
    '#define LABEL(value) #value',
    "int decimal = 1'000'000; // decimal separator",
    "int hexadecimal = 0xA'B; // hexadecimal separator",
    "const char *name = LABEL(5'7' '); // separate character token",
  ].join('\n');
  for (const file of ['source.c', 'source.h', 'source.cpp', 'source.C']) {
    assert.deepEqual(scanCommentLocations(modern, file), [
      [2, '// decimal separator'], [3, '// hexadecimal separator'], [4, '// separate character token'],
    ], file);
  }
});

test('keeps physical comment positions after a legacy quoted continuation', () => {
  const trigraph = '??/';
  const slash = String.fromCodePoint(92);
  const lines = [
    'const char *first = "start' + trigraph,
    'end"; // first note',
    'const char *second = "start' + slash + trigraph,
    'n"; // second note',
  ];
  for (const ending of ['\n', '\r\n']) {
    assert.deepEqual(scanCommentLocations(lines.join(ending), 'source.c'), [
      [2, '// first note'], [4, '// second note'],
    ]);
    const modern = 'const char *note = "' + trigraph + '"; // modern string data' + ending;
    for (const file of ['source.c', 'source.cpp']) {
      assert.deepEqual(scanCommentLocations(modern, file), [[1, '// modern string data']], file);
    }
  }
});

test('uses a complete legacy C string when the modern quote remains open', () => {
  const trigraph = '??/';
  const legacy = 'const char *note = "north' + trigraph + '"bound"; // legacy string';
  const modern = 'const char *note = "north' + trigraph + '" "bound"; // modern strings';
  const modernData = 'const char *note = "north' + trigraph + '"; // modern string data';
  for (const ending of ['\n', '\r\n']) {
    assert.deepEqual(scanCommentLocations(legacy + ending, 'source.c'), [[1, '// legacy string']]);
    for (const file of ['source.c', 'source.cpp', 'source.h']) {
      assert.deepEqual(scanCommentLocations(modern + ending, file), [[1, '// modern strings']], file);
      assert.deepEqual(scanCommentLocations(modernData + ending, file), [[1, '// modern string data']], file);
    }
  }
});

test('reports an unresolved C quote without reporting complete header raw data', () => {
  const sources = [
    ['source.c', ['/??/', '* Ordinary prose with a " quote */ int item;', ''],
      (source) => [[source.indexOf('"'), source.lastIndexOf('\n')]]],
    ['source.h', ['const char *doc = R"note(start??/', 'ordinary " text', ')note";', ''], () => []],
  ];
  for (const [file, lines, expected] of sources) {
    const source = lines.join('\n');
    const ranges = [];
    testables.scanLexicalSourceComments(source, file, () => {}, undefined, (index, end) => ranges.push([index, end]));
    assert.deepEqual(ranges, expected(source), file);
  }
});

test('recognizes a marker following a C++ digit separator without treating it as an open string', () => {
  // C++14 digit separators group the digits of a large numeric literal with
  // apostrophes (1'000'000) that never close the way a real string does;
  // treating every apostrophe as a generic string delimiter would make the
  // unterminated separator swallow the rest of the line, hiding the real
  // suppression comment that follows it.
  const line = '\tauto n = 1' + "'000; //" + 'NOLINT rationale=x; owner=y; remove-when=z';
  assert.equal(testables.hasInlineSuppressionMarker(line, 'src/main.cpp'), true, line);
  assert.equal(testables.hasInlineSuppressionMarker(line), false, line);

  // A genuine C/C++ char literal on the same line still masks correctly.
  const charLiteralLine = "\tchar c = '0'" + '; //' + 'NOLINT rationale=x; owner=y; remove-when=z';
  assert.equal(testables.hasInlineSuppressionMarker(charLiteralLine, 'src/main.c'), true, charLiteralLine);

  // Every C/C++ header/source extension is covered, not just .cpp.
  for (const file of ['main.c', 'main.cc', 'main.cxx', 'main.h', 'main.hh', 'main.hpp']) {
    assert.equal(testables.hasInlineSuppressionMarker(line, file), true, file);
  }
});

test('does not treat Python floor division as a comment prefix', () => {
  // Python only has "#" comments, so "//" here is floor division, not the
  // start of a comment. Recognizing "//" universally would make this line
  // look like it carries a suppression marker it was never meant to carry.
  const line = '\tvalue = numerator ' + '/' + '/ noqa denominator';
  assert.equal(testables.hasInlineSuppressionMarker(line, 'calc.py'), false, line);

  // A genuine hash-comment marker on the same kind of file is still found.
  const hashLine = '\tvalue = numerator ' + '/' + '/ denominator  # noqa';
  assert.equal(testables.hasInlineSuppressionMarker(hashLine, 'calc.py'), true, hashLine);

  // Slash-style languages keep recognizing "//" comments as before.
  const jsLine = '\tconst value = numerator ' + '/' + '/ denominator; //' + 'noqa';
  assert.equal(testables.hasInlineSuppressionMarker(jsLine, 'calc.js'), true, jsLine);
});

test('requires a free-standing "#" to start a comment in a hash-only language', () => {
  // YAML requires "#" to be separated from the preceding scalar by
  // whitespace (or start the line); a "#" embedded in a URL's fragment
  // identifier is not a comment delimiter.
  const yamlLine = 'url: https://example.test/#noqa';
  assert.equal(testables.hasInlineSuppressionMarker(yamlLine, 'deploy.yaml'), false, yamlLine);

  // Shell only treats "#" as a comment when it begins a word; "#" glued
  // directly onto the preceding token is a literal character.
  const shellLine = 'echo foo#nolint';
  assert.equal(testables.hasInlineSuppressionMarker(shellLine, 'build.sh'), false, shellLine);

  // A free-standing "#" -- preceded by whitespace -- is still recognized.
  const genuineLine = 'echo foo #nolint rationale=x; owner=y; remove-when=z';
  assert.equal(testables.hasInlineSuppressionMarker(genuineLine, 'build.sh'), true, genuineLine);

  // Slash-style languages are unaffected: "//" needs no equivalent
  // free-standing rule.
  const jsLine = 'call();//' + 'nolint rationale=x; owner=y; remove-when=z';
  assert.equal(testables.hasInlineSuppressionMarker(jsLine, 'main.js'), true, jsLine);
});

test('honors shell single-quote escaping rules', () => {
  // POSIX shell single-quoted strings have no escape character at all: a
  // backslash inside one is literal, and the string closes at the very
  // next "'" -- there is no way to escape a quote within single quotes.
  // Treating "\" as escaping the following character (as it does in every
  // other covered language) would swallow this closing quote as escaped
  // content, leaving the string open and masking the real comment after it.
  const line = "echo 'foo\\' #noqa rationale=x; owner=y; remove-when=z";
  assert.equal(testables.hasInlineSuppressionMarker(line, 'build.sh'), true, line);

  // Non-shell languages keep escaping intact: the identical shape stays
  // inside an (in this snippet, unterminated) string for JS, where a
  // backslash genuinely does escape the following quote.
  assert.equal(testables.hasInlineSuppressionMarker(line, 'build.js'), false, line);
});

function subshellBoundaryCases() {
  return [
    ["", "v=$( ( case x in x) printf hi;; esac ) )#", "", false],
    ["v=$( ( case x in\n", "x)#", "printf hi;; esac ) )\n", true],
    ["v=$( ( case x in\n", "(x)#", "printf hi;; esac ) )\n", true],
    ["", "v=$( ( case x in (x) printf hi;; esac ) )#", "", false],
    ["", "v=$( ( printf %s case in x ) )#", "", false],
    ["", "v=$( ( ( case x in x) printf hi;; esac ) ) )#", "", false],
    ["v=$( (\ncase x in\nx) printf hi;;\nesac\n)\n", ")#", "", false],
    ["v=$( ( case x in x) printf hi;; esac\n", ")#", ")\n", true],
  ];
}

function esacBoundaryCases() {
  return [
    ["v=$(case esac in\n", "x)#", ":;; esac)\n", true],
    ["v=$(case y in x) printf esac;;\n", "y)#", "printf hi;; esac)\n", true],
    ["", "v=$(case x in esac)#", "", false],
    ["", "v=$(case x in x) printf hi; esac)#", "", false],
    ["v=$(case esac in\n", "x|esac)#", "printf hi;; esac)\n", true],
    ["v=$(case esac in\n", "(esac)#", "printf hi;; esac)\n", true],
    ["v=$(case 'esac' in\n", "x)#", ":;; esac)\n", true],
    ["v=$(case e\\sac in\n", "x)#", ":;; esac)\n", true],
    ["v=$(case esac in\n", "\"esac\")#", "printf hi;; esac)\n", true],
    ["v=$(case esac in\n", "e\\sac)#", "printf hi;; esac)\n", true],
  ];
}

test('distinguishes shell expansion closers from comment boundaries across diff gaps', async () => {
  const marker = 'nolint rationale=temporary parser false positive; owner=@security; remove-when=parser fixed';
  const cases = [
    ['', 'v=$(printf hi)#', '', false],
    ['', 'v=$((1+2))#', '', false],
    ['', 'v=$(printf %s $(printf hi))#', '', false],
    ['', 'v=$((1+(2*3)))#', '', false],
    ['', 'v=$(printf %s $((1+2)))#', '', false],
    ['', "v=$(printf '%s' ')')#", '', false],
    ['', 'v=$(printf hi\\))#', '', false],
    ['', 'v=$(printf %s ${value:-")"})#', '', false],
    ['', 'v=${value:-$(printf hi)}#', '', false],
    ['', 'v=${x:-foo;#', '}\n', false],
    ['', 'v=${x:-foo(;#', ')}\n', false],
    ['v=${x:-foo;#literal"\n', '#', '"}\n', false],
    ['', 'v=${x:-${y:-foo;#', '}}\n', false],
    ['v=${x:-$(\n', 'printf hi;#', ')}\n', true],
    ['', "v=$(printf %s \"(\")#", '', false],
    ['', "v=$(printf %s \")\")#", '', false],
    ['', "v=$(case x in x) printf hi;; esac)#", '', false],
    ['v=$(\ncase y in x) printf no;;\n', 'y)#', 'printf hi;; esac\n)\n', true],
    ['', 'v=$(case y in x) printf no;; y) printf hi;; esac)#', '', false],
    ['', "v=$(printf hi)#literal$(printf bye)#", '', false],
    ['', "v=$(printf a\\;#literal; printf b)#", '', false],
    ['', "v=$(printf %s \"${x:-)}\")#", '', false],
    ['', "v=$(printf %s case in x)#", '', false],
    ['', 'v=$(ca""se x in y)#', '', false],
    ['', 'v=$(""; case x in x) printf hi;; esac)#', '', false],
    ...subshellBoundaryCases(),
    ...esacBoundaryCases(),
    ['', 'v=$( (printf hi) )#', '', false],
    ['', '(printf hi)#', '', true],
    ['', 'case x in x)#', 'printf hi;; esac\n', true],
    ['', 'echo hi;#', '', true],
    ['', 'echo hi|#', 'cat\n', true],
    ['v=$(\n', 'printf hi;#', ')\n', true],
    ['v=$(\n', '(printf hi)#', ')\n', true],
    ['v="$(\n', 'printf hi;#', ')"\n', true],
    ['v="$(\n', '(printf hi);#', ')"\n', true],
    ['v=$(\ncase x in\nx) printf hi;;\nesac\n', ')#', '', false],
    ['v=$(\nca\\\nse x in x) printf hi;; esac\n', ')#', '', false],
    ['v=$(printf %s ca\\\nse in x\n', ')#', '', false],
    ["v=$(\nprintf %s \\\\\ncase x in x) printf hi;; esac\n", ")#", "", false],
    ["v=$(\nprintf hi # prose \\\ncase x in x) printf bye;; esac\n", ")#", "", false],
    ['v=$(\nprintf hi\nprintf there\nprintf again\nprintf end\n', ')#', '', false],
    ['v=$((\n1+\n2+\n3+\n4\n', '))#', '', false],
    ['v=$(\n# ) is comment text\nprintf hi\nprintf there\nprintf end\n', ')#', '', false],
    ['v=$(printf hi)#literal"\n', '#', '"\n', false],
    ['', "value=$'literal\\';#", "'\n", false],
    ['', "value=$'literal' ;#", '', true],
    ["value=$'literal\\'\n", '#', "'\n", false],
    ["value=$'literal\\'\n", "end';#", '', true],
    ['', "value=\\$'literal\\';#", '', true],
    ['', 'value="$\'literal;#', '"\n', false],
    ['', "value='literal\\';#", '', true],
    ["v=$(if true; then case x in\n", "x)#", "printf hi;; esac; fi)\nprintf %s \"$v\"\n", true],
    ["v=$(for x in x; do case x in\n", "x)#", "printf hi;; esac; done)\nprintf %s \"$v\"\n", true],
    ["v=$(if false; then :; else case x in\n", "x)#", "printf hi;; esac; fi)\nprintf %s \"$v\"\n", true],
    ["v=$(if case x in\n", "x)#", "printf hi;; esac; then :; fi)\nprintf %s \"$v\"\n", true],
    ["v=$(if false; then :; elif case x in\n", "x)#", "printf hi;; esac; then :; fi)\nprintf %s \"$v\"\n", true],
    ["v=$(until case x in\n", "x)#", "printf hi;; esac; do :; done)\nprintf %s \"$v\"\n", true],
    ["v=$(while case x in\n", "x)#", "printf hi; false;; esac; do :; done)\nprintf %s \"$v\"\n", true],
    ["", "v=$(printf %s then do else if elif while until case in x)#", "", false],
    ["", "v=$(\"then\" case in x)#", "", false],
    ["", "v=$(th\\en case in x)#", "", false],
    ["v=$(! case x in\n", "x)#", "printf hi;; esac)\n", true],
    ["v=$({ case x in\n", "x)#", "printf hi;; esac; })\n", true],
    ["", "v=$(if true; then case x in x) printf hi;; esac; fi)#", "", false],
    ["v=$(case do in\n", "then|do)#", "printf hi;; esac)\n", true],
  ];
  for (const [prefix, target, suffix, wantComment] of cases) {
    const line = target + marker;
    const lineNumber = prefix.split('\n').length;
    const harness = makeHarness({
      files: [{ filename: 'build.sh', status: 'modified', patch: `@@ -${lineNumber} +${lineNumber} @@\n-old\n+${line}\n` }],
      fullFileContents: { 'build.sh': `${prefix}${line}\n${suffix}` },
    });
    await trackInlineSuppressions(harness.args);
    assert.equal(harness.calls.created.length, Number(wantComment), `${prefix}${line}`);
    if (wantComment) {
      const body = harness.calls.created[0].body;
      assert.ok(body.includes(`Location: \`build.sh:${lineNumber}\``));
      assert.ok(body.includes(`Source line:\n\n\`\`\`text\n${line}`));
      assert.match(body, /Owner: @security/);
    }
  }
});

test('detects case-variant markers inside quoted shell substitutions', async () => {
  for (const marker of ['NOLINT', 'NoSoNaR', 'NOSEC']) {
    const line = `printf hi;#${marker} rationale=temporary parser false positive; owner=@security; remove-when=parser fixed`;
    const harness = makeHarness({
      files: [{ filename: 'build.sh', status: 'modified', patch: `@@ -2 +2 @@\n-old\n+${line}\n` }],
      fullFileContents: { 'build.sh': `v="$(\n${line}\n)"\n` },
    });
    await trackInlineSuppressions(harness.args);
    assert.equal(harness.calls.created.length, 1);
    assert.ok(harness.calls.created[0].body.includes(line));
  }
});

test('does not require a free-standing "#" in Python or Ruby', () => {
  // Unlike YAML/shell, Python and Ruby start a comment with "#" anywhere
  // outside a string -- exactly like "//" does in slash-style languages --
  // with no whitespace requirement. Applying the YAML/shell free-standing
  // rule there too would reject a valid suppression immediately following
  // code with no space in between.
  const pyLine = 'value = unsafe()#' + 'noqa rationale=temporary; owner=@me; remove-when=fixed';
  assert.equal(testables.hasInlineSuppressionMarker(pyLine, 'calc.py'), true, pyLine);

  const rbLine = 'value = unsafe()#' + 'noqa rationale=temporary; owner=@me; remove-when=fixed';
  assert.equal(testables.hasInlineSuppressionMarker(rbLine, 'calc.rb'), true, rbLine);

  // YAML and shell still require the free-standing rule.
  const yamlLine = 'url: https://example.test/#noqa';
  assert.equal(testables.hasInlineSuppressionMarker(yamlLine, 'deploy.yaml'), false, yamlLine);
});

test('selects comment prefixes per language extension', () => {
  assert.deepEqual(testables.commentPrefixesFor('calc.py'), ['#']);
  assert.deepEqual(testables.commentPrefixesFor('script.sh'), ['#']);
  assert.deepEqual(testables.commentPrefixesFor('deploy.yaml'), ['#']);
  assert.deepEqual(testables.commentPrefixesFor('main.go'), ['//', '/*']);
  assert.deepEqual(testables.commentPrefixesFor('app.ts'), ['//', '/*']);
  assert.deepEqual(testables.commentPrefixesFor('index.php'), ['//', '/*', '#']);
});

test('classifies source files without path validation side effects', () => {
  assert.equal(testables.isSourceFile('internal/main.go'), true);
  assert.equal(testables.isSourceFile('web/component.TSX'), true);
  assert.equal(testables.isSourceFile('.githooks/pre-commit'), true);
  assert.equal(testables.isSourceFile('docs/policy.md'), false);
});

test('parses metadata aliases without dynamic regular expressions', () => {
  const content = '/' + '/nolint //' + ' reason: false positive; owner = @security; removal-condition= analyzer fix';

  assert.equal(testables.metadataValue(content, ['rationale', 'reason']), 'false positive');
  assert.equal(testables.metadataValue(content, ['owner']), '@security');
  assert.equal(testables.metadataValue(content, ['remove-when', 'removal-condition']), 'analyzer fix');
});

test('updates an existing tracking issue by fingerprint', async () => {
  const harness = makeHarness({ existingIssue: 77 });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 0);
  assert.equal(harness.calls.updated.length, 1);
  assert.equal(harness.calls.updated[0].issue_number, 77);
  assert.match(harness.calls.infos.join('\n'), /Updated inline suppression tracking issue #77/);
});

test('does not reuse a public fingerprint marker without trusted tracker ownership', async () => {
  const harness = makeHarness({
    searchItems: ({ marker }) => [
      {
        number: 77,
        body: `<!-- ${marker} -->`,
        user: { login: 'random-user', type: 'User' },
      },
    ],
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.updated.length, 0);
  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Inline analysis suppression tracking/);
});

test('constrains tracking issue searches to the trusted author', async () => {
  // A capped result set (per_page: 2) ranked by GitHub's own relevance
  // scoring could otherwise put two untrusted marker-matching issues ahead
  // of the real trusted one, making this incorrectly conclude none exists
  // and create an accumulating duplicate every run. Restricting the search
  // query itself to the trusted author closes that gap server-side.
  const harness = makeHarness();

  await trackInlineSuppressions(harness.args);

  assert.ok(harness.calls.searches.length > 0);
  for (const search of harness.calls.searches) {
    assert.match(search.q, /author:github-actions\[bot\]/);
  }
});

test('recovers when a concurrent tracker creates the trusted issue first', async () => {
  const fingerprintAttempts = new Map();
  const harness = makeHarness({
    createError: new Error('already exists'),
    searchItems: ({ marker }) => {
      // Reconciliation issues its own search (for the PR-scoped marker) before
      // any per-fingerprint lookup; ignore it so call-count bookkeeping below
      // only tracks the fingerprint-marker search this test exercises.
      if (!marker || !marker.startsWith('lopper-inline-suppression:')) {
        return [];
      }
      const attempts = (fingerprintAttempts.get(marker) || 0) + 1;
      fingerprintAttempts.set(marker, attempts);
      if (attempts === 1) {
        return [];
      }
      return [
        {
          number: 88,
          body: `<!-- ${marker} -->\n<!-- lopper-inline-suppression-pr:42 -->`,
          user: { login: 'github-actions[bot]', type: 'Bot' },
        },
      ];
    },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.equal(harness.calls.updated.length, 1);
  assert.equal(harness.calls.updated[0].issue_number, 88);
  assert.match(harness.calls.infos.join('\n'), /Updated inline suppression tracking issue #88/);
});

test('ignores a marker spoofed outside the canonical header position', async () => {
  // trackingBody() echoes the suppression's own (attacker-controlled)
  // source line into the same issue body, further down, inside a fenced
  // code block. A crafted suppression whose content contains literal
  // marker-comment text for a fingerprint it doesn't actually own must
  // not let a substring search treat that issue as trusted for it.
  const harness = makeHarness({
    searchItems: ({ marker }) => [
      {
        number: 77,
        body: [
          '<!-- lopper-inline-suppression:0000000000000000000000000000000000000000000000000000000000000000 -->',
          '<!-- lopper-inline-suppression-pr:42 -->',
          '',
          '## Inline analysis suppression tracking',
          '',
          'Source line:',
          '',
          '```text',
          `spoofed content containing <!-- ${marker} --> to look canonical`,
          '```',
        ].join('\n'),
        user: { login: 'github-actions[bot]', type: 'Bot' },
      },
    ],
  });

  await trackInlineSuppressions(harness.args);

  // Reconciliation legitimately closes issue #77: its own canonical
  // fingerprint (a fake one) doesn't match any currently-produced record,
  // so it's stale by the real rule (fingerprint no longer in the diff).
  // That's expected and unrelated to spoofing. What must NOT happen is
  // the *real* suppression's own upsert treating #77 as already tracking
  // it because of the spoofed text further down in the body -- that
  // would show up as a second update (a body/title rewrite) rather than
  // a fresh issue being created.
  assert.equal(harness.calls.updated.length, 1);
  assert.equal(harness.calls.updated[0].issue_number, 77);
  assert.equal(harness.calls.updated[0].state, 'closed');
  assert.equal(harness.calls.created.length, 1);
});

test('opens a separate tracking issue when another pull request already owns the identical fingerprint', async () => {
  const harness = makeHarness({
    pull: { number: 99 },
    searchItems: ({ marker }) => {
      if (!marker || !marker.startsWith('lopper-inline-suppression:')) {
        return [];
      }
      // A different pull request (#42) already has a trusted, open issue for
      // this exact fingerprint; it must not be reused/overwritten for #99.
      return [
        {
          number: 77,
          body: `<!-- ${marker} -->\n<!-- lopper-inline-suppression-pr:42 -->`,
          user: { login: 'github-actions[bot]', type: 'Bot' },
        },
      ];
    },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.updated.length, 0);
  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /lopper-inline-suppression-pr:99/);
});

test('recognizes a marker after a multi-line template literal closes on a later line', async () => {
  // Quote state resets per line by default; a template literal opened on
  // one added line and closed on a later added line must carry that state
  // across, or the closing backtick looks like it opens a fresh quoted
  // region and masks the real suppression comment that follows it.
  const patch = [
    '@@ -0,0 +1,3 @@',
    '+const s = `line one',
    '+line two',
    '+tail`; //' + 'eslint-disable-line rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard',
    '',
  ].join('\n');
  const harness = makeHarness({
    files: [
      {
        filename: 'main.js',
        status: 'added',
        patch,
      },
    ],
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Location: `main\.js:3`/);
});

test('normalizes CRLF line endings before validating suppression content', async () => {
  // Git preserves a CRLF-encoded file's own trailing "\r" as part of each
  // patch line's content; without stripping it, the disallowed-control
  // character check would reject an otherwise valid suppression, and the
  // trusted workflow would never publish its tracking issue.
  const line = trackedLine();
  const patch = `@@ -0,0 +1,5 @@\r\n+package main\r\n+\r\n+func main() {\r\n+${line}\r\n+}\r\n`;
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'added',
        patch,
      },
    ],
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.doesNotMatch(harness.calls.created[0].body, /\r/);
});

test('seeds quote state from the complete head file across a diff context gap', async () => {
  // GitHub's default 3-line diff context cannot reveal a multi-line
  // construct that opens further above a hunk than that window reaches.
  // Resetting to "no open quote" at the hunk boundary -- instead of
  // deriving it from the complete head file -- would make the closing
  // backtick below look like a fresh opener and mask the real suppression
  // comment that follows it.
  const fullFile = [
    'package main',
    '',
    'var tpl = `line1',
    'line2',
    'line3',
    'line4',
    'tail`; //' + 'eslint-disable-line rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard',
    '',
  ].join('\n');
  const patch = [
    '@@ -5,3 +5,3 @@',
    ' line3',
    ' line4',
    '-tail`;',
    '+tail`; //' + 'eslint-disable-line rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard',
    '',
  ].join('\n');
  const harness = makeHarness({
    files: [
      {
        filename: 'main.js',
        status: 'modified',
        patch,
      },
    ],
    fullFileContents: { 'main.js': fullFile },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Location: `main\.js:7`/);
});

test('recognizes a marker on the line after an ordinary comment containing an apostrophe', async () => {
  // An apostrophe inside a genuine line comment (e.g. "don't") is comment
  // prose, not code; it must not be treated as opening a string that
  // leaks into the next added line and masks a real suppression comment
  // there, the same way a real unterminated string legitimately would.
  const patch = [
    '@@ -0,0 +1,2 @@',
    "+\t// don't use this path",
    '+\t_ = 1 //' + 'nolint:staticcheck // rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard',
    '',
  ].join('\n');
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'added',
        patch,
      },
    ],
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Location: `main\.go:2`/);
});

test('ignores marker-shaped example text quoted inside an ordinary comment', async () => {
  // Stopping quote tracking at a genuine comment delimiter must not stop
  // *masking* for the rest of that same line: a well-formed quoted span
  // later in the very same comment (e.g. documentation quoting an example
  // marker in backticks) still needs its interior masked, or the example
  // text is indistinguishable from a real suppression. Only the *carry
  // into the next line* should discard a comment's dangling quote state,
  // not the comment's own remaining content.
  const line = '\t// e.g. `"Use ' + '//nolint' + ' to suppress"`. Blanking out the region.';
  const patch = ['@@ -0,0 +1,1 @@', '+' + line, ''].join('\n');
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'added',
        patch,
      },
    ],
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 0);
});

test('closes tracking issues for suppressions that disappeared from the pull diff', async () => {
  const staleFingerprint = testables.fingerprintFor('main.go', trackedLine('nolint:staticcheck'), 1);
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'modified',
        patch: [
          '@@ -1,5 +1,4 @@',
          ' package main',
          ' ',
          ' func main() {',
          `-${trackedLine('nolint:staticcheck')}`,
          ' }',
          '',
        ].join('\n'),
      },
    ],
    searchItems: ({ input }) => {
      if (!input.q.includes('lopper-inline-suppression-pr:')) {
        return [];
      }
      return [
        {
          number: 99,
          body: `<!-- lopper-inline-suppression:${staleFingerprint} -->\n<!-- lopper-inline-suppression-pr:42 -->`,
          user: { login: 'github-actions[bot]', type: 'Bot' },
        },
      ];
    },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 0);
  assert.equal(harness.calls.updated.length, 1);
  assert.equal(harness.calls.updated[0].issue_number, 99);
  assert.equal(harness.calls.updated[0].state, 'closed');
  assert.match(harness.calls.infos.join('\n'), /Closed inline suppression tracking issue #99; the suppression no longer appears in pull request #42/);
});

test('does not close a tracking issue whose suppression is still present in the pull diff', async () => {
  const currentFingerprint = testables.fingerprintFor('main.go', trackedLine('nolint:staticcheck'), 1);
  const harness = makeHarness({
    searchItems: ({ input }) => {
      if (!input.q.includes('lopper-inline-suppression-pr:')) {
        return [];
      }
      return [
        {
          number: 55,
          body: `<!-- lopper-inline-suppression:${currentFingerprint} -->\n<!-- lopper-inline-suppression-pr:42 -->`,
          user: { login: 'github-actions[bot]', type: 'Bot' },
        },
      ];
    },
  });

  await trackInlineSuppressions(harness.args);

  const closeCalls = harness.calls.updated.filter((call) => call.state === 'closed');
  assert.equal(closeCalls.length, 0);
});

test('closes all tracking issues when a pull request closes without merging', async () => {
  const fingerprintA = testables.fingerprintFor('main.go', trackedLine('nolint:staticcheck'), 1);
  const fingerprintB = testables.fingerprintFor('other.go', trackedLine('nosec G404'), 1);
  const harness = makeHarness({
    action: 'closed',
    pull: { merged: false },
    searchItems: ({ input }) => {
      if (!input.q.includes('lopper-inline-suppression-pr:')) {
        return [];
      }
      return [
        {
          number: 61,
          body: `<!-- lopper-inline-suppression:${fingerprintA} -->\n<!-- lopper-inline-suppression-pr:42 -->`,
          user: { login: 'github-actions[bot]', type: 'Bot' },
        },
        {
          number: 62,
          body: `<!-- lopper-inline-suppression:${fingerprintB} -->\n<!-- lopper-inline-suppression-pr:42 -->`,
          user: { login: 'github-actions[bot]', type: 'Bot' },
        },
      ];
    },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 0);
  // A closed-without-merging pull request never had its diff recomputed --
  // recomputeSuppressionRecords would reject a non-open pull outright, and
  // cleanup does not need it.
  assert.equal(harness.calls.gets.length, 0);
  assert.equal(harness.calls.updated.length, 2);
  const closedNumbers = harness.calls.updated.map((call) => call.issue_number).sort();
  assert.deepEqual(closedNumbers, [61, 62]);
  for (const call of harness.calls.updated) {
    assert.equal(call.state, 'closed');
    assert.equal(call.state_reason, 'not_planned');
  }
  assert.match(harness.calls.infos.join('\n'), /Closed inline suppression tracking issue #61; pull request #42 closed without merging\./);
  assert.match(harness.calls.infos.join('\n'), /Closed inline suppression tracking issue #62; pull request #42 closed without merging\./);
});

test('stops later tracking issue closes when an earlier close fails', async () => {
  const harness = makeHarness({
    action: 'closed',
    pull: { merged: false },
    searchItems: () => [61, 62].map((number) => ({
      number,
      body: '<!-- lopper-inline-suppression-pr:42 -->',
      user: { login: 'github-actions[bot]', type: 'Bot' },
    })),
  });
  const firstCloseStarted = Promise.withResolvers();
  const firstCloseFinished = Promise.withResolvers();
  harness.args.github.rest.issues.update = (input) => {
    harness.calls.updated.push(input);
    firstCloseStarted.resolve();
    return firstCloseFinished.promise;
  };
  const failure = new Error('close failed');
  const rejected = assert.rejects(trackInlineSuppressions(harness.args), failure);
  await firstCloseStarted.promise;
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(harness.calls.updated.map((call) => call.issue_number), [61]);
  firstCloseFinished.reject(failure);
  await rejected;
  assert.deepEqual(harness.calls.updated.map((call) => call.issue_number), [61]);
  assert.deepEqual(harness.calls.infos, []);
});

test('stops later records when an earlier tracking issue cannot be published', async () => {
  const harness = makeHarness({
    files: ['first.go', 'second.go'].map((filename) => ({
      filename,
      status: 'added',
      patch: patchFor(trackedLine()),
    })),
  });
  const firstCreateStarted = Promise.withResolvers();
  const firstCreateFinished = Promise.withResolvers();
  harness.args.github.rest.issues.create = (input) => {
    harness.calls.created.push(input);
    firstCreateStarted.resolve();
    return firstCreateFinished.promise;
  };
  const failure = new Error('create failed');
  const rejected = assert.rejects(trackInlineSuppressions(harness.args), failure);
  await firstCreateStarted.promise;
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].title, /first\.go/);
  firstCreateFinished.reject(failure);
  await rejected;
  assert.equal(harness.calls.created.length, 1);
  assert.deepEqual(harness.calls.infos, []);
});

test('leaves tracking issues open when a pull request closes because it merged', async () => {
  const fingerprint = testables.fingerprintFor('main.go', trackedLine('nolint:staticcheck'), 1);
  const harness = makeHarness({
    action: 'closed',
    pull: { merged: true },
    searchItems: ({ input }) => {
      if (!input.q.includes('lopper-inline-suppression-pr:')) {
        return [];
      }
      return [
        {
          number: 71,
          body: `<!-- lopper-inline-suppression:${fingerprint} -->\n<!-- lopper-inline-suppression-pr:42 -->`,
          user: { login: 'github-actions[bot]', type: 'Bot' },
        },
      ];
    },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 0);
  assert.equal(harness.calls.updated.length, 0);
  assert.equal(harness.calls.gets.length, 0);
  assert.equal(harness.calls.searches.length, 0);
  assert.match(harness.calls.infos.join('\n'), /Pull request #42 merged; its inline suppression tracking issues remain open\./);
});

test('rejects stale event payloads before reading pull file diffs', async () => {
  const harness = makeHarness({ currentHeadSHA: 'new-head-sha' });

  await assert.rejects(
    () => trackInlineSuppressions(harness.args),
    {
      name: 'RangeError',
      message: /head changed from event SHA head-sha to new-head-sha.*refusing to use stale inline suppression diff records/,
    },
  );
  assert.equal(harness.calls.paginated, 0);
  assert.equal(harness.calls.created.length, 0);
});

test('rejects a base branch that advanced past the event before reading pull file diffs', async () => {
  const harness = makeHarness({ currentBaseSHA: 'new-base-sha' });

  await assert.rejects(
    () => trackInlineSuppressions(harness.args),
    {
      name: 'RangeError',
      message: /base changed from event SHA base-sha to new-base-sha.*refusing to use a diff computed against a different base/,
    },
  );
  assert.equal(harness.calls.paginated, 0);
  assert.equal(harness.calls.created.length, 0);
});

function makeRenamedOrCopiedHarness(status, filename, extra = {}) {
  return makeHarness({
    files: [
      {
        filename,
        previous_filename: 'main.go',
        status,
        ...extra,
      },
    ],
  });
}

test('scans renamed source files for tracked suppressions', async () => {
  const harness = makeRenamedOrCopiedHarness('renamed', 'renamed.go', { patch: patchFor(trackedLine('nosec G404')) });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.equal(harness.calls.created[0].title, 'ci: track inline suppression in renamed.go:4');
});

test('skips patchless pure source renames', async () => {
  const harness = makeRenamedOrCopiedHarness('renamed', 'renamed.go', { additions: 0, deletions: 0 });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 0);
  assert.deepEqual(harness.calls.infos, ['No inline suppression records were produced.']);
});

test('scans copied source files for tracked suppressions', async () => {
  // GitHub's own copy detection reports status "copied" for a file it
  // recognizes as a copy of another; that new path introduces another
  // live occurrence of any suppression in the copied content and must be
  // tracked under its own fingerprint, not silently skipped.
  const harness = makeRenamedOrCopiedHarness('copied', 'copy.go', { patch: patchFor(trackedLine('nosec G404')) });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.equal(harness.calls.created[0].title, 'ci: track inline suppression in copy.go:4');
});

test('fails closed on a patchless copy instead of silently skipping it', async () => {
  // Unlike a pure rename (same occurrence, just moved -- safe to skip
  // when patchless), a copy with byte-identical content still introduces
  // a genuinely new occurrence at a new path; if GitHub omits the patch
  // (e.g. because the content already exists elsewhere), there is no
  // record-scoped way to safely skip it, so this must fail closed.
  const harness = makeRenamedOrCopiedHarness('copied', 'copy.go', { additions: 0, deletions: 0 });

  await assert.rejects(
    () => trackInlineSuppressions(harness.args),
    {
      name: 'TypeError',
      message: /Inline suppression diff patch is unavailable for copy\.go/,
    },
  );
  assert.equal(harness.calls.created.length, 0);
});

test('tracks repeated identical suppressions with distinct fingerprints', async () => {
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'added',
        patch: [
          '@@ -0,0 +1,6 @@',
          '+package main',
          '+',
          '+func main() {',
          `+${trackedLine('nolint:staticcheck')}`,
          `+${trackedLine('nolint:staticcheck')}`,
          '+}',
          '',
        ].join('\n'),
      },
    ],
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 2);
  const markers = harness.calls.created.map((created) => created.body.match(/lopper-inline-suppression:([0-9a-f]+)/)?.[1]);
  assert.equal(new Set(markers).size, 2);
  assert.match(harness.calls.created[0].body, /Location: `main\.go:4`/);
  assert.match(harness.calls.created[1].body, /Location: `main\.go:5`/);
});

test('counts pre-existing identical suppressions before assigning new fingerprints', async () => {
  const existingFingerprint = testables.fingerprintFor('main.go', trackedLine('nolint:staticcheck'), 1);
  const newFingerprint = testables.fingerprintFor('main.go', trackedLine('nolint:staticcheck'), 2);
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'modified',
        patch: [
          '@@ -1,5 +1,6 @@',
          ' package main',
          ' ',
          ' func main() {',
          ` ${trackedLine('nolint:staticcheck')}`,
          `+${trackedLine('nolint:staticcheck')}`,
          ' }',
          '',
        ].join('\n'),
      },
    ],
    searchItems: ({ marker }) => {
      if (marker === `lopper-inline-suppression:${existingFingerprint}`) {
        return [
          {
            number: 77,
            body: `<!-- ${marker} -->\n\n## Inline analysis suppression tracking`,
            user: { login: 'github-actions[bot]', type: 'Bot' },
          },
        ];
      }
      return [];
    },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.updated.length, 0);
  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, new RegExp(`lopper-inline-suppression:${newFingerprint}`));
  assert.match(harness.calls.created[0].body, /Location: `main\.go:5`/);
});

test('ignores forged artifact-shaped data because only pull files are read', async () => {
  const harness = makeHarness({
    files: [
      {
        filename: 'README.md',
        status: 'modified',
        patch: '@@ -1 +1 @@\n-doc\n+doc\n',
      },
    ],
    pull: {
      artifact: {
        suppressions: [
          {
            file: 'evil.go',
            content: trackedLine(),
          },
        ],
      },
    },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 0);
  assert.deepEqual(harness.calls.infos, ['No inline suppression records were produced.']);
});

test('fails closed when GitHub omits a changed file patch', async () => {
  const harness = makeHarness({
    files: [{ filename: 'main.go', status: 'modified' }],
  });

  await assert.rejects(
    () => trackInlineSuppressions(harness.args),
    {
      name: 'TypeError',
      message: /diff patch is unavailable.*refusing to publish tracking mutations/,
    },
  );
  assert.equal(harness.calls.created.length, 0);
});

const patchlessHeadSHA = 'a'.repeat(40);
const patchlessBlobSHA = 'b'.repeat(40);
const patchlessFilename = 'main.go';
const patchlessText = 'package main\n\nconst answer = 42\n';

function makeVerifiedPatchlessHarness(options = {}) {
  const bytes = options.bytes ?? Buffer.from(patchlessText);
  const harness = makeHarness({
    pull: { head: { sha: patchlessHeadSHA } },
    files: options.files ?? [{ filename: patchlessFilename, status: 'modified', sha: patchlessBlobSHA }],
  });
  const { github } = harness.args;
  const metadata = { encoding: 'base64', content: bytes.toString('base64') + '\n', sha: patchlessBlobSHA, size: bytes.length };
  const reads = [];
  github.rest.repos.getContent = async (input) => {
    reads.push({ path: input.path, ref: input.ref });
    return { data: { ...metadata, type: 'file', path: patchlessFilename, ...options.contents } };
  };
  github.rest.git.getBlob = async (input) => {
    reads.push({ sha: input.file_sha });
    return { data: { ...metadata, ...options.blob } };
  };
  return { ...harness, reads };
}

test('accepts a missing patch with complete marker-free bytes at the exact head', async () => {
  const harness = makeVerifiedPatchlessHarness();

  await trackInlineSuppressions(harness.args);

  assert.deepEqual(harness.reads, [{ path: patchlessFilename, ref: patchlessHeadSHA }, { sha: patchlessBlobSHA }]);
  assert.equal(harness.calls.gets.length, 3);
  assert.deepEqual(harness.calls.infos, ['No inline suppression records were produced.']);
  assert.deepEqual(harness.calls.created, []);
  assert.deepEqual(harness.calls.updated, []);
});

test('rejects invalid or nonempty marker evidence for an omitted patch', async (t) => {
  const cases = {
    'marker in complete source': { bytes: Buffer.from('package main\n\nfunc main() {\n' + trackedLine() + '\n}\n') },
    'wrong head path': { contents: { path: 'other.go' } },
    'wrong head blob': { contents: { sha: 'c'.repeat(40) } },
    'wrong blob API identity': { blob: { sha: 'c'.repeat(40) } },
    'same-size disagreement': { blob: { content: Buffer.from(patchlessText.replace('42', '43')).toString('base64') } },
    'truncated contents': { contents: { size: 500 } },
    'truncated blob': { blob: { content: '' } },
    'unsupported size': { contents: { size: 512 * 1024 + 1 } },
    'missing size': { contents: { size: undefined } },
    'unsupported encoding': { contents: { encoding: 'none' } },
    'noncanonical encoding': { contents: { content: Buffer.from(patchlessText).toString('base64') + '!' } },
    'invalid UTF-8': { bytes: Buffer.from([0xff]) },
    'NUL byte': { bytes: Buffer.from([0]) },
  };
  for (const [name, options] of Object.entries(cases)) {
    await t.test(name, async () => {
      const harness = makeVerifiedPatchlessHarness(options);
      await assert.rejects(() => trackInlineSuppressions(harness.args), /marker-free head evidence could not be verified/);
      assert.deepEqual(harness.calls.created, []);
      assert.deepEqual(harness.calls.updated, []);
      assert.deepEqual(harness.calls.searches, []);
    });
  }
});

test('bounds missing patch requests and rechecks the pull before mutations', async () => {
  const excessive = makeVerifiedPatchlessHarness({ files: Array.from({ length: 17 }, (_, index) => ({
    filename: `file-${index}.go`, status: 'modified', sha: patchlessBlobSHA,
  })) });
  await assert.rejects(() => trackInlineSuppressions(excessive.args), /16-file missing patch verification limit/);
  assert.deepEqual(excessive.reads, []);

  const stale = makeVerifiedPatchlessHarness();
  const { pulls } = stale.args.github.rest;
  const fetch = pulls.get;
  pulls.get = async (input) => {
    const response = await fetch(input);
    if (stale.reads.length > 0) {
      return { data: { ...response.data, head: { sha: 'c'.repeat(40) } } };
    }
    return response;
  };
  await assert.rejects(() => trackInlineSuppressions(stale.args), /head changed from event SHA/);
  assert.deepEqual(stale.calls.searches, []);
  assert.deepEqual(stale.calls.created, []);
  assert.deepEqual(stale.calls.updated, []);
});

test('fails closed when a trusted diff hunk is malformed', async () => {
  const harness = makeHarness({
    files: [{ filename: 'main.go', status: 'modified', patch: '@@ malformed @@\n+' + trackedLine() }],
  });

  await assert.rejects(
    () => trackInlineSuppressions(harness.args),
    {
      name: 'SyntaxError',
      message: /Unable to parse inline suppression diff hunk for main\.go/,
    },
  );
  assert.equal(harness.calls.created.length, 0);
});

test('fails closed when a pull file patch is truncated', async () => {
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'modified',
        additions: 5,
        deletions: 0,
        patch: '@@ -0,0 +1,1 @@\n+package main\n',
      },
    ],
  });

  await assert.rejects(
    () => trackInlineSuppressions(harness.args),
    {
      name: 'RangeError',
      message: /diff patch for main\.go is incomplete or truncated.*refusing to publish tracking mutations/,
    },
  );
  assert.equal(harness.calls.created.length, 0);
});

test('fails closed when a pull file patch is present but additions/deletions are missing', async () => {
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'modified',
        // additions/deletions explicitly unset: without a trustworthy
        // line-count baseline from GitHub, a truncated patch cannot be
        // distinguished from a complete one, so this must fail closed
        // rather than silently skip the completeness check.
        additions: undefined,
        deletions: undefined,
        patch: '@@ -0,0 +1,1 @@\n+package main\n',
      },
    ],
  });

  await assert.rejects(
    () => trackInlineSuppressions(harness.args),
    {
      name: 'RangeError',
      message: /diff patch for main\.go is incomplete or truncated.*refusing to publish tracking mutations/,
    },
  );
  assert.equal(harness.calls.created.length, 0);
});

test('fails closed when pagination does not match the authoritative file count', async () => {
  const harness = makeHarness({ changedFiles: 2 });

  await assert.rejects(
    () => trackInlineSuppressions(harness.args),
    {
      name: 'RangeError',
      message: /saw 1 changed files but GitHub reports 2.*refusing to publish tracking mutations/,
    },
  );
  assert.equal(harness.calls.created.length, 0);
});

test('fails closed above the GitHub 3000-file pull diff boundary', async () => {
  const harness = makeHarness({ changedFiles: testables.MAX_CHANGED_FILES + 1, files: [] });

  await assert.rejects(
    () => trackInlineSuppressions(harness.args),
    {
      name: 'RangeError',
      message: /exceeds the 3000-file trusted diff limit.*refusing to publish tracking mutations/,
    },
  );
  assert.equal(harness.calls.created.length, 0);
});

test('stops fetching occurrences and later files once the record limit is reached', async () => {
  // An untrusted PR that adds far more than MAX_RECORDS properly annotated
  // marker lines must not force one Contents/Blob API call per marker
  // before the limit is enforced -- that could exhaust the write-token
  // workflow's API quota or its job timeout instead of failing promptly.
  const lineCount = testables.MAX_RECORDS + 50;
  const lines = [];
  for (let index = 0; index < lineCount; index += 1) {
    lines.push(`\t_ = ${index} //nolint:staticcheck // rationale=temporary scanner false positive; owner=@security; remove-when=analyzer handles generated guard`);
  }
  const patch = `@@ -0,0 +1,${lineCount + 4} @@\n+package main\n+\n+func main() {\n${lines.map((line) => `+${line}`).join('\n')}\n+}\n`;
  const harness = makeHarness({
    files: [
      {
        filename: 'main.go',
        status: 'added',
        patch,
      },
      {
        filename: 'later.go',
        status: 'added',
        patch: patchFor(trackedLine()),
      },
    ],
  });

  await assert.rejects(
    () => trackInlineSuppressions(harness.args),
    {
      name: 'RangeError',
      message: new RegExp(`exceed the ${testables.MAX_RECORDS}-record publication limit`),
    },
  );
  assert.equal(harness.calls.created.length, 0);
  assert.equal(harness.calls.contentFetches, 1);
});

test('skips the head-content fetch entirely for files with no possible marker', async () => {
  // A PR with many changed source files, none of which contain any
  // marker-shaped text, must not pay for a Contents/Blob API fetch on
  // every one of them regardless -- up to the 3000-file trusted diff
  // limit, that could exhaust the workflow's API quota or job timeout
  // before publishing anything.
  const files = [];
  for (let index = 0; index < 20; index += 1) {
    files.push({
      filename: `pkg/file${index}.go`,
      status: 'added',
      patch: `@@ -0,0 +1,3 @@\n+package main\n+\n+func f${index}() { _ = ${index} }\n`,
    });
  }
  const harness = makeHarness({ files });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 0);
  assert.equal(harness.calls.contentFetches ?? 0, 0);
});

test('rejects path traversal before issue mutation', async () => {
  const harness = makeHarness({
    files: [
      {
        filename: '../main.go',
        status: 'added',
        patch: patchFor(trackedLine()),
      },
    ],
  });

  await assert.rejects(() => trackInlineSuppressions(harness.args), {
    name: 'TypeError',
    message: /Invalid inline suppression file path/,
  });
  assert.equal(harness.calls.created.length, 0);
});

test('ignores suppression-shaped text inside ANSI-C quotes', () => {
  assert.equal(testables.hasInlineSuppressionMarker("value=$'literal\\';#nolint'", 'build.bash'), false);
});

test('preserves ASCII hunk coordinates with omitted and zero counts', () => {
  for (const [header, expected] of [
    ['@@ -7 +12 @@ function context', 12],
    ['@@ -0,0 +1,1 @@', 1],
    ['@@ -12,1 +0,0 @@', 0],
    ['@@ -007,02 +012,03 @@', 12],
    ['@@ -100,20 +200,30 @@', 200],
  ]) {
    assert.equal(testables.parseHunkStart(header, 'main.go'), expected, header);
  }
  for (const header of [
    '@@ -٧,1 +12,1 @@',
    '@@ -7,١ +12,1 @@',
    '@@ -7,1 +١٢,1 @@',
    '@@ -7,1 +12,١ @@',
    '@@ -7,1 +12x,1 @@',
  ]) {
    assert.throws(() => testables.parseHunkStart(header, 'main.go'), {
      name: 'SyntaxError',
      message: 'Unable to parse inline suppression diff hunk for main.go.',
    }, header);
  }
});

test('preserves mixed-hunk scan state, locations and full-file occurrence ordinals', async () => {
  const marker = '// nolint rationale=temporary scanner false positive; owner=@security; remove-when=parser fixed';
  const headLines = [
    'const sample = `',
    marker,
    '`;',
    'const a = 1;',
    marker,
    marker,
    'const b = 2;',
    'const v3 = 3;',
    'const v4 = 4;',
    'const v5 = 5;',
    'const v6 = 6;',
    'const v7 = 7;',
    'const v8 = 8;',
    'const v9 = 9;',
    'const v10 = 10;',
    'const v11 = 11;',
    'const v12 = 12;',
    'const v13 = 13;',
    marker,
    'const v14 = 14;',
    'const v15 = 15;',
  ];
  const patch = [
    '@@ -1,7 +1,9 @@',
    ' const sample = `',
    `+${marker}`,
    ' `;',
    ' const a = 1;',
    ` ${marker}`,
    `+${marker}`,
    ' const b = 2;',
    ' const v3 = 3;',
    ' const v4 = 4;',
    '@@ -14,5 +16,6 @@ const v10 = 10;',
    ' const v11 = 11;',
    ' const v12 = 12;',
    ' const v13 = 13;',
    `+${marker}`,
    ' const v14 = 14;',
    ' const v15 = 15;',
  ].join('\n');
  const harness = makeHarness({
    files: [{ filename: 'main.js', status: 'modified', patch }],
    fullFileContents: { 'main.js': headLines.join('\n') },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.contentFetches, 1);
  assert.equal(harness.calls.updated.length, 0);
  assert.equal(harness.calls.created.length, 2);
  for (const [index, line, occurrence] of [[0, 6, 3], [1, 19, 4]]) {
    const body = harness.calls.created[index].body;
    assert.ok(body.startsWith(`<!-- lopper-inline-suppression:${testables.fingerprintFor('main.js', marker, occurrence)} -->\n`));
    assert.ok(body.includes(`Location: \`main.js:${line}\``));
    assert.ok(body.includes(`Source: https://github.com/octo/lopper/blob/head-sha/main.js#L${line}`));
    assert.ok(body.includes('Owner: @security'));
    assert.ok(body.includes(`Source line:\n\n\`\`\`text\n${marker}\n\`\`\``));
  }
});

test('preserves first lowercase fingerprint extraction during reconciliation', async () => {
  const current = testables.fingerprintFor('main.go', trackedLine());
  const first = 'a'.repeat(64);
  const second = 'b'.repeat(64);
  const headers = [
    `<!-- lopper-inline-suppression:${first} -->`,
    `<!-- lopper-inline-suppression:${second} -->`,
    `<!-- lopper-inline-suppression:${'c'.repeat(63)} -->`,
    `<!-- lopper-inline-suppression:${'D'.repeat(64)} -->`,
    '<!-- no fingerprint -->',
  ];
  const harness = makeHarness({
    searchItems: ({ input }) => {
      if (input.q.includes(`lopper-inline-suppression:${current}`)) {
        return [];
      }
      return [
        {
          number: 199,
          body: `<!-- lopper-inline-suppression:${current} -->\n<!-- lopper-inline-suppression-pr:42 -->\n<!-- lopper-inline-suppression:${second} -->`,
          user: { login: 'github-actions[bot]', type: 'Bot' },
        },
        ...headers.map((header, index) => ({
          number: 200 + index,
          body: `${header}\n<!-- lopper-inline-suppression-pr:42 -->`,
          user: { login: 'github-actions[bot]', type: 'Bot' },
        })),
      ];
    },
  });

  await trackInlineSuppressions(harness.args);

  assert.deepEqual(harness.calls.updated.map((input) => input.issue_number), [200, 201]);
  for (const update of harness.calls.updated) {
    assert.equal(update.state, 'closed');
    assert.equal(update.state_reason, 'not_planned');
  }
  assert.equal(harness.calls.created.length, 1);
});
