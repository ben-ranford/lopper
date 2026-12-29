// Qualification only: compare the official pinned Prism JS package's AST
// positions with its native Ruby counterpart. The production decoder needs
// only authoritative comment positions and does not deserialize the AST.
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { resolve, join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { spawnSync } from 'node:child_process';

const root = resolve(process.argv[2]);
const manifest = {
  'src/index.js': '336e44e05c093d6946d0da786e8b9ec6e2c5a8a2c49d196d9954b5873dbdc96c',
  'src/parsePrism.js': 'bea098199d8cae5fd9b3337bba1abf43c1c514761c1ea08d6970f2e3026b4a59',
  'src/deserialize.js': 'd766e7904b711bd5292a44875ac5ad86c8ca8a91f49dbd44843b4b0fc6a86ae3',
  'src/nodes.js': 'b1d47c8259e43d876106123e3fe2fd285cd152feff9fdbb476f63e9d82b093e9',
  'src/visitor.js': 'e8a5961f87f64cb31002443ed34cdb082a78b45cdbb1258003d8dd5daa86edc0',
  'src/prism.wasm': '91bca0368f95850975819921a8f1a74c7ec4891545e1e3061b25055d2fd30fd5',
};
for (const [file, hash] of Object.entries(manifest)) {
  assert.equal(createHash('sha256').update(readFileSync(join(root, file))).digest('hex'), hash, file);
}
const { loadPrism } = await import(pathToFileURL(join(root, 'src/index.js')));
const parse = await loadPrism();
const corpus = JSON.parse(readFileSync(new URL('testdata/ruby_native/corpus.json', import.meta.url), 'utf8'));
const selected = /(?:PatternNode|MatchPredicateNode|MatchRequiredNode|LocalVariableTargetNode|LocalVariableReadNode|LocalVariableWriteNode|StringNode|RegularExpressionNode|XStringNode|SymbolNode)$/;
const nativeScript = [
  'STDIN.binmode; STDOUT.binmode; source = STDIN.read.force_encoding("UTF-8")',
  'r = Prism.parse(source, version: "4.0")',
  'abort "reference unavailable" unless r.success? && Prism::VERSION == "1.8.2"',
  'positions = []; stack = [r.value]',
  'while n = stack.pop',
  '  name = n.class.name.split("::").last',
  String.raw`  if name.match?(/(?:PatternNode|MatchPredicateNode|MatchRequiredNode|LocalVariableTargetNode|LocalVariableReadNode|LocalVariableWriteNode|StringNode|RegularExpressionNode|XStringNode|SymbolNode)\z/)`,
  '    positions << [name, n.location.start_offset, n.location.length]',
  '  end',
  '  stack.concat(n.child_nodes.compact.reverse)',
  'end',
  'puts JSON.generate(positions)',
].join('\n');
let positions = 0;
for (const fixture of corpus.fixtures) {
  const bytes = Buffer.from(fixture.sourceBase64, 'base64');
  assert.equal(createHash('sha256').update(bytes).digest('hex'), fixture.sha256, fixture.file);
  const source = bytes.toString('utf8');
  const result = parse(source, { version: '4.0' });
  assert.equal(result.errors.length, 0, fixture.file);
  const nodes = [];
  const stack = [result.value];
  let node;
  while ((node = stack.pop())) {
    const name = node.constructor.name;
    if (selected.test(name)) nodes.push([name, node.location.startOffset, node.location.length]);
    // Upstream 1.8.2 compactChildNodes drops some child arrays.
    stack.push(...node.childNodes().filter(Boolean).reverse());
  }
  const reference = spawnSync('/opt/hostedtoolcache/Ruby/4.0.10/x64/bin/ruby', ['-rprism', '-rjson', '-e', nativeScript], {
    input: source, encoding: 'utf8', timeout: 10000, maxBuffer: 1024 * 1024,
  });
  assert.equal(reference.status, 0, fixture.file + ': native reference failed');
  assert.deepEqual(nodes, JSON.parse(reference.stdout), fixture.file);
  positions += nodes.length;
}
process.stdout.write(JSON.stringify({ fixtures: corpus.fixtures.length, comparedNodeSpans: positions, backend: 'Prism 1.8.2' }) + '\n');
