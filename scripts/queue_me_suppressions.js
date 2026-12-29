'use strict';

const { TextDecoder } = require('node:util');
const { testables: tracker } = require('./inline_suppression_tracker.js');

// These bounds are policy in the trusted checkout, never candidate inputs.
const MAX_ENTRIES = 10000;
const MAX_BLOB_BYTES = 2 * 1024 * 1024;
const MAX_TOTAL_BYTES = 32 * 1024 * 1024;
const MAX_BATCH_BLOBS = 50;
const MAX_BATCH_BYTES = 4 * 1024 * 1024;
const SHA = /^[a-f0-9]{40}$/;
const SHELL_FILENAME = /\.(?:ba|k|z)?sh$/i;
const utf8 = new TextDecoder('utf-8', { fatal: true });
// Ordinary Markdown/legal documents are treated as documentation. Arbitrary
// text/golden/testdata paths do not establish inert fixture provenance.
const DOCUMENT_DATA = /(?:\.md|(?:^|\/)LICENSE)$/i;
const CONFIG_NAMES = new Set(['makefile', '.env', 'pyproject.toml', 'package.json']);
const CONFIG_WORDS = ['config', 'lint', 'sonar', 'coverage', 'golangci', 'gosec'];
const EXTRA_MARKER_PATTERNS = [
  /\bshellcheck[ \t]+(?:disable|source)\b/gi,
  /\b(?:istanbul|c8|v8)[ \t]+ignore\b/gi,
  /\bnode:coverage[ \t]+(?:ignore|disable)\b/gi,
  /\bpragma[ \t]*:[ \t]*no[ \t]+branch\b/gi,
  /\b(?:pylint|swiftlint|revive)[ \t]*:[ \t]*disable\b/gi,
  /\b(?:type|pyright|lint)[ \t]*:[ \t]*(?:file-)?ignore\b/gi,
  /\b(?:ruff|flake8)[ \t]*:[ \t]*noqa\b/gi,
  /\b(?:biome|deno-lint)-ignore\b/gi,
  /\b(?:oxlint-disable|ts-nocheck|noinspection)\b/gi,
  /\bgosec[ \t]*:[ \t]*disable\b/gi,
];
const SUSPECT_PATTERNS = [
  /\bno(?:lint|sec|sonar|qa)\b/i,
  /\b(?:eslint|oxlint)-disable\b/i,
  /\beslint[ \t\r\n]+/i,
  /\bts-(?:ignore|expect-error|nocheck)\b/i,
  /\bcoverage[ \t]*:[ \t]*ignore\b/i,
  /\bpragma[ \t]*:[ \t]*no[ \t]+(?:cover|branch)\b/i,
  /\bpragma[ \t]*warning[ \t]+disable\b/i,
  /\bpragma[ \t]*(?:GCC|clang)[ \t]+diagnostic[ \t]+ignored\b/i,
  /\bnullable[ \t]+disable\b/i,
  /\bSuppress(?:Warnings|Message)?\b/i,
  /#\s*(?:!\s*)?\[\s*(?:allow|expect)\s*\(/i,
];
const LINE_MARKER = ['//', 'nolint'].join('');
const BLOCK_MARKER = ['/*', 'nolint'].join('');

function hasSuspectMarker(content) {
  return SUSPECT_PATTERNS.some((pattern) => pattern.test(content)) ||
    EXTRA_MARKER_PATTERNS.some((pattern) => content.search(pattern) !== -1);
}

function isConfigFile(path) {
  const name = path.split('/').at(-1).toLowerCase();
  return CONFIG_NAMES.has(name) || /^\.[^/]+rc(?:\.[^/]+)?$/.test(name) ||
    CONFIG_WORDS.some((word) => name.includes(word));
}

function hold(message) {
  const error = new Error(`Suppression audit held: ${message}`);
  error.queuePauseMessage = error.message;
  throw error;
}

function validPath(path) {
  return typeof path === 'string' && path.length > 0 && Buffer.byteLength(path) <= 1024 &&
    !/[\x00-\x1f\x7f\\]/.test(path) && !path.split('/').some((part) => !part || part === '.' || part === '..');
}

function assertSHA(sha, label) {
  if (!SHA.test(sha ?? '')) hold(`missing or malformed ${label} SHA`);
}

function validateTreeEntry(entry, entries) {
  if (!validPath(entry.path) || entries.has(entry.path)) hold('malformed or duplicate Git tree path');
  assertSHA(entry.sha, `tree entry ${entry.path}`);
  const regular = entry.type === 'blob' && ['100644', '100755'].includes(entry.mode);
  const directory = entry.type === 'tree' && entry.mode === '040000';
  if (!regular && !directory) hold(`unsupported Git object ${entry.path} (${entry.mode}); symlinks/submodules cannot be audited`);
  if (regular && (!Number.isSafeInteger(entry.size) || entry.size < 0 || entry.size > MAX_BLOB_BYTES)) {
    hold(`missing size or oversized blob ${entry.path}`);
  }
}

function validateTreeParents(entries) {
  for (const path of entries.keys()) {
    const parts = path.split('/');
    while (parts.length > 1) {
      parts.pop();
      if (entries.get(parts.join('/'))?.type !== 'tree') hold(`missing parent tree for ${path}`);
    }
  }
}

function validateTree(data, treeSHA) {
  if (data?.sha !== treeSHA || data.truncated !== false || !Array.isArray(data.tree)) {
    hold('complete exact-head Git tree is unavailable or truncated');
  }
  if (data.tree.length > MAX_ENTRIES) hold(`tree exceeds ${MAX_ENTRIES} entries`);
  const entries = new Map();
  let bytes = 0;
  for (const entry of data.tree) {
    validateTreeEntry(entry, entries);
    if (entry.type === 'blob') bytes += entry.size;
    entries.set(entry.path, entry);
  }
  if (bytes > MAX_TOTAL_BYTES) hold(`tree exceeds ${MAX_TOTAL_BYTES} content bytes`);
  validateTreeParents(entries);
  return entries;
}

function blobBatches(entries) {
  const unique = new Map(entries.filter((entry) => entry.type === 'blob').map((entry) => [entry.sha, entry]));
  const batches = [];
  let batch = [];
  let bytes = 0;
  for (const entry of unique.values()) {
    if (batch.length && (batch.length >= MAX_BATCH_BLOBS || bytes + entry.size > MAX_BATCH_BYTES)) {
      batches.push(batch);
      batch = [];
      bytes = 0;
    }
    batch.push(entry);
    bytes += entry.size;
  }
  if (batch.length) batches.push(batch);
  return batches;
}

function blobQuery(batch) {
  const fields = batch.map((entry, index) => `b${index}: object(oid: "${entry.sha}") {
    __typename ... on Blob { oid byteSize isBinary isTruncated text }
  }`).join('\n');
  return `query($owner: String!, $repo: String!) {
    repository(owner: $owner, name: $repo) { nameWithOwner ${fields} }
  }`;
}

function assertBlob(blob, entry) {
  if (blob?.__typename !== 'Blob' || blob.oid !== entry.sha || blob.byteSize !== entry.size) {
    hold(`missing or mismatched immutable blob ${entry.path}`);
  }
  if (blob.isTruncated !== false || typeof blob.isBinary !== 'boolean') {
    hold(`truncated or indeterminate blob ${entry.path}`);
  }
}

function textBlobBody(blob, entry) {
  if (typeof blob.text !== 'string') hold(`missing text for immutable blob ${entry.path}`);
  const body = Buffer.from(blob.text, 'utf8');
  if (body.length !== entry.size || utf8.decode(body) !== blob.text) {
    return undefined;
  }
  return body;
}

async function restBlobBody({ github, owner, repo, entry }) {
  const { data } = await github.rest.git.getBlob({ owner, repo, file_sha: entry.sha });
  if (data?.sha !== entry.sha || data.size !== entry.size || data.encoding !== 'base64' || typeof data.content !== 'string') {
    hold(`missing or mismatched REST blob ${entry.path}`);
  }
  if (data.content.length > MAX_BLOB_BYTES * 2) hold(`oversized REST blob response ${entry.path}`);
  const encoded = data.content.replaceAll('\r', '').replaceAll('\n', '');
  const body = Buffer.from(encoded, 'base64');
  if (body.length !== entry.size || body.toString('base64') !== encoded) hold(`invalid REST blob encoding ${entry.path}`);
  return body;
}

async function readBlobBody({ github, owner, repo, entry, blob }) {
  assertBlob(blob, entry);
  if (blob.isBinary && blob.text !== null) hold(`inconsistent binary blob ${entry.path}`);
  if (!blob.isBinary) {
    const body = textBlobBody(blob, entry);
    if (body !== undefined) return { body, apiRequests: 0 };
  }
  // Binary data and transformed text require the immutable base64 representation.
  const body = await restBlobBody({ github, owner, repo, entry });
  return { body, apiRequests: 1 };
}

async function fetchBlobs({ github, owner, repo, entries }) {
  const bodies = new Map();
  let apiRequests = 0;
  await blobBatches([...entries.values()]).reduce(async (previousBatch, batch) => {
    await previousBatch;
    const response = await github.graphql(blobQuery(batch), { owner, repo });
    apiRequests += 1;
    if (response?.errors?.length || response?.repository?.nameWithOwner?.toLowerCase() !== `${owner}/${repo}`.toLowerCase()) {
      hold('missing repository or GraphQL errors while reading immutable blobs');
    }
    await batch.reduce(async (previousBlob, entry, index) => {
      await previousBlob;
      const blob = response.repository[`b${index}`];
      const read = await readBlobBody({ github, owner, repo, entry, blob });
      bodies.set(entry.sha, read.body);
      apiRequests += read.apiRequests;
    }, Promise.resolve());
  }, Promise.resolve());
  const files = [...entries.values()].filter((entry) => entry.type === 'blob').map((entry) => ({ ...entry, body: bodies.get(entry.sha) }));
  return { files, apiRequests };
}

function shellFile(path, content) {
  return SHELL_FILENAME.test(path) || path.startsWith('.githooks/') || /^#![^\n]*\b(?:ba|k|z)?sh\b/.test(content);
}

// Even well-formed shell input may be executable in the program that consumes
// it. Restrict data masking to direct cat commands without a visible local declaration.
function auditShellHereDocuments(content, path) {
  const lines = tracker.splitPhysicalLines(content).map((line) => line.replace(/\r$/, ''));
  const { payload, comments, executable, incomplete } = tracker.scanShellHereDocuments(lines, undefined, path);
  if (incomplete) hold('unterminated or unsupported heredoc containing audit input');
  const ambiguous = [];
  for (const [index, kind] of payload) {
    if (kind === 'ambiguous' && hasSuspectMarker(lines[index])) ambiguous.push(index + 1);
    if (kind === 'executable') lines[index] = executable.get(index);
    if (kind === 'trusted' || kind === 'delimiter') {
      const comment = comments.get(index) ?? -1;
      lines[index] = comment < 0 ? '' : lines[index].slice(comment);
    }
  }
  return { prepared: lines.join('\n'), ambiguous };
}

function normalizeMarkers(content, path = '', normalizeBlockContinuation = true) {
  let normalized = /\.go$/i.test(path) ? content.replace(/#nosec\b/gi, 'NOSONAR') : content;
  for (const pattern of EXTRA_MARKER_PATTERNS) normalized = normalized.replace(pattern, 'nolint');
  normalized = normalized
    .replace(/\b(?:nolint|nosec|noqa|eslint-disable|ts-ignore|ts-expect-error)[\w-]*/gi, 'nolint')
    .replace(/@(?:[A-Za-z]+:)?(?:SuppressWarnings|SuppressMessage|Suppress)\b/g, LINE_MARKER)
    .replace(/\[(?:System\.Diagnostics\.CodeAnalysis\.)?SuppressMessage\b/g, BLOCK_MARKER)
    .replace(/#[ \t]*pragma[ \t]+warning[ \t]+disable\b/gi, LINE_MARKER)
    .replace(/#[ \t]*pragma[ \t]+(?:GCC|clang)[ \t]+diagnostic[ \t]+ignored\b/gi, LINE_MARKER)
    .replace(/#[ \t]*nullable[ \t]+disable\b/gi, LINE_MARKER)
    .replace(/#\s*(?:!\s*)?\[\s*(?:allow|expect)\s*\(/g, `${BLOCK_MARKER}(`);
  if (normalizeBlockContinuation) normalized = normalized.replace(/^([ \t]*)\*[ \t]+(?=nolint\b)/gm, '$1/* ');
  return normalized;
}

function skipSpace(content, start) {
  let cursor = start;
  while (cursor < content.length && /\s/.test(content[cursor])) cursor += 1;
  return cursor;
}

function disabledValueAt(content, start) {
  let cursor = skipSpace(content, start);
  if (content[cursor] === '[') cursor = skipSpace(content, cursor + 1);
  const value = ['"off"', "'off'", 'off', '0'].find((candidate) => content.startsWith(candidate, cursor));
  if (value === undefined) return false;
  const next = content[cursor + value.length];
  return next === undefined || /[,\s}\]]/.test(next);
}

function disabledRuleLine(content) {
  for (let cursor = 0; cursor < content.length; cursor += 1) {
    if (content[cursor] === ':' && disabledValueAt(content, cursor + 1)) {
      return content.slice(0, cursor).split('\n').length - 1;
    }
  }
  return -1;
}

function configDirective(line) {
  const key = line.split(/[=:]/, 1)[0].trim().toLowerCase();
  if (key.startsWith('sonar.') && (key.includes('exclusions') || key.startsWith('sonar.issue.ignore'))) return true;
  const patterns = [
    /\bexclude[-_](?:rules|lines|patterns)["']?[ \t]*[=:]/i,
    /\b(?:skip[-_](?:files|dirs)|disable[-_]error[-_]code)["']?[ \t]*[=:]/i,
    /\b(?:exclude|exclusions|omit|ignores?)["']?[ \t]*[=:]/i,
    /^[ \t]*disable[ \t]*[=:]/i,
    /\bGOSEC_EXCLUDE_RULES[ \t]*[?:+]?=[ \t]*\S/i,
  ];
  return patterns.some((pattern) => pattern.test(line));
}

function configFinding(path, content) {
  if (tracker.isSourceFile(path) && !/\.(?:ya?ml)$/i.test(path) && !/(?:eslint|biome|oxlint)[^/]*\.(?:[cm]?js|ts)$/i.test(path)) return undefined;
  if (!isConfigFile(path) && !/\.(?:properties|toml|ini|cfg)$/i.test(path)) return undefined;
  const lines = content.split('\n');
  const lintConfig = /(?:eslint|biome|oxlint)/i.test(path) || /"eslintConfig"\s*:/.test(content);
  const directiveLine = lines.findIndex((line) => !/^[ \t]*(?:#|;|\/\/)/.test(line) && configDirective(line));
  const ruleLine = lintConfig ? disabledRuleLine(content) : -1;
  const locations = [directiveLine, ruleLine].filter((line) => line >= 0);
  const index = locations.length ? Math.min(...locations) : -1;
  return index < 0 ? undefined : { file: path, line: index + 1, reason: 'analysis exclusion/disable configuration requires policy review; fixture exclusions are not automatically waived' };
}

function quoteEnd(content, start, delimiter, multiline, escapes) {
  let cursor = start + delimiter.length;
  while (cursor < content.length) {
    if (content.startsWith(delimiter, cursor)) return cursor + delimiter.length;
    if (!multiline && content[cursor] === '\n') return undefined;
    if (escapes && content[cursor] === '\\') cursor += 1;
    cursor += 1;
  }
  return undefined;
}

function literalEnd(content, start, path, shell) {
  const quote = content[start];
  if (!['"', "'", '`'].includes(quote)) return undefined;
  if (quote === '`' && shell) return undefined;
  const pythonTriple = /\.py$/i.test(path) && content.startsWith(quote.repeat(3), start);
  const delimiter = pythonTriple ? quote.repeat(3) : quote;
  const multiline = pythonTriple || shell || quote === '`';
  const escapes = !(shell && quote === "'") && !(quote === '`' && /\.go$/i.test(path));
  const end = quoteEnd(content, start, delimiter, multiline, escapes);
  if (end === undefined) return undefined;
  const literal = content.slice(start, end);
  if (pythonReplacementLiteral(content, start, literal, path) &&
      unclosedPythonReplacement(literal.slice(delimiter.length, -delimiter.length), path)) {
    hold(`ambiguous Python f-string replacement boundary in ${path}; syntax requires review`);
  }
  if (hasSuspectMarker(literal)) auditLiteralExecution(content, start, literal, path, shell, quote);
  return end;
}

function interpreterCommand(prefix) {
  const tokens = prefix.trim().split(/\s+/);
  const options = [];
  while (tokens.at(-1)?.startsWith('-')) options.push(tokens.pop());
  const command = (tokens.pop() ?? '').split('/').at(-1);
  const interpreters = [
    { command: /^(?:ba|k|z)?sh$/, flags: 'c', long: [] },
    { command: /^python[\d.]*$/, flags: 'c', long: [] },
    { command: /^ruby$/, flags: 'e', long: [] },
    { command: /^node$/, flags: 'ep', long: ['--eval', '--print'] },
  ];
  return interpreters.some((interpreter) => interpreter.command.test(command) &&
    options.some((option) => interpreter.long.includes(option) ||
      (/^-[A-Za-z]+$/.test(option) && [...interpreter.flags].some((flag) => option.includes(flag)))));
}

function pythonReplacementLiteral(content, start, literal, path) {
  if (!/\.py$/i.test(path) || !literal.replaceAll('{{', '').includes('{')) return false;
  return ['fr', 'rf', 'f'].some((prefix) => start >= prefix.length &&
    content.slice(start - prefix.length, start).toLowerCase() === prefix &&
    !/\w/.test(content[start - prefix.length - 1] ?? ''));
}

function pythonExpressionDataEnd(content, start, path) {
  const quote = content[start];
  if (quote === '#') {
    const newline = content.indexOf('\n', start);
    return newline < 0 ? content.length : newline;
  }
  if (quote !== '"' && quote !== "'") return undefined;
  const delimiter = content.startsWith(quote.repeat(3), start) ? quote.repeat(3) : quote;
  const end = quoteEnd(content, start, delimiter, true, true);
  if (end === undefined) hold(`ambiguous quoted data in Python f-string replacement in ${path}; syntax requires review`);
  return end;
}

function unclosedPythonReplacement(content, path) {
  let cursor = 0;
  let depth = 0;
  while (cursor < content.length) {
    const dataEnd = depth > 0 ? pythonExpressionDataEnd(content, cursor, path) : undefined;
    if (dataEnd !== undefined) {
      cursor = dataEnd;
      continue;
    }
    if (depth === 0 && ['{{', '}}'].includes(content.slice(cursor, cursor + 2))) {
      cursor += 2;
      continue;
    }
    if (content[cursor] === '{') depth += 1;
    if (content[cursor] === '}') depth -= 1;
    if (depth < 0) return true;
    cursor += 1;
  }
  return depth !== 0;
}

function auditLiteralExecution(content, start, literal, path, shell, quote) {
  const prefix = content.slice(0, start).split('\n').at(-1);
  if (shell && interpreterCommand(prefix)) hold(`suppression in executable interpreter string in ${path}:${content.slice(0, start).split('\n').length}`);
  if (shell && quote === '"' && /\$\(|`/.test(literal)) hold(`possible suppression in executable string interpolation in ${path}; syntax requires review`);
  if (pythonReplacementLiteral(content, start, literal, path)) hold(`possible suppression in executable Python f-string in ${path}; syntax requires review`);
  if (quote !== '`' || /\.go$/i.test(path) || !literal.includes('${')) return;
  const matches = [...literal.matchAll(/\$\{([^{}]*)\}/g)];
  const residue = literal.replace(/\$\{[^{}]*\}/g, '');
  const active = matches.some((match) => supplementalMarkers(match[1], 'expression.js', false).length > 0);
  if (residue.includes('${') || active) hold(`possible suppression in executable string interpolation in ${path}; syntax requires review`);
}

function inlineRuleColons(content) {
  const colons = [];
  let depth = 0;
  let cursor = 0;
  while (cursor < content.length) {
    const character = content[cursor];
    if (['"', "'"].includes(character)) {
      cursor = quoteEnd(content, cursor, character, true, true) ?? content.length;
      continue;
    }
    if (depth === 0 && content.startsWith('--', cursor)) break;
    if (character === ':' && depth === 0) colons.push(cursor);
    if ('[{'.includes(character)) depth += 1;
    if (']}'.includes(character)) depth -= 1;
    cursor += 1;
  }
  return colons;
}

function inlineESLintDisable(comment) {
  const prefix = /^\/\*+\s*eslint\s+/.exec(comment);
  if (!prefix) return false;
  const content = comment.slice(prefix[0].length, -2);
  return inlineRuleColons(content).some((cursor) => disabledValueAt(content, cursor + 1));
}

function directiveRowsInComment(comment, normalizeBlockContinuation) {
  const offsets = [];
  if (nonSonarDirectiveInComment(comment, normalizeBlockContinuation)) offsets.push(0);
  if (tracker.sonarMarkerIndex(comment) !== -1) {
    for (const [offset, row] of comment.split('\n').entries()) {
      if (tracker.sonarMarkerIndex(row) !== -1) offsets.push(offset);
    }
  }
  return offsets;
}

function nonSonarDirectiveInComment(comment, normalizeBlockContinuation) {
  if (inlineESLintDisable(comment)) return true;
  const normalized = normalizeMarkers(comment, undefined, normalizeBlockContinuation);
  return /^(?:\/\/|\/\*+|#)\s*@?nolint\b|^[ \t]*\*[ \t]*nolint\b/m.test(normalized);
}

function commentAt(content, cursor, prefixes, shell) {
  const prefix = prefixes.find((candidate) => content.startsWith(candidate, cursor));
  if (!prefix) return undefined;
  if (prefix === '#' && shell && cursor > 0 && !/[\s;|&()]/.test(content[cursor - 1])) return undefined;
  const terminator = prefix === '/*' ? '*/' : '\n';
  const index = content.indexOf(terminator, cursor + prefix.length);
  if (index < 0) return content.length;
  return prefix === '/*' ? index + 2 : index;
}

// Supplement the inherited diff lexer's quote heuristic with a bounded walk:
// quotes inside comments cannot start strings, and ordinary JS/Go quotes do
// not cross physical lines. Only closed literals are accepted as data.
function supplementalMarkers(content, path, shell, retain) {
  const normalized = normalizeMarkers(content, path, retain === undefined);
  const normalizedLines = normalized.split('\n');
  const prefixes = tracker.commentPrefixesFor(shell ? `${path}.sh` : path);
  const lines = [];
  let cursor = 0;
  while (cursor < normalized.length) {
    const commentEnd = commentAt(normalized, cursor, prefixes, shell);
    if (commentEnd !== undefined) {
      const start = cursor;
      cursor = commentEnd;
      const comment = normalized.slice(start, commentEnd);
      const offsets = directiveRowsInComment(comment, retain === undefined);
      if (offsets.length === 0) continue;
      const prefix = normalized.slice(0, start).split('\n');
      const line = prefix.length;
      if (!retain || retain(normalizedLines, line, prefix.at(-1).length)) {
        for (const offset of offsets) lines.push(line + offset);
      }
      continue;
    }
    cursor = literalEnd(normalized, cursor, path, shell) ?? cursor + 1;
  }
  return lines;
}

function lexicalCandidateFilter(content, path, findings) {
  const positions = [];
  const lines = content.split('\n');
  const starts = [0];
  for (const line of lines) starts.push(starts.at(-1) + line.length + 1);
  tracker.scanLexicalSourceComments(content, path, ({ index, end, line, inExpression }) => {
    const offsets = directiveRowsInComment(content.slice(index, end), false);
    if (inExpression && offsets.length) {
      hold(`suppression in executable string interpolation in ${path}:${line}; syntax requires review`);
    }
    for (const offset of offsets) findings.add(line + offset);
  }, (start, end) => positions.push([start, end]));
  positions.sort(([left], [right]) => left - right);
  return (candidateLines, line, column) => {
    // Use the original source to confirm a data span. If normalization
    // altered the candidate's location, preserve the legacy finding.
    if (candidateLines.length !== lines.length ||
        candidateLines[line - 1]?.slice(0, column) !== lines[line - 1]?.slice(0, column)) return true;
    const offset = starts[line - 1] + column;
    let left = 0;
    let right = positions.length;
    while (left < right) {
      const middle = Math.floor((left + right) / 2);
      if (positions[middle][1] <= offset) left = middle + 1;
      else right = middle;
    }
    return left === positions.length || positions[left][0] > offset;
  };
}

function supportedBinaryData(path, body) {
  const signatures = [
    [/\.png$/i, Buffer.from('89504e470d0a1a0a', 'hex')],
    [/\.gif$/i, Buffer.from('GIF87a')],
    [/\.gif$/i, Buffer.from('GIF89a')],
    [/\.jpe?g$/i, Buffer.from([0xff, 0xd8, 0xff])],
    [/\.ico$/i, Buffer.from([0, 0, 1, 0])],
    [/\.woff$/i, Buffer.from('wOFF')],
    [/\.woff2$/i, Buffer.from('wOF2')],
    [/\.ttf$/i, Buffer.from([0, 1, 0, 0])],
  ];
  if (!signatures.some(([extension, signature]) => extension.test(path) && body.subarray(0, signature.length).equals(signature))) return false;
  if (body.includes(0)) return true;
  try {
    utf8.decode(body);
    return false;
  } catch {
    return true;
  }
}

function nativeRubyMarkerLines(source, path) {
  const native = tracker.classifyRubyInlineComments(source);
  if (native.status !== 'classified') hold(`Ruby suppression evidence unavailable for ${path}; review required`);
  const lines = new Set(tracker.nativeRubyMarkerIndexes(source, path, native).keys());
  const confirmed = new Set(native.comments.map(comment => comment.index));
  for (const comment of native.comments) {
    for (const offset of directiveRowsInComment(source.slice(comment.index, comment.end), false)) lines.add(comment.line + offset);
  }
  // Existing explicit review holds in executable interpolation are retained.
  // This observer may only escalate a native-confirmed marker to a hold,
  // never discard a native-confirmed finding or establish literal evidence.
  if (lines.size > 0) {
    tracker.scanLexicalSourceComments(source, path, ({ index, line, inExpression }) => {
      if (inExpression && confirmed.has(index) && lines.has(line)) {
        hold(`suppression in executable string interpolation in ${path}:${line}; syntax requires review`);
      }
    });
  }
  return lines;
}

function sourceMarkerLines(content, path, shell) {
  if (!shell && /\.rb$/i.test(path)) return nativeRubyMarkerLines(content, path);
  const scannerPath = shell && !SHELL_FILENAME.test(path) ? `${path}.sh` : path;
  const { prepared, ambiguous } = shell ? auditShellHereDocuments(content, scannerPath) : { prepared: content, ambiguous: [] };
  const normalized = normalizeMarkers(prepared, path);
  if (shell || !tracker.usesLexicalCommentScan(path)) {
    return new Set([...tracker.scanFullFileMarkers(normalized, scannerPath), ...supplementalMarkers(prepared, path, shell), ...ambiguous]);
  }
  const lines = new Set();
  const retain = lexicalCandidateFilter(prepared, path, lines);
  const normalizedLines = normalized.split('\n').map((line) => line.replace(/\r$/, ''));
  for (const [line, column] of tracker.legacyMarkerIndexes(normalizedLines, path)) {
    if (retain(normalizedLines, line, column)) lines.add(line);
  }
  for (const line of tracker.scanFullFileMarkers(prepared, path)) lines.add(line);
  for (const line of supplementalMarkers(prepared, path, shell, retain)) lines.add(line);
  return lines;
}

function scanFile(entry) {
  const { path, body, mode } = entry;
  if (supportedBinaryData(path, body) && mode !== '100755') return [];
  let content;
  try {
    content = utf8.decode(body);
  } catch {
    return hold(`unsupported non-UTF-8 content ${path}`);
  }
  if (content.includes('\0')) hold(`unsupported NUL-containing content ${path}`);
  const shell = shellFile(path, content);
  if (DOCUMENT_DATA.test(path) && mode !== '100755' && !shell) return [];
  const config = configFinding(path, content);
  if (config) return [config];
  if (!hasSuspectMarker(content) && tracker.clangTidyMarkerIndex(content, path) === -1) return [];
  const source = tracker.isSourceFile(path) || shell;
  if (!source) return [{ file: path, line: 1, reason: 'possible suppression in unsupported syntax requires review' }];
  const lines = sourceMarkerLines(content, path, shell);
  return [...lines].map((line) => ({ file: path, line, reason: 'active or ambiguous analysis suppression (tracking metadata does not waive it)' }));
}

async function verifySuppressions({ github, owner, repo, headSHA, trustedPolicySHA }) {
  assertSHA(headSHA, 'candidate head');
  assertSHA(trustedPolicySHA, 'trusted policy');
  const commit = await github.rest.git.getCommit({ owner, repo, commit_sha: headSHA });
  if (commit.data?.sha !== headSHA) hold('commit lookup did not return the exact candidate head');
  const treeSHA = commit.data?.tree?.sha;
  assertSHA(treeSHA, 'candidate tree');
  const tree = await github.rest.git.getTree({ owner, repo, tree_sha: treeSHA, recursive: '1' });
  const entries = validateTree(tree.data, treeSHA);
  const { files, apiRequests } = await fetchBlobs({ github, owner, repo, entries });
  const findings = files.flatMap(scanFile);
  if (findings.length) {
    const detail = findings.slice(0, 8).map((finding) => `${finding.file}:${finding.line}: ${finding.reason}`).join('; ');
    hold(`${findings.length} finding(s) at ${headSHA}: ${detail}`);
  }
  return { headSHA, trustedPolicySHA, treeSHA, count: 0, filesScanned: files.length, findings: [], apiRequests: apiRequests + 2 };
}

module.exports = { verifySuppressions };
module.exports.testables = { validateTree, fetchBlobs, blobBatches, scanFile, MAX_BLOB_BYTES, MAX_TOTAL_BYTES, MAX_BATCH_BLOBS, MAX_BATCH_BYTES };
