'use strict';

const crypto = require('node:crypto');
const { compileFunction } = require('node:vm');

const MAX_CHANGED_FILES = 3000;
const MAX_RECORDS = 100;
const MAX_PATCHLESS_FILES = 16;
const MAX_PATCHLESS_BYTES = 512 * 1024;
const GIT_OBJECT_ID = /^[a-f0-9]{40}$/;
// Recognizing every prefix in every language is wrong, not just permissive:
// Python only has "#" comments, so "//" in `value = numerator // noqa` is
// floor division, not a comment start, and treating it as one rejects
// valid code for missing suppression metadata it was never meant to carry.
const HASH_ONLY_EXTENSIONS = new Set(['bash', 'ksh', 'py', 'rb', 'sh', 'yaml', 'yml', 'zsh']);
// Within the hash-only languages, "#" itself does not follow one universal
// rule: Python and Ruby start a comment with "#" anywhere outside a string,
// exactly like "//" does in slash-style languages, but YAML requires "#" to
// be separated from the preceding scalar by whitespace (or start the line),
// and shell only treats it as a comment when it begins a word. Requiring
// free-standing "#" for Python/Ruby too would reject a valid suppression
// immediately following code with no space in between, such as
// `value = unsafe()# noqa ...`.
const STRICT_HASH_BOUNDARY_EXTENSIONS = new Set(['bash', 'ksh', 'sh', 'yaml', 'yml', 'zsh']);
// POSIX shell single-quoted strings have no escape character at all -- a
// backslash inside one is a literal character, and the string can only be
// closed by the next literal "'"; there is no way to place an escaped quote
// inside single quotes (shell scripts work around this by closing, adding
// an escaped/double-quoted quote, and reopening). Treating "\" as escaping
// the following character there, the way it does in every other covered
// language's quoted strings, makes a trailing backslash before the closing
// quote swallow that quote as escaped content, leaving the string open and
// masking a real suppression comment that follows it on the same line.
const SHELL_EXTENSIONS = new Set(['bash', 'ksh', 'sh', 'zsh']);
const SLASH_STYLE_EXTENSIONS = new Set([
  'c',
  'cc',
  'cjs',
  'cpp',
  'cs',
  'cxx',
  'go',
  'h',
  'hh',
  'hpp',
  'java',
  'js',
  'jsx',
  'kt',
  'kts',
  'mjs',
  'rs',
  'swift',
  'ts',
  'tsx',
]);
// PHP alone among the covered languages supports both hash and slash-style
// comments.
const ALL_COMMENT_PREFIXES = ['//', '/*', '#'];
const NO_MARKERS = new Set(['nosec', 'nosonar', 'nolint', 'noqa']);
const ESLINT_MARKERS = new Set(['eslint-disable', 'eslint-disable-next-line', 'eslint-disable-line']);
const TS_MARKERS = new Set(['ts-ignore', 'ts-expect-error']);
// Every literal substring that must appear, case-insensitively, somewhere
// in a patch for it to have any chance of containing a recognized marker
// (see hasMarkerAfterCommentPrefix) -- independent of comment/quote state,
// which only affects whether a *position* counts, never whether the text
// exists at all. Used as a cheap pre-filter to avoid a Contents/Blob API
// fetch for every scanned file regardless of whether it could possibly
// contain a suppression, which a PR with many changed source files (up to
// the 3000-file trusted diff limit) could otherwise use to exhaust the
// workflow's API quota or job timeout before publishing anything.
const MARKER_SUBSTRINGS = [...NO_MARKERS, 'eslint-disable', ...TS_MARKERS, 'coverage', 'pragma'];
const TRACKED_FILE_STATUSES = new Set(['added', 'modified', 'renamed', 'copied']);
const TRUSTED_TRACKER_LOGINS = new Set(['github-actions[bot]']);
const SOURCE_EXTENSIONS = new Set([
  'bash',
  'c',
  'cc',
  'cjs',
  'cpp',
  'cs',
  'cxx',
  'go',
  'h',
  'hh',
  'hpp',
  'java',
  'js',
  'jsx',
  'ksh',
  'kt',
  'kts',
  'mjs',
  'php',
  'py',
  'rb',
  'rs',
  'sh',
  'swift',
  'ts',
  'tsx',
  'yaml',
  'yml',
  'zsh',
]);

function isWhitespace(char) {
  return char === ' ' || char === '\t' || char === '\n' || char === '\r' || char === '\f' || char === '\v';
}

function isMetadataBoundary(char) {
  return char === undefined || isWhitespace(char) || char === ';' || char === ',';
}

// A comment delimiter needs no preceding whitespace in any of the covered
// languages -- a marker immediately following code with no space in
// between is still a valid suppression -- so requiring it caused every
// detector to miss such lines entirely. Excluding ":" keeps a URL scheme
// (`http://nolint...`) from matching; everything else, including
// alphanumerics and punctuation, is a valid preceding position. Whether the
// candidate position falls inside a string literal (e.g. `"Use //nolint"`)
// is handled separately by isInsideQuotedRegion, which tracks quote state
// rather than only inspecting the single preceding character -- checking
// only that character misses a marker preceded by ordinary text inside an
// otherwise-open string, such as `"Use //nolint to suppress"`.
//
// "#" is the one exception, and only in a STRICT_HASH_BOUNDARY_EXTENSIONS
// language (YAML, shell): there, "#" only starts a comment at a grammar
// boundary -- whitespace/start for YAML, or a shell word boundary --
// never one embedded in a scalar/word, such as the fragment identifier in
// `url: https://example.test/#noqa` (YAML) or the literal character in
// `echo foo#nolint` (shell). Python and Ruby are also hash-only languages
// but need no such rule: "#" starts a comment there exactly like "//" does
// in slash-style languages, immediately after code with no space required.
function hasUnescapedShellOperatorBefore(content, index, expansionClosers = new Set()) {
  const prior = content[index - 1];
  if (!';|&()'.includes(prior)) {
    return false;
  }
  let backslashes = 0;
  for (let cursor = index - 2; content[cursor] === '\\'; cursor -= 1) {
    backslashes += 1;
  }
  return backslashes % 2 === 0 && !(prior === ')' && expansionClosers.has(index - 1));
}

function isUnescapedShellOperatorBoundary(content, index, shellScan) {
  return hasUnescapedShellOperatorBefore(content, index, shellScan?.expansionClosers);
}

// A closing command/arithmetic substitution delimiter is part of the word it
// expands, unlike a grouping or case-clause `)`. Keep this deliberately small
// shell lexer separate from the generic quote heuristic: it only records
// expansion-closing `)` positions and carries its quote/frame state between
// physical lines so a hunk can be seeded from the complete file.
function shellWordBoundary(char) {
  return char === undefined || isWhitespace(char) || ';|&()'.includes(char);
}

function isShellHashBoundary(content, index, expansionClosers) {
  const prior = content[index - 1];
  if (prior === undefined || isWhitespace(prior)) return true;
  return hasUnescapedShellOperatorBefore(content, index, expansionClosers);
}

function shellCurrentCommandFrame(state) {
  const frame = state.frames.at(-1);
  return frame?.kind === 'command' || frame?.kind === 'subshell' ? frame : undefined;
}

function makeShellWordIneligible(state) {
  const frame = shellCurrentCommandFrame(state);
  if (frame) frame.wordEligible = false;
}

const SHELL_COMPOUND_LIST_PREFIXES = new Set(['if', 'then', 'elif', 'else', 'while', 'until', 'do', '!', '{']);

function shellInCasePattern(frame) {
  return frame.caseMode === 'pattern' || frame.caseMode === 'pattern-data';
}

function shellWordClosesCase(frame) {
  return frame.word === 'esac' && frame.wordEligible &&
    (frame.caseMode === 'pattern' || (frame.caseMode === 'body' && frame.commandStart));
}

function shellWordStartsCommand(frame) {
  return frame.commandStart && frame.wordEligible && frame.caseMode !== 'word' &&
    !shellInCasePattern(frame) && SHELL_COMPOUND_LIST_PREFIXES.has(frame.word);
}

function finishShellWord(state) {
  const frame = shellCurrentCommandFrame(state);
  if (!frame || (!frame.word && frame.wordEligible)) return;
  if (frame.word === 'case' && frame.commandStart && frame.wordEligible && !shellInCasePattern(frame)) frame.caseMode = 'word';
  else if (frame.word === 'in' && frame.caseMode === 'word') frame.caseMode = 'pattern';
  else if (shellWordClosesCase(frame)) frame.caseMode = undefined;
  frame.commandStart = shellWordStartsCommand(frame);
  frame.word = '';
  frame.wordEligible = true;
}

function enterShellExpansion(state, kind) {
  state.frames.push({ kind, returnQuote: state.quote, word: '', wordEligible: true, commandStart: true });
  state.quote = undefined;
}

function nextShellQuotedIndex(content, index, state) {
  const char = content[index];
  if (!state.quote) return undefined;
  if (char === '\\' && state.quote !== "'") return index + 2;
  if (char === state.quote || (state.quote === 'ansi' && char === "'")) {
    state.quote = undefined;
    return index + 1;
  }
  return state.quote !== '"' || char !== '$' ? index + 1 : undefined;
}

function shellExpansionWidth(content, index, state) {
  const next = content[index + 1];
  if (content[index] !== '$' || (next !== '(' && next !== '{')) return undefined;
  const arithmetic = next === '(' && content[index + 2] === '(';
  makeShellWordIneligible(state);
  let kind = 'command';
  if (next === '{') kind = 'parameter';
  else if (arithmetic) kind = 'arithmetic';
  enterShellExpansion(state, kind);
  return kind === 'arithmetic' ? 3 : 2;
}

function closeShellFrame(state, frame) {
  state.frames.pop();
  state.quote = frame.returnQuote;
}

function closeShellCommandFrame(state, frame, index, expansionClosers) {
  if (shellInCasePattern(frame)) {
    frame.caseMode = 'body';
    frame.commandStart = true;
    return 1;
  }
  closeShellFrame(state, frame);
  if (frame.kind === 'command') expansionClosers.add(index);
  return 1;
}

function advanceShellCommandWord(content, index, frame) {
  const char = content[index];
  if (char === '|' && shellInCasePattern(frame)) {
    frame.caseMode = 'pattern-data';
    return;
  }
  if (content.startsWith(';;', index) && frame.caseMode === 'body') frame.caseMode = 'pattern';
  if (';|&'.includes(char)) frame.commandStart = true;
  else if (!shellWordBoundary(char)) frame.word += char;
}

function openShellGroup(state) {
  const frame = shellCurrentCommandFrame(state);
  if (frame && shellInCasePattern(frame)) {
    frame.caseMode = 'pattern-data';
    return;
  }
  if (frame?.commandStart) {
    frame.commandStart = false;
    enterShellExpansion(state, 'subshell');
  } else state.frames.push({ kind: 'group' });
}

function advanceShellFrame(content, index, state, expansionClosers) {
  const char = content[index];
  if (shellWordBoundary(char)) finishShellWord(state);
  const frame = state.frames.at(-1);
  if (char === '(' && frame?.kind !== 'parameter') openShellGroup(state);
  else if (char === '}' && frame?.kind === 'parameter') {
    closeShellFrame(state, frame);
  } else if (char === ')' && frame?.kind === 'arithmetic' && content[index + 1] === ')') {
    closeShellFrame(state, frame);
    expansionClosers.add(index + 1);
    return 2;
  } else if (char === ')' && shellCurrentCommandFrame(state)) return closeShellCommandFrame(state, frame, index, expansionClosers);
  else if (char === ')' && frame?.kind === 'group') state.frames.pop();
  else if (shellCurrentCommandFrame(state)) advanceShellCommandWord(content, index, frame);
  return 1;
}

function nextShellEscapedIndex(content, index, state) {
  if (content[index] !== '\\') return undefined;
  if (index + 1 < content.length) makeShellWordIneligible(state);
  return index + 2;
}

function finishShellLine(state, lineContinues) {
  if (state.quote || lineContinues) return;
  finishShellWord(state);
  const frame = shellCurrentCommandFrame(state);
  if (frame) frame.commandStart = true;
}

function isShellCommentStart(content, index, state, expansionClosers, literalHashIndices) {
  if (state.quote || content[index] !== '#') return false;
  if (state.frames.at(-1)?.kind === 'parameter') {
    literalHashIndices.add(index);
    return false;
  }
  return isShellHashBoundary(content, index, expansionClosers);
}

function scanShellLine(content, initialState = {}) {
  const state = {
    quote: initialState.quote,
    frames: (initialState.frames ?? []).map((frame) => ({ ...frame })),
  };
  const expansionClosers = new Set();
  const literalHashIndices = new Set();
  let commentIndex = -1;
  let lineContinues = false;
  let index = 0;
  while (index < content.length) {
    const char = content[index];
    const quotedNext = nextShellQuotedIndex(content, index, state);
    if (quotedNext !== undefined) {
      index = quotedNext;
      continue;
    }
    if (isShellCommentStart(content, index, state, expansionClosers, literalHashIndices)) {
      commentIndex = index;
      break;
    }
    const escapedNext = nextShellEscapedIndex(content, index, state);
    if (escapedNext !== undefined) {
      lineContinues = escapedNext > content.length;
      index = escapedNext;
      continue;
    }
    if (char === "'" || char === '"' || char === '`') {
      makeShellWordIneligible(state);
      state.quote = char;
      index += 1;
      continue;
    }
    if (!state.quote && char === '$' && content[index + 1] === "'") {
      makeShellWordIneligible(state);
      state.quote = 'ansi';
      index += 2;
      continue;
    }
    const expansionWidth = shellExpansionWidth(content, index, state);
    if (expansionWidth !== undefined) {
      index += expansionWidth;
      continue;
    }
    index += advanceShellFrame(content, index, state, expansionClosers);
  }
  finishShellLine(state, lineContinues);
  return { state, expansionClosers, commentIndex, literalHashIndices };
}

function isCommentBoundary(content, index, file, prefix, shellScan) {
  if (prefix === '#' && shellScan?.literalHashIndices?.has(index)) return false;
  const char = content[index - 1];
  if (char === undefined) {
    return true;
  }
  const extension = typeof file === 'string' ? fileExtension(file) : '';
  if (prefix === '#' && STRICT_HASH_BOUNDARY_EXTENSIONS.has(extension)) {
    // Shell list operators end the prior word, so # begins the next word's
    // comment. YAML retains its whitespace-only scalar boundary.
    return isWhitespace(char) || (SHELL_EXTENSIONS.has(extension) && isUnescapedShellOperatorBoundary(content, index, shellScan));
  }
  return char !== ':';
}

// Scans content[0, index) tracking single/double/backtick-quoted regions
// (with backslash-escaping) to determine whether `index` falls inside an
// unterminated string literal. This is a heuristic shared across common
// C-like/scripting comment and string syntax, not a full per-language
// lexer, but it is what the covered SOURCE_EXTENSIONS all agree on.
//
// The line fallback recognizes narrow character spellings so Rust lifetimes
// and C/C++ digit separators do not open a quoted region. The full source
// scanner consumes C/C++ character literals and preprocessing numbers.
const NARROW_SINGLE_QUOTE_EXTENSIONS = new Set(['rs', 'c', 'cc', 'cpp', 'cxx', 'h', 'hh', 'hpp']);

function advanceQuotedCursor(content, cursor, quote, shellLanguage) {
  if (content[cursor] === '\\' && !(quote === "'" && shellLanguage)) {
    return { cursor: cursor + 2, quote };
  }
  const closesQuote = content[cursor] === quote || (quote === 'ansi' && content[cursor] === "'");
  return { cursor: cursor + 1, quote: closesQuote ? undefined : quote };
}

function isShellAnsiQuoteStart(content, index) {
  if (content[index] !== '$' || content[index + 1] !== "'") return false;
  let backslashes = 0;
  for (let cursor = index - 1; cursor >= 0 && content[cursor] === '\\'; cursor -= 1) backslashes += 1;
  return backslashes % 2 === 0;
}

function narrowQuoteWidth(content, cursor) {
  if (content[cursor + 1] === '\\' && content[cursor + 3] === "'") return 4;
  if (content[cursor + 1] !== "'" && content[cursor + 2] === "'") return 3;
  return 1;
}

function isLineCommentStart(content, cursor, file, shellScan) {
  const char = content[cursor];
  if (char === '#') return isCommentBoundary(content, cursor, file, '#', shellScan);
  return char === '/' && content[cursor + 1] === '/' && isCommentBoundary(content, cursor, file, '//', shellScan);
}

// Runs the quote-tracking state machine across content[0, index), starting
// from `initialQuote` (the quote character already open when this line
// began, or undefined if none). Returns { quote, pastCommentStart }: `quote`
// is the quote character still open at `index` (or undefined) -- used
// as-is for within-line checks, so a well-formed quoted span later in a
// comment (e.g. a backtick-quoted example inside a "#" comment) still masks
// correctly. `pastCommentStart` reports whether a genuine, unquoted line
// comment delimiter was seen anywhere before `index`; callers computing the
// state to carry into the *next* line (content.length) must discard `quote`
// when this is true, since an apostrophe left dangling in comment prose
// (e.g. "// don't use this path") is not an unterminated string in code and
// must not corrupt the following line's own scan -- but discarding it
// unconditionally, rather than only for that carry-over, would also break
// masking of anything genuinely quoted later in the very same comment.
function quoteStateAt(content, index, file, initialQuote, shellScan) {
  const narrowSingleQuoteLanguage = typeof file === 'string' && NARROW_SINGLE_QUOTE_EXTENSIONS.has(fileExtension(file));
  const shellLanguage = typeof file === 'string' && SHELL_EXTENSIONS.has(fileExtension(file));
  let quote = initialQuote;
  let pastCommentStart = false;
  let cursor = 0;
  while (cursor < index) {
    const char = content[cursor];
    if (quote !== undefined) {
      ({ cursor, quote } = advanceQuotedCursor(content, cursor, quote, shellLanguage));
      continue;
    }
    if (shellLanguage && isShellAnsiQuoteStart(content, cursor)) {
      quote = 'ansi';
      cursor += 2;
      continue;
    }
    if (char === "'" && narrowSingleQuoteLanguage) {
      cursor += narrowQuoteWidth(content, cursor);
      continue;
    }
    if (isLineCommentStart(content, cursor, file, shellScan)) pastCommentStart = true;
    if (char === '"' || char === "'" || char === '`') {
      quote = char;
    }
    cursor += 1;
  }
  return { quote, pastCommentStart };
}


function isInsideQuotedRegion(content, index, file, initialQuote, shellScan) {
  return quoteStateAt(content, index, file, initialQuote, shellScan).quote !== undefined;
}

// The quote state to carry into the line following `content`: undefined if
// a genuine line comment was seen anywhere on this line (any quote left
// open past that point is comment prose, not an unterminated string), or
// the quote otherwise still open at end of line.
function carryQuoteState(content, file, initialQuote, shellScan) {
  const { quote, pastCommentStart } = quoteStateAt(content, content.length, file, initialQuote, shellScan);
  return pastCommentStart ? undefined : quote;
}

function isMarkerBoundary(char) {
  if (char === undefined) {
    return true;
  }
  const code = char.codePointAt(0);
  const digit = code >= 48 && code <= 57;
  const upper = code >= 65 && code <= 90;
  const lower = code >= 97 && code <= 122;
  return !(digit || upper || lower || char === '_' || char === '-');
}

function metadataValue(content, keys) {
  const lowerContent = content.toLowerCase();
  for (let index = 0; index < content.length; index += 1) {
    if (!isMetadataBoundary(content[index - 1])) {
      continue;
    }
    const key = keys.find((candidate) => lowerContent.startsWith(candidate, index));
    if (!key) {
      continue;
    }
    let cursor = index + key.length;
    while (isWhitespace(content[cursor])) {
      cursor += 1;
    }
    if (content[cursor] !== ':' && content[cursor] !== '=') {
      continue;
    }
    cursor += 1;
    while (isWhitespace(content[cursor])) {
      cursor += 1;
    }
    let end = cursor;
    while (end < content.length && content[end] !== ';') {
      end += 1;
    }
    return content.slice(cursor, end).trim();
  }
  return '';
}

function fingerprintFor(file, content, occurrence = 1) {
  const occurrenceSuffix = occurrence > 1 ? `\noccurrence:${occurrence}` : '';
  return crypto.createHash('sha256').update(`${file}\n${content}${occurrenceSuffix}`).digest('hex');
}

function validateString(value, label, maxBytes) {
  if (
    typeof value !== 'string' ||
    value.length === 0 ||
    Buffer.byteLength(value, 'utf8') > maxBytes ||
    hasDisallowedControl(value)
  ) {
    throw new TypeError(`Invalid inline suppression ${label}.`);
  }
  return value;
}

function validateFile(file) {
  validateString(file, 'file', 512);
  if (file.startsWith('/') || file.split('/').includes('..')) {
    throw new TypeError('Invalid inline suppression file path.');
  }
  return file;
}

function hasDisallowedControl(value) {
  for (const char of value) {
    const code = char.codePointAt(0);
    if (code !== 9 && (code < 32 || code === 127)) {
      return true;
    }
  }
  return false;
}

function fileExtension(file) {
  const name = file.split('/').pop() || '';
  const dot = name.lastIndexOf('.');
  return dot === -1 ? '' : name.slice(dot + 1).toLowerCase();
}

function isSourceFile(file) {
  return file.startsWith('.githooks/') || SOURCE_EXTENSIONS.has(fileExtension(file));
}

function commentPrefixesFor(file) {
  if (typeof file !== 'string') {
    return ALL_COMMENT_PREFIXES;
  }
  const ext = fileExtension(file);
  if (SLASH_STYLE_EXTENSIONS.has(ext)) {
    return ['//', '/*'];
  }
  if (HASH_ONLY_EXTENSIONS.has(ext)) {
    return ['#'];
  }
  return ALL_COMMENT_PREFIXES;
}

function sourceURLFor({ serverURL, owner, repo, headSHA, file, line }) {
  const encodedFile = file.split('/').map(encodeURIComponent).join('/');
  return `${serverURL || 'https://github.com'}/${owner}/${repo}/blob/${headSHA}/${encodedFile}#L${line}`;
}

function escapeFence(value) {
  return value.replaceAll('```', '``\u200b`');
}

async function fetchHeadFile({ github, context, file, ref }) {
  const { data } = await github.rest.repos.getContent({
    owner: context.repo.owner,
    repo: context.repo.repo,
    path: file,
    ref,
  });
  return data;
}

async function fetchFullFileContent({ github, context, file, ref }) {
  const data = await fetchHeadFile({ github, context, file, ref });
  if (Array.isArray(data) || data.type !== 'file') {
    throw new TypeError(`Unable to fetch full content for ${file} to scan for inline suppressions; refusing to publish tracking mutations.`);
  }
  // For files over the Contents API's 1 MiB inline limit, GitHub returns an
  // empty `content` with `encoding: "none"` rather than an error; accepting
  // that as an empty file would silently drop both the occurrence count and
  // the seeded quote state, desyncing from the trusted count derived from
  // the full checkout. Fall back to the Git Blobs API (no such inline-size
  // limit) in that case.
  let base64Content = data.encoding === 'base64' && typeof data.content === 'string' ? data.content : undefined;
  if (base64Content === undefined) {
    if (typeof data.sha !== 'string') {
      throw new TypeError(`Unable to fetch complete content for ${file} to scan for inline suppressions; refusing to publish tracking mutations.`);
    }
    const blob = await github.rest.git.getBlob({
      owner: context.repo.owner,
      repo: context.repo.repo,
      file_sha: data.sha,
    });
    if (blob.data.encoding !== 'base64' || typeof blob.data.content !== 'string') {
      throw new TypeError(`Unable to fetch complete content for ${file} (blob encoding ${blob.data.encoding}) to scan for inline suppressions; refusing to publish tracking mutations.`);
    }
    base64Content = blob.data.content;
  }
  return Buffer.from(base64Content, 'base64').toString('utf8');
}

function completePatchlessBytes(data, sha) {
  if (
    data?.sha !== sha || data.encoding !== 'base64' ||
    !Number.isSafeInteger(data.size) || data.size < 0 || data.size > MAX_PATCHLESS_BYTES ||
    typeof data.content !== 'string' || data.content.length > MAX_PATCHLESS_BYTES * 2
  ) {
    return undefined;
  }
  const encoded = data.content.replaceAll('\n', '');
  const bytes = Buffer.from(encoded, 'base64');
  return bytes.length === data.size && bytes.toString('base64') === encoded ? bytes : undefined;
}

async function verifyPatchlessSource({ github, context, file, ref }) {
  const filename = validateFile(file.filename);
  const unavailable = () => new TypeError(
    `Inline suppression diff patch is unavailable for ${filename}; marker-free head evidence could not be verified, refusing to publish tracking mutations.`,
  );
  if (!GIT_OBJECT_ID.test(ref) || typeof file.sha !== 'string' || !GIT_OBJECT_ID.test(file.sha)) {
    throw unavailable();
  }
  const data = await fetchHeadFile({ github, context, file: filename, ref });
  const bytes = completePatchlessBytes(data, file.sha);
  if (data?.type !== 'file' || data.path !== filename || !bytes) {
    throw unavailable();
  }
  const { data: blob } = await github.rest.git.getBlob({
    owner: context.repo.owner,
    repo: context.repo.repo,
    file_sha: file.sha,
  });
  const blobBytes = completePatchlessBytes(blob, file.sha);
  const content = bytes.toString('utf8');
  if (!blobBytes || !bytes.equals(blobBytes) || !bytes.equals(Buffer.from(content, 'utf8')) || content.includes('\0')) {
    throw unavailable();
  }
  if (scanFullFileMarkers(content, filename).length > 0) {
    throw unavailable();
  }
}

function occurrenceInLines(lines, targetLine, targetContent) {
  let count = 0;
  for (let index = 0; index < targetLine && index < lines.length; index += 1) {
    if (lines[index] === targetContent) {
      count += 1;
    }
  }
  return count;
}

function addSuppression(records, { file, line, content, context, headSHA, occurrence, markerIndex }) {
  validateFile(file);
  if (!Number.isInteger(line) || line < 1 || line > 1000000) {
    throw new RangeError('Invalid inline suppression line.');
  }
  validateString(content, 'content', 4096);

  const metadataScope = markerIndex === -1 ? content : content.slice(markerIndex);
  const rationale = validateString(metadataValue(metadataScope, ['rationale', 'reason']), 'rationale', 1024);
  const owner = validateString(metadataValue(metadataScope, ['owner']), 'owner', 256);
  const removeWhen = validateString(
    metadataValue(metadataScope, ['remove-when', 'removal-condition', 'removal']),
    'remove_when',
    1024,
  );
  const fingerprint = fingerprintFor(file, content, occurrence);
  if (records.has(fingerprint)) {
    return;
  }
  records.set(fingerprint, {
    fingerprint,
    file,
    line,
    source: sourceURLFor({
      serverURL: process.env.GITHUB_SERVER_URL,
      owner: context.repo.owner,
      repo: context.repo.repo,
      headSHA,
      file,
      line,
    }),
    content,
    rationale,
    owner,
    remove_when: removeWhen,
  });
}

function markerAt(content, index, marker) {
  return content.startsWith(marker, index) && isMarkerBoundary(content[index + marker.length]);
}

function spacedMarkerAt(content, index, first, second) {
  if (!content.startsWith(first, index)) {
    return false;
  }
  let cursor = index + first.length;
  if (!isWhitespace(content[cursor])) {
    return false;
  }
  while (isWhitespace(content[cursor])) {
    cursor += 1;
  }
  return markerAt(content, cursor, second);
}

function colonMarkerAt(content, index, label, value) {
  if (!content.startsWith(label, index)) {
    return false;
  }
  let cursor = index + label.length;
  while (isWhitespace(content[cursor])) {
    cursor += 1;
  }
  if (content[cursor] !== ':') {
    return false;
  }
  cursor += 1;
  while (isWhitespace(content[cursor])) {
    cursor += 1;
  }
  if (value === 'no cover') {
    return spacedMarkerAt(content, cursor, 'no', 'cover');
  }
  return markerAt(content, cursor, value);
}

function hasNamedMarker(content, index, markers) {
  for (const marker of markers) {
    if (markerAt(content, index, marker)) {
      return true;
    }
  }
  return false;
}

function hasMarkerAfterCommentPrefix(content, index) {
  let cursor = index;
  while (isWhitespace(content[cursor])) {
    cursor += 1;
  }
  if (content[cursor] === '@') {
    cursor += 1;
  }

  const lowerContent = content.toLowerCase();
  return (
    hasNamedMarker(lowerContent, cursor, NO_MARKERS) ||
    hasNamedMarker(lowerContent, cursor, ESLINT_MARKERS) ||
    hasNamedMarker(lowerContent, cursor, TS_MARKERS) ||
    colonMarkerAt(lowerContent, cursor, 'coverage', 'ignore') ||
    colonMarkerAt(lowerContent, cursor, 'pragma', 'no cover')
  );
}

function markerStartAfterPrefix(content, index, prefix) {
  let cursor = index + prefix.length;
  if (prefix === '/*') {
    while (content[cursor] === '*') {
      cursor += 1;
    }
  }
  return cursor;
}

const JAVASCRIPT_EXTENSIONS = new Set(['cjs', 'js', 'jsx', 'mjs', 'ts', 'tsx']);
const CPP_EXTENSIONS = new Set(['c', 'cc', 'cpp', 'cxx', 'h', 'hh', 'hpp']);
const CPP_PHYSICAL_LINE_TEXT = /[^\r\n]*/y;
const CPP_DIRECTIVE_SPACE = /[ \t\f\v]*/y;
const CPP_BLOCK_CLOSE = /\*(?:\\\r?\n)*\//g;
const CPP_LEGACY_BLOCK_CLOSE = /\*(?:(?:\\|\?\?\/)\r?\n)+\//g;
const CPP_IDENTIFIER_CHARACTER = /\p{ID_Continue}/uy;
const C_TRIGRAPH_STRING_TAIL = /[\p{ID_Continue} .\t-]*"/uy;
const REGEX_PREFIX_WORDS = new Set(['await', 'case', 'delete', 'extends', 'in', 'instanceof', 'new', 'return', 'throw', 'typeof', 'void', 'yield']);
const JAVASCRIPT_CONTROL_WORDS = new Set(['catch', 'for', 'if', 'switch', 'while', 'with']);
const JAVASCRIPT_BLOCK_WORDS = new Set(['do', 'else', 'finally', 'try']);
const JAVASCRIPT_DECLARATION_WORDS = new Set(['const', 'let', 'var']);
const TYPESCRIPT_BODY_DECLARATIONS = new Set(['enum', 'interface', 'module', 'namespace']);
const CPP_RAW_DELIMITER = /"([^\s()\\]{0,16})\(/y;
const RUST_RAW_START = /(?:br|cr|r)(#{0,255})"/y;
const SOURCE_IDENTIFIER = /[$_\p{ID_Start}][$\p{ID_Continue}\p{Join_Control}]*/uy;
const JAVASCRIPT_UNICODE_ESCAPE = String.raw`\\u(?:[\da-fA-F]{4}|\{[\da-fA-F]+\})`;
const JAVASCRIPT_IDENTIFIER_ESCAPE = new RegExp(JAVASCRIPT_UNICODE_ESCAPE, 'g');
const JAVASCRIPT_IDENTIFIER = new RegExp(
  String.raw`(?:[$_\p{ID_Start}]|${JAVASCRIPT_UNICODE_ESCAPE})(?:[$\p{ID_Continue}\p{Join_Control}]|${JAVASCRIPT_UNICODE_ESCAPE})*`,
  'uy',
);
const RUBY_PERCENT_PAIRS = new Map([['(', ')'], ['[', ']'], ['{', '}'], ['<', '>']]);

function usesLexicalCommentScan(file) {
  if (typeof file !== 'string') return false;
  const extension = fileExtension(file);
  return CPP_EXTENSIONS.has(extension) || JAVASCRIPT_EXTENSIONS.has(extension) || ['go', 'rb', 'rs'].includes(extension);
}

function matchAt(pattern, content, index) {
  pattern.lastIndex = index;
  return pattern.exec(content);
}

function sourceTokenBoundary(content, index) {
  return index === 0 || !/[$_\p{ID_Continue}]/u.test(content[index - 1]);
}

function beforeCppLineSplices(content, index) {
  let prior = index;
  while (content[prior - 1] === '\n') {
    const slash = prior - (content[prior - 2] === '\r' ? 3 : 2);
    if (content[slash] !== '\\') break;
    prior = slash;
  }
  return prior;
}

function cppTokenBoundary(content, index) {
  return sourceTokenBoundary(content, beforeCppLineSplices(content, index));
}

function cppRawLiteralEnd(content, index) {
  const first = content[index];
  if (!'RuUL'.includes(first)) return undefined;
  let marker = first === 'R' ? index : afterCppLineSplices(content, index + 1);
  if (first === 'u' && content[marker] === '8') marker = afterCppLineSplices(content, marker + 1);
  if (content[marker] !== 'R') return undefined;
  const quote = afterCppLineSplices(content, marker + 1);
  const delimiter = matchAt(CPP_RAW_DELIMITER, content, quote);
  if (!delimiter || !cppTokenBoundary(content, index)) return undefined;
  // Only the encoding prefix uses spliced positions. The raw delimiter and body remain physical.
  return delimiterEnd(content, quote + delimiter[0].length, `)${delimiter[1]}"`);
}

function rawLiteralEnd(content, index, extension) {
  if (extension === 'go' && content[index] === '`') {
    return delimiterEnd(content, index + 1, '`');
  }
  if (!sourceTokenBoundary(content, index)) return undefined;
  if (extension !== 'c' && CPP_EXTENSIONS.has(extension)) return cppRawLiteralEnd(content, index);
  const rust = extension === 'rs' ? matchAt(RUST_RAW_START, content, index) : null;
  if (rust) return delimiterEnd(content, index + rust[0].length, `"${rust[1]}`);
  return undefined;
}

function delimiterEnd(content, start, delimiter) {
  const closing = content.indexOf(delimiter, start);
  return closing < 0 ? content.length : closing + delimiter.length;
}

const RUBY_PERCENT_PREFIX_WORDS = new Set([
  'and', 'break', 'case', 'else', 'elsif', 'if', 'in', 'next', 'not', 'or', 'rescue', 'return', 'then', 'unless',
  'until', 'when', 'while', 'yield',
]);
const RUBY_NON_COMMAND_VALUES = new Set(['false', 'nil', 'self', 'true', '__ENCODING__', '__FILE__', '__LINE__']);
const RUBY_LOCAL_ASSIGNMENT = /(?:=(?![=>~])|(?:&&|\|\||\*\*|<<|>>|[+*/%&|^-])=)/y;
const RUBY_PARALLEL_ASSIGNMENT = /=(?![=>~])/y;
const RUBY_COMMAND_NAME = /^[\p{ID_Start}_]\p{ID_Continue}*[!?]?$/u;
const RUBY_METHOD_IDENTIFIER = /[\p{ID_Start}_]\p{ID_Continue}*[!?=]?/uy;
const RUBY_METHOD_OPERATORS = ['[]=', '[]', '<=>', '===', '==', '!=', '<=', '>=', '<<', '>>', '=~', '!~', '**',
  '+@', '-@', '~@', '!@', '~', '+', '*', '/', '%', '&', '|', '^', '`', '<', '>', '!', '-'];
const RUBY_METHOD_RECEIVER = /(?:@{1,2}|\$)?[\p{ID_Start}_]\p{ID_Continue}*/uy;
const RUBY_ALIAS_GLOBAL = /\$(?:0|[\p{ID_Start}_]\p{ID_Continue}*)/uy;
const RUBY_METHOD_SEPARATOR = /[ \t]*(?:\.|::)[ \t]*/y;
const RUBY_HEADER_SPACE = /[ \t]*/y;
const RUBY_BARE_PARAMETER_START = /(?:[\p{ID_Start}_*&]|\.\.\.)/uy;
const RUBY_BLOCK_PARAMETER_OPEN = /(?:[ \t\r\n\f\v]|#[^\n]*\n)*\|/y;
const RUBY_NUMBERED_PARAMETER = /^_[1-9]$/;
const RUBY_HEADER_CONSTANT = /[ \t]*(?:::)?\p{Uppercase_Letter}\p{ID_Continue}*(?:::\p{Uppercase_Letter}\p{ID_Continue}*)*/uy;
const RUBY_RESCUE_BODY = /[ \t]*(?:[;\r\n#]|then\b|$)/y;
const RUBY_RESCUE_THEN = /then(?![:!?\p{ID_Continue}])/uy;
const RUBY_COMMAND_TRIVIA = String.raw`(?:[ \t]|\\\r?\n)`;
const RUBY_ASSIGNMENT_TARGET_END = new RegExp(`${RUBY_COMMAND_TRIVIA}*=(?![=>~])`, 'y');
const RUBY_FOR_SEPARATOR = new RegExp(String.raw`${RUBY_COMMAND_TRIVIA}+in(?![!?\p{ID_Continue}])`, 'uy');
const RUBY_BINDING_TARGET = /(?:([(),*])|((?:@{1,2}|\$)?[\p{ID_Start}_]\p{ID_Continue}*))/uy;
const RUBY_LOCAL_NAME = /^(?!\p{Uppercase_Letter})[\p{ID_Start}_]/u;
const RUBY_NESTED_SCOPES = new Set(['begin', 'case']);
const RUBY_EXPRESSION_PREFIXES = new Set(['and', 'begin', 'case', 'else', 'elsif', 'if', 'next', 'not', 'or',
  'return', 'then', 'unless', 'until', 'when', 'while', 'yield']);
const RUBY_LOGICAL_WORDS = new Set(['and', 'or', 'not']);
const RUBY_HASH_ARGUMENT_KEYWORDS = new Set(['break', 'next', 'return', 'yield']);
const RUBY_COMMAND_CONTEXT_KEYWORDS = new Set(['and', 'begin', 'case', 'do', 'else', 'elsif', 'end', 'if', 'not', 'or',
  'then', 'unless', 'until', 'when', 'while']);
const RUBY_PATTERN_END_WORDS = new Set(['and', 'else', 'end', 'if', 'in', 'or', 'then', 'unless']);
const RUBY_PATTERN_DELIMITERS = new Map([['(', ')'], ['[', ']'], ['{', '}']]);
const RUBY_QUOTED_PATTERN_KEY = /(['"])([\p{ID_Start}_]\p{ID_Continue}*)\1:(?!:)/uy;
const RUBY_COMMAND_PART = /[ \t]*([\p{ID_Start}_]\p{ID_Continue}*[!?]?)/uy;
const RUBY_COMMAND_QUALIFIER = /(?:&?\.|::)/y;
const RUBY_COMMAND_SPACE = new RegExp(`${RUBY_COMMAND_TRIVIA}*`, 'y');
const RUBY_COMMAND_ARGUMENT_START = /[\p{ID_Start}_@$\d:'"\x60([{]/u;
const RUBY_IN_PATTERN = /in(?![\p{ID_Continue}:!?])/uy;
const RUBY_CONDITIONAL_SCOPES = new Set(['if', 'unless', 'until', 'while']);
const RUBY_CHAR_VALUE = /[^ \t\r\n\f\v\\]/uy;
const RUBY_CHAR_MODIFIERS = /(?:\\(?:[CM]-|c)){0,2}/y;
const RUBY_CHAR_CONTROL = /[ -~]/y;
const RUBY_CHAR_BRACED_ESCAPE = /\\u\{[ \t]*[\dA-Fa-f]{1,6}[ \t]*\}/uy;
const RUBY_CHAR_ESCAPE = /\\(?:u[\dA-Fa-f]{4}|x[\dA-Fa-f]{1,2}|[0-7]{1,3}|[^\r\n])/uy;
const RUBY_PUNCTUATION_GLOBALS = new Set([
  '!', '"', '$', '&', "'", '*', '+', ',', '.', '/', ':', ';', '<', '=', '>', '?', '@', '\\', '`', '~',
]);
const RUBY_GLOBAL_OPTION = /-\p{ID_Continue}/uy;
const RUBY_REGEXP_OPTIONS = /[imxounes]*/y;
const RUBY_REGEXP_INTERPOLATED_VARIABLE = /(?:@{1,2}[\p{ID_Start}_]|\$[\p{ID_Continue}_])/uy;
const RUBY_REGEXP_CAPTURE = /\(\?(?:<([\p{ID_Start}_]\p{ID_Continue}*)>|'([\p{ID_Start}_]\p{ID_Continue}*)')/uy;
const RUBY_REGEXP_GROUP_OPTIONS = /\(\?([imxadu]*)(?:-([imx]+))?([:)])/y;
const RUBY_MATCH_BOUNDARY_PUNCTUATION = /[\r\n,;)}\]?]|&&|\|\||=~/y;
const RUBY_MATCH_BOUNDARY_WORD = /(?:and|do|else|elsif|end|if|or|rescue|then|unless|until|while)(?![\p{ID_Continue}!?])/uy;
const RUBY_MATCH_HIGHER_PRECEDENCE = new Set(['+', '-', '*', '/', '%', '^', '~', '<', '>', '!']);
const RUBY_HEREDOC_HEAD = /<<([-~]?)(?:([\p{ID_Start}_]\p{ID_Continue}*)|'([^'\r\n]*)'|"([^"\r\n]*)"|`([^`\r\n]*)`)/uy;
const RUBY_DOCUMENTATION_BEGIN = /=begin(?=[ \t\r\n\f\v]|$)/y;
const RUBY_DOCUMENTATION_END = /=end(?=[ \t\r\n\f\v]|$)/y;

function rubyPercentFrame(content, index, ruby, knownOperand = false) {
  if (content[index] !== '%') return undefined;
  const form = content[index + 1];
  const explicitForm = /[qQwWiIrsx]/.test(form ?? '');
  const start = index + (explicitForm ? 2 : 1);
  const raw = content[start];
  // A percent delimiter is one non-alphanumeric ASCII byte.
  if (raw === undefined || raw.codePointAt(0) > 127 || /[a-zA-Z0-9]/.test(raw)) return undefined;
  if (!knownOperand && !rubyStartsLiteral(content, index, ruby, explicitForm || !isWhitespace(raw))) return undefined;
  const crlf = content.startsWith('\r\n', start);
  const delimiter = crlf ? '\n' : raw;
  return {
    delimiter, end: RUBY_PERCENT_PAIRS.get(delimiter) ?? delimiter, depth: 1,
    interpolates: !explicitForm || /[QWIrx]/.test(form), regexp: form === 'r', width: start - index + (crlf ? 2 : 1),
  };
}

function rubyStartsLiteral(content, index, ruby, allowCommand = true) {
  const prior = previousRubyNonSpace(content, index);
  if (ruby.literalEnd === prior + 1) return false;
  if (prior < 0 || '\r\n=([{:;,!~&|+-*/%^<>?'.includes(content[prior])) return true;
  if (content[prior] === '.' && content[prior - 1] === '.') return true;
  const { start, word } = rubyWordBefore(content, index);
  const qualifier = previousRubyNonSpace(content, start);
  const member = content[qualifier] === '.' ||
    (content[qualifier] === ':' && content[qualifier - 1] === ':');
  if (!member && RUBY_PERCENT_PREFIX_WORDS.has(word)) return true;
  if (!allowCommand || prior === index - 1 || !RUBY_COMMAND_NAME.test(word)) return false;
  return member || (!ruby.locals.has(word) && !RUBY_NON_COMMAND_VALUES.has(word) &&
    !'@$:'.includes(content[qualifier] ?? '\n'));
}

function advanceRubyCharacter(content, index, ruby) {
  if (!rubyStartsLiteral(content, index, ruby)) return undefined;
  const start = index + 1;
  const value = start + matchAt(RUBY_CHAR_MODIFIERS, content, start)[0].length;
  const raw = value === start ? RUBY_CHAR_VALUE : RUBY_CHAR_CONTROL;
  const character = matchAt(RUBY_CHAR_BRACED_ESCAPE, content, value)
    ?? matchAt(RUBY_CHAR_ESCAPE, content, value) ?? matchAt(raw, content, value);
  if (!character) return undefined;
  ruby.literalEnd = value + character[0].length;
  return ruby.literalEnd;
}

function rubyPunctuationGlobalEnd(content, index) {
  if (content[index] !== '$') return undefined;
  const name = content[index + 1];
  if (RUBY_PUNCTUATION_GLOBALS.has(name)) return index + 2;
  const option = name === '-' ? matchAt(RUBY_GLOBAL_OPTION, content, index + 1) : undefined;
  return option ? index + 1 + option[0].length : undefined;
}

function advanceRubyInterpolation(content, index, frames) {
  if (content[index] !== '#') return undefined;
  if (content[index + 1] === '{') {
    frames.push({ expressionDepth: 1 });
    return index + 2;
  }
  return rubyPunctuationGlobalEnd(content, index + 1);
}

function previousRubyNonSpace(content, index) {
  let prior = index - 1;
  while (content[prior] === ' ' || content[prior] === '\t') prior -= 1;
  return prior;
}

function rubyWordBefore(content, index) {
  const end = previousRubyNonSpace(content, index) + 1;
  let start = end;
  while (start > 0 && /[\p{ID_Continue}!?]/u.test(content[start - 1])) start -= 1;
  return { start, word: content.slice(start, end) };
}

function rubyMethodName(content, index) {
  return matchAt(RUBY_METHOD_IDENTIFIER, content, index)?.[0] ??
    RUBY_METHOD_OPERATORS.find((name) => content.startsWith(name, index));
}

function enterRubyMethodParameters(content, index, state, code) {
  const method = rubyMethodName(content, index);
  const end = index + (method?.length ?? 0);
  const start = end + matchAt(RUBY_COMMAND_SPACE, content, end)[0].length;
  const parenthesized = method && content[start] === '(';
  const bare = method && start !== end && matchAt(RUBY_BARE_PARAMETER_START, content, start);
  if (method) state.methodName = { start: index, end };
  enterRubyScope(state, 'end', [], true);
  if (parenthesized) openRubyParameterHeader(state, true).methodCode = code;
  else if (bare) openRubyParameterHeader(state, false).bare = { start, code };
  else if (method) openRubyEndlessMethod(content, end, state, code, state.delimiters.length);
}

function rubyMethodNameAfterSeparator(content, index) {
  const separator = matchAt(RUBY_METHOD_SEPARATOR, content, index)?.[0];
  return separator === undefined ? undefined : rubyPatternTriviaEnd(content, index + separator.length, true);
}

function enterRubyMethodScope(content, index, state, code) {
  const start = index + matchAt(RUBY_COMMAND_SPACE, content, index)[0].length;
  if (content[start] === '(') {
    state.methodReceivers ??= [];
    state.methodReceivers.push(state.delimiters.length);
    return;
  }
  const receiver = matchAt(RUBY_METHOD_RECEIVER, content, start);
  const qualifiedName = receiver && rubyMethodNameAfterSeparator(content, start + receiver[0].length);
  enterRubyMethodParameters(content, qualifiedName ?? start, state, code);
}

function closeRubyMethodReceiver(content, index, state, code) {
  if (state.methodReceivers?.at(-1) !== state.delimiters.length) return;
  state.methodReceivers.pop();
  const qualifiedName = rubyMethodNameAfterSeparator(content, index + 1);
  enterRubyMethodParameters(content, qualifiedName ?? index + 1, state, code);
}

function enterRubyScope(state, closing, names, isolated = false, loopAt = undefined) {
  const additions = [];
  const outer = isolated ? state.locals : undefined;
  if (isolated) state.locals = new Set();
  for (const name of names) {
    if (state.locals.has(name)) continue;
    state.locals.add(name);
    additions.push(name);
  }
  const parent = state.scopes.at(-1);
  const localAdditions = isolated ? undefined : parent?.localAdditions;
  const numberedParameters = !isolated && parent?.numberedParameters;
  state.scopes.push({
    closing, additions, outer, loopAt, loopDepth: state.delimiters.length,
    localAdditions, delimiterFloor: parent?.delimiterFloor, numberedParameters,
  });
}

function enterRubyBlockScope(state, closing, names, numberedParameters) {
  enterRubyScope(state, closing, names);
  const scope = state.scopes.at(-1);
  scope.localAdditions = scope.additions;
  scope.delimiterFloor = state.delimiters.length;
  scope.numberedParameters = numberedParameters;
}

function enterRubyBlockFromHeader(content, index, state, closing) {
  const opening = matchAt(RUBY_BLOCK_PARAMETER_OPEN, content, index);
  enterRubyBlockScope(state, closing, [], opening === null);
  if (opening) openRubyParameterHeader(state, false, index + opening[0].length - 1);
}

function leaveRubyScope(state, closing) {
  const scope = state.scopes.at(-1);
  if (scope?.closing !== closing) return;
  state.scopes.pop();
  if (scope.outer) {
    state.locals = scope.outer;
  } else {
    for (const name of scope.additions) state.locals.delete(name);
  }
}

function enterRubyLambda(content, index, state) {
  const start = index + 2;
  const first = start + matchAt(RUBY_HEADER_SPACE, content, start)[0].length;
  const numberedParameters = content[first] === '{' || matchAt(SOURCE_IDENTIFIER, content, first)?.[0] === 'do';
  enterRubyBlockScope(state, undefined, [], numberedParameters);
  const scope = state.scopes.at(-1);
  scope.outer = state.locals;
  // A lambda captures visible bindings and owns its new parameter and body locals.
  state.locals = new Set(scope.outer);
  state.continuesStatement = false;
  scope.lambdaPending = true;
  openRubyParameterHeader(state, content[first] === '(');
  return start;
}

function openRubyParameterHeader(state, parenthesized, openingPipe) {
  const scope = state.scopes.at(-1);
  scope.parameterHeader = {
    depth: state.delimiters.length + Number(parenthesized), nested: 0, expectsName: true, openingPipe,
  };
  return scope.parameterHeader;
}

function openRubyLambdaBody(state, closing) {
  const scope = state.scopes.at(-1);
  if (!scope?.lambdaPending || scope.delimiterFloor !== state.delimiters.length) return false;
  scope.lambdaPending = false;
  scope.parameterHeader = undefined;
  scope.closing = closing;
  return true;
}

function activeRubyBareHeader(header, index, code) {
  return header.bare.code === code && index >= header.bare.start;
}

function closeRubyBareParameterHeader(content, index, state, code) {
  const scope = state.scopes.at(-1);
  const header = scope?.parameterHeader;
  if (!header?.bare || header.depth !== state.delimiters.length || !activeRubyBareHeader(header, index, code)) return;
  if (rubyBareParameterListEnds(content, index, state, code, header.bare)) scope.parameterHeader = undefined;
}

function rubyBareParameterListEnds(content, index, state, code, bare) {
  const char = content[index];
  if (char === ';') return true;
  if (!'\r\n'.includes(char) || state.continuesStatement) return false;
  if (rubyCodeEndBeforeLineBreak(content, index, code) === bare.shortEnd) return true;
  return rubyExpressionEndsAtLineBreak(content, index, code, state) && !rubyExpressionContinuesAfterLineBreak(content, index);
}

function recordRubyParameterName(content, index, state, header) {
  const char = content[index];
  if (isWhitespace(char) || rubyEscapedNewlineEnd(content, index) !== undefined) return;
  if (char === '(') {
    header.depth += 1;
    header.nested += 1;
    return;
  }
  if ('*&'.includes(char)) {
    if (header.bare) header.bare.shortEnd = index + 1;
    return;
  }
  if (header.bare && content.startsWith('...', index)) header.bare.shortEnd = index + 3;
  const name = matchAt(SOURCE_IDENTIFIER, content, index)?.[0];
  if (name && name !== 'do' && RUBY_LOCAL_NAME.test(name)) addRubyEnclosingLocal(state, name);
  const end = index + (name?.length ?? 0);
  if (header.bare && content[end] === ':' && content[end + 1] !== ':') header.bare.shortEnd = end + 1;
  header.expectsName = false;
}

function openRubyEndlessMethod(content, index, ruby, code, depth) {
  const equal = index + matchAt(RUBY_COMMAND_SPACE, content, index)[0].length;
  if (!matchAt(RUBY_PARALLEL_ASSIGNMENT, content, equal)) return;
  ruby.scopes.at(-1).endlessMethod = { code, depth, start: rubyPatternTriviaEnd(content, equal + 1, true) };
}

function recordRubyParameter(content, index, state, code) {
  // The main scanner tracks default expressions and skips literal contents before this step.
  const scope = state.scopes.at(-1);
  const header = scope?.parameterHeader;
  if (!header || header.depth !== state.delimiters.length || index === header.openingPipe) return;
  if (header.bare && !activeRubyBareHeader(header, index, code)) return;
  const char = content[index];
  if (',;'.includes(char)) {
    header.expectsName = true;
  } else if (header.nested === 0 && (char === ')' || (header.openingPipe !== undefined && char === '|'))) {
    scope.parameterHeader = undefined;
    if (header.methodCode === code) openRubyEndlessMethod(content, index + 1, state, code, header.depth - 1);
  } else if (char === ')') {
    header.depth -= 1;
    header.nested -= 1;
    header.expectsName = false;
  } else if (header.expectsName) recordRubyParameterName(content, index, state, header);
}

function enterRubyDoScope(content, end, state) {
  if (openRubyLambdaBody(state, 'end')) return;
  const loop = state.scopes.at(-1);
  if (loop?.loopAt !== undefined) {
    loop.loopAt = undefined;
    return;
  }
  enterRubyBlockFromHeader(content, end, state, 'end');
}

function advanceRubyBindingTarget(match, targets) {
  const [, operator, name] = match;
  if (name) return advanceRubyBindingName(name, targets);
  if (operator === '(' && targets.needsTarget) {
    targets.depth += 1;
    targets.trailing = false;
  } else if (operator === ')' && targets.depth > 0 && (!targets.needsTarget || targets.trailing)) {
    targets.depth -= 1;
    targets.needsTarget = false;
  } else if (operator === ',' && (!targets.needsTarget || targets.splat)) {
    targets.needsTarget = true;
    targets.trailing = true;
  } else if (operator === '*' && targets.needsTarget && !targets.splat) {
    targets.splat = true;
    targets.trailing = true;
    targets.parallel = true;
    return true;
  } else return false;
  targets.splat = false;
  targets.parallel = true;
  return true;
}

function advanceRubyBindingName(name, targets, local = true) {
  if (!targets.needsTarget) return false;
  if (local && RUBY_LOCAL_NAME.test(name)) targets.names.push(name);
  targets.needsTarget = false;
  targets.splat = false;
  return true;
}

function rubyBindingTargetSuffix(content, start, targets) {
  let cursor = start;
  while (cursor < content.length) {
    const next = rubyPatternTriviaEnd(content, cursor, targets.depth > 0);
    if (content[next] === '[') return { cursor: next, indexed: true };
    const member = matchAt(RUBY_METHOD_SEPARATOR, content, next);
    const name = member && matchAt(SOURCE_IDENTIFIER, content, next + member[0].length);
    if (!name) break;
    cursor = SOURCE_IDENTIFIER.lastIndex;
  }
  return { cursor, indexed: false };
}

function rubyBindingToken(content, index, targets) {
  const match = matchAt(RUBY_BINDING_TARGET, content, index);
  if (!match) return undefined;
  const end = index + match[0].length;
  if (!match[2] || !targets.needsTarget) {
    return advanceRubyBindingTarget(match, targets) ? { cursor: end } : undefined;
  }
  const suffix = rubyBindingTargetSuffix(content, end, targets);
  advanceRubyBindingName(match[2], targets, suffix.cursor === end && !suffix.indexed);
  return suffix;
}

function rubyBindingTargets(content, start, separator, state, resumedTargets) {
  const targets = resumedTargets ?? { depth: 0, needsTarget: true, names: [], parallel: false };
  let cursor = start;
  while (cursor < content.length) {
    if ((!targets.needsTarget || targets.trailing) && targets.depth === 0 && matchAt(separator, content, cursor)) {
      return { names: targets.names, end: separator.lastIndex, parallel: targets.parallel };
    }
    cursor = rubyPatternTriviaEnd(content, cursor, targets.depth > 0 || targets.trailing === true);
    state.parallelScanned = cursor;
    const token = rubyBindingToken(content, cursor, targets);
    if (!token) return undefined;
    if (token.indexed) return { opening: token.cursor, targets };
    cursor = token.cursor;
  }
  return undefined;
}

function addRubyEnclosingLocal(state, name) {
  if (state.locals.has(name)) return;
  state.locals.add(name);
  state.scopes.at(-1)?.localAdditions?.push(name);
}

function enterRubyForScope(content, start, state, code) {
  enterRubyScope(state, 'end', [], false, start);
  const loop = state.scopes.at(-1);
  const candidate = rubyBindingTargets(content, start, RUBY_FOR_SEPARATOR, state);
  retainRubyBindingCandidate(candidate, state, code, loop);
}

function openRubyRescueHeader(state, qualifier, code) {
  // A postfix rescue expression has no exception binding.
  if (!'\r\n;'.includes(qualifier ?? '\n')) return;
  code.rescueHeaders ??= [];
  code.rescueHeaders.push({ depth: state.delimiters.length, scopeDepth: state.scopes.length });
}

function rubyRescueHeaderEnds(content, index, code, ruby) {
  if (')]}'.includes(content[index])) return true;
  if (matchAt(RUBY_RESCUE_THEN, content, index) &&
      !'.:@$'.includes(content[previousRubyNonSpace(content, index)] ?? '\n')) return true;
  return rubyExpressionEndsAtStatementBoundary(content, index, code, ruby);
}

function advanceRubyRescueHeader(content, index, code, ruby) {
  const header = code.rescueHeaders?.at(-1);
  if (!header || header.depth !== ruby.delimiters.length || header.scopeDepth !== ruby.scopes.length) return undefined;
  if (rubyRescueHeaderEnds(content, index, code, ruby)) {
    code.rescueHeaders.pop();
    return undefined;
  }
  if (code.rubyPattern || !content.startsWith('=>', index)) return undefined;
  const start = rubyPatternTriviaEnd(content, index + 2, true);
  const target = matchAt(RUBY_METHOD_RECEIVER, content, start)?.[0];
  if (!target || !matchAt(RUBY_RESCUE_BODY, content, start + target.length)) return undefined;
  // The ordinary scanner reaches this token after any exception arguments or literals.
  code.rescueHeaders.pop();
  if (RUBY_LOCAL_NAME.test(target)) addRubyEnclosingLocal(ruby, target);
  return index + 2;
}

function rubyClassOperator(content, index) {
  const first = index + matchAt(RUBY_COMMAND_SPACE, content, index)[0].length;
  if (content.startsWith('<<', first)) return { index: first, width: 2 };
  const name = matchAt(RUBY_HEADER_CONSTANT, content, index);
  if (!name) return undefined;
  const end = index + name[0].length;
  const operator = end + matchAt(RUBY_COMMAND_SPACE, content, end)[0].length;
  return content[operator] === '<' ? { index: operator, width: 1 } : undefined;
}

function openRubyClassScope(content, index, state, code) {
  const operator = rubyClassOperator(content, index);
  if (!operator) {
    enterRubyScope(state, 'end', [], true);
    return;
  }
  code.classHeaders ??= [];
  code.classHeaders.push({
    operator, start: rubyPatternTriviaEnd(content, operator.index + operator.width, true),
    depth: state.delimiters.length, scopeDepth: state.scopes.length,
  });
}

function rubyMethodSuffix(content, index) {
  const { start, word } = rubyWordBefore(content, index + 1);
  return start < index && RUBY_COMMAND_NAME.test(word) && !'@$'.includes(content[start - 1] ?? '\n');
}

function rubyOperatorNameEnds(content, end, ternaryColon) {
  return RUBY_METHOD_OPERATORS.some((operator) => {
    const start = end - operator.length;
    if (start < 0 || !content.startsWith(operator, start)) return false;
    const previous = previousRubyNonSpace(content, start);
    const qualifier = content[previous];
    if (qualifier === '.') return content[previous - 1] !== '.';
    return qualifier === ':' && previous !== ternaryColon &&
      (previous === start - 1 || content[previous - 1] === ':');
  });
}

function rubyPunctuationStartsOperand(content, previous, code, ruby) {
  if (ruby.literalEnd === previous + 1) return false;
  const operator = content[previous] ?? '\n';
  if (code.ternaryColon === previous) return true;
  if ('\r\n([{;,'.includes(operator)) return true;
  if (operator === '.') return content[previous - 1] === '.';
  if (!'=!?~&|+-*/%^<>'.includes(operator)) return false;
  if ('!?'.includes(operator) && rubyMethodSuffix(content, previous)) return false;
  return !rubyOperatorNameEnds(content, previous + 1, code.ternaryColon);
}

function rubyLogicalWordStartsOperand(content, index) {
  const { start, word } = rubyWordBefore(content, index);
  const qualifier = content[previousRubyNonSpace(content, start)];
  return RUBY_LOGICAL_WORDS.has(word) && !'.:@$'.includes(qualifier ?? '\n');
}

function startsRubyConditionalScope(content, word, index, state, code, previous) {
  if (!RUBY_CONDITIONAL_SCOPES.has(word)) return false;
  if (index === state.statementStart && rubyWordBefore(content, index).word !== 'end') return true;
  return rubyPunctuationStartsOperand(content, previous, code, state) || rubyLogicalWordStartsOperand(content, index);
}

function advanceRubyScopeWord(content, index, end, word, state, previous, code) {
  if (content[end] === ':' || content[end] === '?' || content[end] === '!') return;
  if (word === 'def') {
    enterRubyMethodScope(content, end, state, code);
  } else if (word === 'class') {
    openRubyClassScope(content, end, state, code);
  } else if (word === 'module') {
    enterRubyScope(state, 'end', [], true);
  } else if (word === 'end') {
    leaveRubyScope(state, 'end');
  } else if (word === 'do') {
    enterRubyDoScope(content, end, state);
  } else if (word === 'for') {
    enterRubyForScope(content, end, state, code);
  } else if (word === 'rescue') {
    openRubyRescueHeader(state, content[previous], code);
  } else if (RUBY_NESTED_SCOPES.has(word) || startsRubyConditionalScope(content, word, index, state, code, previous)) {
    const loopAt = word === 'until' || word === 'while' ? end : undefined;
    enterRubyScope(state, 'end', [], false, loopAt);
  }
}

function retainRubyBindingCandidate(candidate, state, code, loop) {
  if (!candidate) return;
  if (candidate.opening !== undefined) {
    state.bindingReceivers ??= [];
    state.bindingReceivers.push({ ...candidate, code, loop });
  } else if (loop) {
    // A for loop uses its enclosing local scope, including after its end.
    loop.loopAt = candidate.end;
    for (const name of candidate.names) addRubyEnclosingLocal(state, name);
  } else if (candidate.parallel) state.parallelAssignment = candidate;
}

function advanceRubyBindingReceiver(content, index, state, code, receiver) {
  if (receiver.code !== code) return;
  if (receiver.depth === undefined) {
    if (index === receiver.opening) receiver.depth = state.delimiters.length;
    else if (index > receiver.opening) state.bindingReceivers.pop();
    return;
  }
  if (content[index] !== ']' || state.delimiters.length !== receiver.depth + 1 ||
      state.delimiters.at(-1)?.close !== ']') return;
  const { targets, loop } = receiver;
  const suffix = rubyBindingTargetSuffix(content, index + 1, targets);
  state.bindingReceivers.pop();
  const separator = loop ? RUBY_FOR_SEPARATOR : RUBY_ASSIGNMENT_TARGET_END;
  const candidate = suffix.indexed ? { opening: suffix.cursor, targets } :
    rubyBindingTargets(content, suffix.cursor, separator, state, targets);
  retainRubyBindingCandidate(candidate, state, code, loop);
}

function rubyParallelBindingContext(state) {
  if (state.listDepth === 0) return true;
  const delimiter = state.delimiters.at(-1);
  return delimiter?.close === ')' && !delimiter.associations;
}

function recordRubyParallelAssignment(content, index, state, code) {
  // The ordinary lexer tracks brackets inside expressions and skips literal and comment contents.
  const receiver = state.bindingReceivers?.at(-1);
  if (receiver) {
    advanceRubyBindingReceiver(content, index, state, code, receiver);
    if (state.bindingReceivers.length > 0) return;
  }
  const assignment = state.parallelAssignment;
  if (assignment?.end === index + 1) {
    for (const name of assignment.names) addRubyEnclosingLocal(state, name);
    state.parallelAssignment = undefined;
    return;
  }
  if (assignment || !rubyParallelBindingContext(state) || index < (state.parallelScanned ?? 0)) return;
  const previous = previousRubyNonSpace(content, index);
  // A comma inside an argument or array list separates expressions.
  if (index !== state.statementStart && !'\r\n;{('.includes(content[previous] ?? '\n')) return;
  const candidate = rubyBindingTargets(content, index, RUBY_ASSIGNMENT_TARGET_END, state);
  retainRubyBindingCandidate(candidate, state, code);
}

function recordRubyNumberedParameter(word, next, state) {
  if (next !== ':' && state.scopes.at(-1)?.numberedParameters && RUBY_NUMBERED_PARAMETER.test(word)) {
    addRubyEnclosingLocal(state, word);
  }
}

function rubyQualifiedName(content, previous, code) {
  const qualifier = content[previous];
  if (qualifier === '.') return content[previous - 1] !== '.';
  if (qualifier === ':') return code.ternaryColon !== previous;
  return qualifier === '@' || qualifier === '$';
}

function recordRubyLocal(content, index, state, code) {
  const word = matchAt(SOURCE_IDENTIFIER, content, index)?.[0];
  if (!word) return undefined;
  const end = index + word.length;
  const previous = previousRubyNonSpace(content, index);
  if (rubyQualifiedName(content, previous, code) || word.startsWith('$')) return end;
  recordRubyNumberedParameter(word, content[end], state);
  if (!state.parallelAssignment && matchAt(RUBY_LOCAL_ASSIGNMENT, content, rubyPatternTriviaEnd(content, end, false))) {
    addRubyEnclosingLocal(state, word);
    return end;
  }
  if ((word === 'alias' || word === 'undef') && !'!?:'.includes(content[end] ?? '\n')) {
    code.methodNameOperands = word === 'alias' ? { remaining: 2 } : { list: true };
    return end;
  }
  if (word === 'BEGIN' || word === 'END') {
    const brace = rubyPatternTriviaEnd(content, end, false);
    if (content[brace] === '{') code.enclosingScopeBrace = brace;
  }
  advanceRubyScopeWord(content, index, end, word, state, previous, code);
  // A condition or same-line branch can begin a command with hash arguments.
  if (RUBY_COMMAND_CONTEXT_KEYWORDS.has(word) && !'!?:'.includes(content[end] ?? '\n')) {
    state.statementStart = end + matchAt(RUBY_COMMAND_SPACE, content, end)[0].length;
  }
  return end;
}

function rubyStartsGroupedExpression(content, index) {
  const prior = previousRubyNonSpace(content, index);
  if (prior < 0 || '\r\n=([{,;!~&|+-*/%^<>?:'.includes(content[prior])) return true;
  return RUBY_EXPRESSION_PREFIXES.has(rubyWordBefore(content, index).word);
}

function advanceRubyDelimiter(content, index, ruby, lambdaBody) {
  const char = content[index];
  const close = RUBY_PATTERN_DELIMITERS.get(char);
  if (!close) {
    if (ruby.delimiters.at(-1)?.close === char) ruby.delimiters.pop();
    return;
  }
  const grouped = !lambdaBody && rubyStartsGroupedExpression(content, index);
  const associations = char === '[' || (char === '{' ? grouped : !grouped);
  if (char === '(' && grouped && index < (ruby.parallelScanned ?? 0)) {
    // The outer target probe can stop inside a separate grouped expression.
    ruby.parallelScanned = index + 1;
  }
  if (char === '{' && !associations) ruby.statementStart = index + 1;
  ruby.delimiters.push({ close, associations });
}

function rubyCommandArgument(content, start, ruby) {
  const first = matchAt(RUBY_COMMAND_PART, content, start);
  if (!first) return undefined;
  let end = start + first[0].length;
  let qualified = false;
  while (matchAt(RUBY_COMMAND_QUALIFIER, content, end)) {
    const next = RUBY_COMMAND_QUALIFIER.lastIndex;
    const member = matchAt(RUBY_COMMAND_PART, content, next);
    if (!member) return undefined;
    qualified = true;
    end = next + member[0].length;
  }
  const name = first[1];
  if (!qualified && !RUBY_HASH_ARGUMENT_KEYWORDS.has(name) &&
      (ruby.locals.has(name) || RUBY_EXPRESSION_PREFIXES.has(name))) return undefined;
  const argument = end + matchAt(RUBY_COMMAND_SPACE, content, end)[0].length;
  return argument === end ? undefined : argument;
}

function rubyCommandHash(content, index, ruby) {
  const argument = rubyCommandArgument(content, ruby.statementStart, ruby);
  if (argument === undefined || argument >= index) return false;
  const char = content[argument];
  return RUBY_COMMAND_ARGUMENT_START.test(char) ||
    ('+-/%*&'.includes(char) && !isWhitespace(content[argument + 1]));
}

// Ruby also uses => for associations in hashes and arguments. Blocks start a new statement context.
function startsRubyRightwardPattern(content, index, code, ruby) {
  const floor = Math.max(code.delimiterFloor ?? 0, ruby.scopes.at(-1)?.delimiterFloor ?? 0);
  const enclosing = ruby.delimiters.length > floor ? ruby.delimiters.at(-1) : undefined;
  return !enclosing?.associations && !rubyCommandHash(content, index, ruby);
}

function rubyPatternOperatorWidth(content, index, code, ruby) {
  if (content.startsWith('=>', index) && startsRubyRightwardPattern(content, index, code, ruby)) return 2;
  if (!content.startsWith('in', index) || !sourceTokenBoundary(content, index) ||
      !matchAt(RUBY_IN_PATTERN, content, index)) return 0;
  // A for-loop separator and a qualified method name are not match operators.
  if (ruby.scopes.at(-1)?.loopAt === index + 2) return 0;
  return '.:@$'.includes(content[previousRubyNonSpace(content, index)] ?? '\n') ? 0 : 2;
}

function rubyEscapedNewlineEnd(content, index) {
  if (content[index] !== '\\') return undefined;
  if (content[index + 1] === '\n') return index + 2;
  return content.startsWith('\r\n', index + 1) ? index + 3 : undefined;
}

function rubyPatternTriviaEnd(content, index, delimited) {
  let cursor = index;
  while (cursor < content.length) {
    const continued = rubyEscapedNewlineEnd(content, cursor);
    const char = content[cursor];
    if (continued !== undefined) cursor = continued;
    else if (!delimited && '\r\n'.includes(char)) break;
    else if (isWhitespace(char)) cursor += 1;
    else if (char === '#') {
      const newline = content.indexOf('\n', cursor);
      cursor = newline === -1 ? content.length : newline;
    } else break;
  }
  return cursor;
}

function recordRubyPatternKey(content, end, name, pattern, ruby) {
  const next = rubyPatternTriviaEnd(content, end, pattern.delimiters.length > 0);
  const char = content[next];
  const nextWord = matchAt(SOURCE_IDENTIFIER, content, next)?.[0];
  const shorthand = char === undefined || '\r\n,;)]}'.includes(char) || RUBY_PATTERN_END_WORDS.has(nextWord);
  if (shorthand && RUBY_LOCAL_NAME.test(name)) addRubyEnclosingLocal(ruby, name);
  pattern.expectsOperand = !shorthand;
  return end;
}

function rubyPatternWordEnd(content, index, word, pattern, ruby) {
  const end = index + word.length;
  const captures = !pattern.pinned && !pattern.symbol && !pattern.delimiters.at(-1)?.pinned;
  const label = content[end] === ':' && content[end + 1] !== ':';
  pattern.expectsOperand = false;
  pattern.pinned = false;
  pattern.symbol = false;
  if (!captures) return end;
  if (label) return recordRubyPatternKey(content, end + 1, word, pattern, ruby);
  if (RUBY_LOCAL_NAME.test(word) && !RUBY_NON_COMMAND_VALUES.has(word) &&
      !'.:@$'.includes(content[index - 1] ?? '\n') && !'!?'.includes(content[end] ?? '\n')) {
    addRubyEnclosingLocal(ruby, word);
  }
  return end;
}

function advanceRubyPatternValue(content, index, word, pattern, ruby) {
  const char = content[index];
  if (word) return rubyPatternWordEnd(content, index, word, pattern, ruby);
  if (char === '^') pattern.pinned = true;
  if (char === ':') pattern.symbol = true;
  pattern.expectsOperand = ',:|^*'.includes(char) || content.startsWith('=>', index);
  if (content.startsWith('=>', index)) return index + 2;
  return index + 1;
}

function rubyPatternEnds(content, index, word, pattern) {
  if (pattern.delimiters.length > 0) return false;
  const char = content[index];
  if (';)]}'.includes(char)) return true;
  if (!pattern.symbol && RUBY_PATTERN_END_WORDS.has(word) && content[index + word.length] !== ':') return true;
  return '\r\n'.includes(char) && !pattern.expectsOperand;
}

function advanceRubyPattern(content, index, pattern, ruby) {
  const char = content[index];
  const word = sourceTokenBoundary(content, index) ? matchAt(SOURCE_IDENTIFIER, content, index)?.[0] : undefined;
  if (rubyPatternEnds(content, index, word, pattern)) return undefined;
  const continued = rubyEscapedNewlineEnd(content, index);
  if (continued !== undefined) return continued;
  if (isWhitespace(char)) return index + 1;
  const close = RUBY_PATTERN_DELIMITERS.get(char);
  if (close) {
    const pinned = pattern.pinned || pattern.delimiters.at(-1)?.pinned;
    pattern.delimiters.push({ close, pinned });
    pattern.pinned = false;
  } else if (pattern.delimiters.at(-1)?.close === char) {
    pattern.delimiters.pop();
    pattern.expectsOperand = false;
  } else {
    return advanceRubyPatternValue(content, index, word, pattern, ruby);
  }
  return index + 1;
}

function rubyBacktickStartsShortLiteral(content, index) {
  const before = previousRubyNonSpace(content, index);
  if (before < 0) return true;
  const prior = content[before];
  if ('\r\n=([{;,!~&|+-*/%^<>?:'.includes(prior)) return true;
  if (content[index] !== ':' || before === index - 1) return false;
  // A bare command can take a backtick symbol as its first argument.
  const command = rubyWordBefore(content, index);
  const boundary = previousRubyNonSpace(content, command.start);
  return /^[\p{ID_Start}_]/u.test(command.word) &&
    (boundary < 0 || '\r\n=([{;,'.includes(content[boundary]));
}

function rubyBacktickStartsLiteral(content, index) {
  const prior = previousRubyNonSpace(content, index);
  const prefix = content[prior];
  if (prefix === '.' && content[prior - 1] !== '.') return false;
  if (prefix === ':' && content[prior - 1] === ':') return false;
  if (prior === index - 1 && (prefix === ':' || prefix === '?')) {
    // In a value position :` and ?` are symbol and character tokens.
    // A label or ternary separator can instead introduce a command literal.
    return !rubyBacktickStartsShortLiteral(content, prior);
  }

  const previous = rubyWordBefore(content, index);
  const name = ['alias', 'def', 'undef'].includes(previous.word)
    ? previous : rubyWordBefore(content, previous.start);
  if (name !== previous && name.word !== 'alias') return true;
  const beforeName = content[previousRubyNonSpace(content, name.start)];
  return beforeName === '.' || beforeName === ':';
}

function rubyRegexpCommentEnd(content, index, end, closer) {
  for (let cursor = index; cursor < end; cursor += 1) {
    if (content[cursor] === '\\') cursor += 1;
    else if (content[cursor] === closer) return cursor;
  }
  return end;
}

function advanceRubyRegexpGroup(content, index, groups, names) {
  const options = matchAt(RUBY_REGEXP_GROUP_OPTIONS, content, index);
  const extended = options?.[2]?.includes('x') ? false : Boolean(options?.[1].includes('x') || groups.at(-1));
  if (options?.[3] === ')') groups[groups.length - 1] = extended;
  else groups.push(extended);
  if (options) return index + options[0].length - 1;
  const capture = matchAt(RUBY_REGEXP_CAPTURE, content, index);
  const name = capture?.[1] ?? capture?.[2];
  if (!name || !RUBY_LOCAL_NAME.test(name)) return index;
  names.add(name);
  return index + capture[0].length - 1;
}

function rubyRegexpClassCharacter(content, index, classes) {
  const char = content[index];
  const opening = classes.at(-1);
  if (char === '[') classes.push(index);
  else if (opening === undefined) return false;
  else if (char === ']') {
    const firstMember = content[opening + 1] === '^' ? opening + 2 : opening + 1;
    if (index !== firstMember) classes.pop();
  }
  return true;
}

function advanceRubyRegexpCapture(content, index, end, regexp) {
  const { groups, classes, names } = regexp;
  const char = content[index];
  if (char === '\\') return index + 2;
  if (rubyRegexpClassCharacter(content, index, classes)) return index + 1;
  if (char === '#' && groups.at(-1)) return rubyRegexpCommentEnd(content, index + 1, end, '\n') + 1;
  if (content.startsWith('(?#', index)) return rubyRegexpCommentEnd(content, index + 3, end, ')') + 1;
  if (char === '(') return advanceRubyRegexpGroup(content, index, groups, names) + 1;
  if (char === ')' && groups.length > 1) groups.pop();
  return index + 1;
}

function rubyRegexpCaptureNames(content, start, end, options) {
  const regexp = { groups: [options.includes('x')], classes: [], names: new Set() };
  let index = start;
  while (index < end) {
    index = advanceRubyRegexpCapture(content, index, end, regexp);
  }
  return regexp.names;
}

function rubyRegexpMatchLeft(content, start) {
  const prior = previousRubyNonSpace(content, start);
  const char = content[prior];
  if (char === '|' || char === '&') return content[prior - 1] === char;
  if (char === '=') return !'=!<>'.includes(content[prior - 1] ?? '\n');
  return !RUBY_MATCH_HIGHER_PRECEDENCE.has(char);
}

function recordRubyRegexpMatch(content, index, end, frame, frames) {
  if (frame.dynamic || !rubyRegexpMatchLeft(content, frame.start)) return;
  const operator = rubyPatternTriviaEnd(content, end, false);
  if (!content.startsWith('=~', operator)) return;
  const names = rubyRegexpCaptureNames(content, frame.body, index, content.slice(index + 1, end));
  if (names.size === 0) return;
  const code = frames.at(-1);
  code.regexpMatches ??= [];
  const { ruby } = frames[0];
  const rhs = rubyPatternTriviaEnd(content, operator + 2, true);
  code.regexpMatches.push({ rhs, names, depth: ruby.delimiters.length, scopeDepth: ruby.scopes.length });
}

function rubyRegexpMatchBoundary(content, index, code, ruby) {
  const boundary = matchAt(RUBY_MATCH_BOUNDARY_PUNCTUATION, content, index) ??
    matchAt(RUBY_MATCH_BOUNDARY_WORD, content, index);
  if (!boundary) return false;
  if ('\r\n'.includes(boundary[0])) {
    return rubyExpressionEndsAtLineBreak(content, index, code, ruby);
  }
  if (boundary[0] === '?') return sourceTokenBoundary(content, index);
  if (!RUBY_LOCAL_NAME.test(boundary[0])) return true;
  return sourceTokenBoundary(content, index) && !'.:@$'.includes(content[previousRubyNonSpace(content, index)] ?? '\n');
}

function rubyCodeEndBeforeLineBreak(content, index, code) {
  const comment = code.expressionComment;
  return previousRubyNonSpace(content, comment?.end === index ? comment.start : index) + 1;
}

function rubyExpressionEndsAtLineBreak(content, index, code, ruby) {
  if (ruby.continuesStatement) return false;
  const end = rubyCodeEndBeforeLineBreak(content, index, code);
  if (ruby.literalEnd === end) return true;
  return !'+-*/%&|^~=<>!.:'.includes(content[end - 1] ?? '\n');
}

function rubyExpressionEndsAtStatementBoundary(content, index, code, ruby) {
  const char = content[index];
  if (char === ';') return true;
  if (!'\r\n'.includes(char) || !rubyExpressionEndsAtLineBreak(content, index, code, ruby)) return false;
  return !rubyExpressionContinuesAfterLineBreak(content, index);
}

function rubyExpressionContinuesAfterLineBreak(content, index) {
  const next = rubyPatternTriviaEnd(content, index, true);
  return content.startsWith('&.', next) || (content[next] === '.' && !content.startsWith('..', next));
}

function rubyClassHeaderAtBoundary(header, index, ruby) {
  return header !== undefined && index > header.start &&
    header.depth === ruby.delimiters.length && header.scopeDepth === ruby.scopes.length;
}

function rubyEndlessMethodAtBoundary(method, index, code, ruby) {
  return method !== undefined && method.code === code && index > method.start && method.depth === ruby.delimiters.length;
}

function rubyEndlessMethodEnds(content, index, code, ruby) {
  if (')]}'.includes(content[index])) return true;
  const word = content[index] === 'e' && matchAt(SOURCE_IDENTIFIER, content, index)?.[0];
  if (word === 'end' && sourceTokenBoundary(content, index) &&
      !'.:@$'.includes(content[previousRubyNonSpace(content, index)] ?? '\n')) return true;
  return rubyExpressionEndsAtStatementBoundary(content, index, code, ruby);
}

function advanceRubyEndlessMethod(content, index, code, ruby) {
  const method = ruby.scopes.at(-1)?.endlessMethod;
  if (!rubyEndlessMethodAtBoundary(method, index, code, ruby) || !rubyEndlessMethodEnds(content, index, code, ruby)) return;
  if (ruby.pendingHeredocs.length) method.separatorBeforeHeredoc = true;
  else leaveRubyScope(ruby, 'end');
}

function enterRubyClassBody(code, ruby) {
  code.classHeaders.pop();
  enterRubyScope(ruby, 'end', [], true);
}

function advanceRubyClassHeader(content, index, code, ruby) {
  const header = code.classHeaders?.at(-1);
  if (!header) return undefined;
  if (index === header.operator.index) return index + header.operator.width;
  if (rubyClassHeaderAtBoundary(header, index, ruby) && rubyExpressionEndsAtStatementBoundary(content, index, code, ruby)) {
    if (ruby.pendingHeredocs.length) header.separatorBeforeHeredoc = true;
    else enterRubyClassBody(code, ruby);
  }
  return undefined;
}

function finishRubyRegexpMatches(content, index, code, ruby) {
  const match = code.regexpMatches?.at(-1);
  if (!match || match.rhs >= index || match.depth !== ruby.delimiters.length ||
      match.scopeDepth !== ruby.scopes.length || !rubyRegexpMatchBoundary(content, index, code, ruby)) return;
  // The match makes names visible after parsing its right-hand expression.
  code.regexpMatches.pop();
  for (const name of match.names) addRubyEnclosingLocal(ruby, name);
}

function closeRubyDelimitedLiteral(content, index, frame, frames) {
  const end = index + 1;
  frame.depth -= 1;
  if (frame.depth > 0) return end;
  frames.pop();
  const { ruby } = frames[0];
  // Ruby requires escaping the literal delimiter inside a regexp class
  // as well. Regexp option letters are part of the completed literal.
  ruby.literalEnd = frame.regexp ? end + matchAt(RUBY_REGEXP_OPTIONS, content, end)[0].length : end;
  if (frame.regexp) recordRubyRegexpMatch(content, index, ruby.literalEnd, frame, frames);
  return ruby.literalEnd;
}

function advanceRubyDelimitedLiteral(content, index, frame, frames) {
  const char = content[index];
  if (char === frame.end) return closeRubyDelimitedLiteral(content, index, frame, frames);
  const { ruby } = frames[0];
  // A deferred heredoc body starts on the next line even if the rest of the
  // header contains a string escape.
  if (char === '\\' && ruby.pendingHeredocs.length && content[index + 1] === '\n') return index + 1;
  if (char === '\\') return Math.min(index + 2, content.length);
  const interpolation = frame.interpolates ? advanceRubyInterpolation(content, index, frames) : undefined;
  if (frame.regexp && char === '#' && (interpolation !== undefined ||
      matchAt(RUBY_REGEXP_INTERPOLATED_VARIABLE, content, index + 1))) {
    frame.dynamic = true;
  }
  if (interpolation !== undefined) return interpolation;
  if (char === frame.delimiter) frame.depth += 1;
  return index + 1;
}

function enqueueRubyHeredoc(content, index, ruby) {
  const head = matchAt(RUBY_HEREDOC_HEAD, content, index);
  if (!head || !rubyStartsLiteral(content, index, ruby)) return undefined;
  ruby.pendingHeredocs.push({
    label: head[2] ?? head[3] ?? head[4] ?? head[5], indented: head[1] !== '', interpolates: head[3] === undefined,
  });
  ruby.literalEnd = index + head[0].length;
  return ruby.literalEnd;
}

function rubyHeredocEnd(content, index, heredoc) {
  const start = heredoc.indented ? index + matchAt(RUBY_HEADER_SPACE, content, index)[0].length : index;
  if (!content.startsWith(heredoc.label, start)) return undefined;
  const end = start + heredoc.label.length;
  if (content[end] === '\n') return end + 1;
  if (content.startsWith('\r\n', end)) return end + 2;
  return end === content.length ? end : undefined;
}

function closeRubyHeredoc(content, end, frame, frames) {
  frame.activeHeredoc += 1;
  if (frame.activeHeredoc < frame.heredocs.length) return;
  frames.pop();
  if (!frame.endlessMethod && !frame.classHeader) return;
  const code = frames.at(-1);
  const ruby = frames[0].ruby;
  if (rubyExpressionContinuesAfterLineBreak(content, end)) return;
  if (frame.endlessMethod && ruby.scopes.at(-1)?.endlessMethod === frame.endlessMethod) leaveRubyScope(ruby, 'end');
  if (frame.classHeader && code.classHeaders?.at(-1) === frame.classHeader) enterRubyClassBody(code, ruby);
}

function advanceRubyHeredocBody(content, index, frame, frames) {
  const heredoc = frame.heredocs[frame.activeHeredoc];
  if (content[index - 1] === '\n') {
    const end = frame.continued ? undefined : rubyHeredocEnd(content, index, heredoc);
    frame.continued = false;
    if (end !== undefined) {
      closeRubyHeredoc(content, end, frame, frames);
      return end;
    }
  }
  if (!heredoc.interpolates) return index + 1;
  if (content[index] === '\\') {
    const crlf = content.startsWith('\r\n', index + 1);
    frame.continued = content[index + 1] === '\n' || crlf;
    return Math.min(index + (crlf ? 3 : 2), content.length);
  }
  return advanceRubyInterpolation(content, index, frames) ?? index + 1;
}

function rubyHeredocScopeTransitions(content, index, code, ruby) {
  const header = code?.classHeaders?.at(-1);
  const method = ruby.scopes.at(-1)?.endlessMethod;
  const headerEnds = rubyClassHeaderAtBoundary(header, index, ruby) &&
    (header.separatorBeforeHeredoc || rubyExpressionEndsAtLineBreak(content, index, code, ruby));
  const methodEnds = rubyEndlessMethodAtBoundary(method, index, code, ruby) &&
    (method.separatorBeforeHeredoc || rubyExpressionEndsAtLineBreak(content, index, code, ruby));
  return { classHeader: headerEnds ? header : undefined, endlessMethod: methodEnds ? method : undefined };
}

function advanceRubyHeredoc(content, index, frame, frames) {
  const ruby = frames[0]?.ruby;
  if (content[index] === '\n' && ruby?.pendingHeredocs.length) {
    closeRubyBareParameterHeader(content, index, ruby, frame);
    frames.push({ heredocs: ruby.pendingHeredocs, activeHeredoc: 0,
      ...rubyHeredocScopeTransitions(content, index, frame, ruby) });
    ruby.pendingHeredocs = [];
    return index + 1;
  }
  if (frame?.heredocs) return advanceRubyHeredocBody(content, index, frame, frames);
  return undefined;
}

function rubyEmbeddedDocumentationEnd(content, index) {
  const start = index === 0 && content[index] === '\uFEFF' ? index + 1 : index;
  if (!matchAt(RUBY_DOCUMENTATION_BEGIN, content, start)) return undefined;
  let newline = content.indexOf('\n', start);
  while (newline !== -1) {
    const lineStart = newline + 1;
    newline = content.indexOf('\n', lineStart);
    if (matchAt(RUBY_DOCUMENTATION_END, content, lineStart)) {
      return newline === -1 ? content.length : newline + 1;
    }
  }
  return content.length;
}

function advanceRubyLiteralOrDocumentation(content, position, frame, frames) {
  const { index, startOfLine } = position;
  const heredoc = advanceRubyHeredoc(content, index, frame, frames);
  if (heredoc !== undefined) return heredoc;
  if (frame?.delimiter !== undefined) return advanceRubyDelimitedLiteral(content, index, frame, frames);
  return index === startOfLine ? rubyEmbeddedDocumentationEnd(content, index) : undefined;
}

function escapedLiteralEnd(content, index, multiline) {
  const quote = content[index];
  for (let cursor = index + 1; cursor < content.length; cursor += 1) {
    const char = content[cursor];
    if (char === quote) return cursor + 1;
    if (char === '\n' && !multiline) return cursor;
    if (char === '\\') cursor += 1;
  }
  return content.length;
}

function afterCppLineSplices(content, index) {
  let cursor = index;
  while (content[cursor] === '\\') {
    if (content[cursor + 1] === '\n') cursor += 2;
    else if (content.startsWith('\r\n', cursor + 1)) cursor += 3;
    else break;
  }
  return cursor;
}

function afterCppQuotedLineSplices(content, index) {
  let cursor = afterCppLineSplices(content, index);
  // Older C and C++ modes convert this trigraph to a backslash. Inside an
  // ordinary quoted literal, a physical newline here needs a continuation.
  while (content.startsWith('??/', cursor)) {
    const newline = cursor + 3;
    if (content[newline] === '\n') cursor = afterCppLineSplices(content, newline + 1);
    else if (content.startsWith('\r\n', newline)) cursor = afterCppLineSplices(content, newline + 2);
    else break;
  }
  return cursor;
}

function cppQuoteEscapeWidth(content, index, legacyTrigraphs) {
  if (content[index] === '\\') return 1;
  return legacyTrigraphs && content.startsWith('??/', index) ? 3 : 0;
}

function cppQuotedLiteralEnd(content, index, completeOnly = false, legacyTrigraphs = false) {
  const quote = content[index];
  let cursor = afterCppQuotedLineSplices(content, index + 1);
  while (cursor < content.length) {
    const char = content[cursor];
    if (char === quote) return cursor + 1;
    if (char === '\r' || char === '\n') return completeOnly ? undefined : cursor;
    // The escaped character can follow one or more removed physical lines.
    const width = cppQuoteEscapeWidth(content, cursor, legacyTrigraphs);
    const next = afterCppQuotedLineSplices(content, cursor + (width || 1));
    cursor = width === 0 ? next : afterCppQuotedLineSplices(content,
      next + (cppQuoteEscapeWidth(content, next, legacyTrigraphs) || 1));
  }
  return completeOnly ? undefined : content.length;
}

function cppSourceQuotedLiteralEnd(content, index, extension, onUnclosedQuote) {
  const modern = cppQuotedLiteralEnd(content, index, onUnclosedQuote !== undefined);
  if (modern === undefined) {
    const end = cppQuotedLiteralEnd(content, index);
    onUnclosedQuote?.(index, end);
    return end;
  }
  if (extension !== 'c' || content[index] !== '"') return modern;
  if (content[modern - 1] !== '"' || !content.startsWith('??/', modern - 4)) return modern;
  // Probe only a plain same-line span. Its second quote would open a new
  // string in modern C. A complete modern token keeps dialect precedence.
  const tail = matchAt(C_TRIGRAPH_STRING_TAIL, content, modern);
  if (!tail) return modern;
  const nextQuote = modern + tail[0].length - 1;
  if (cppQuotedLiteralEnd(content, nextQuote, true) !== undefined) return modern;
  const legacy = cppQuotedLiteralEnd(content, index, true, true);
  return legacy === nextQuote + 1 ? legacy : modern;
}

function regexLiteralEnd(content, index) {
  let inClass = false;
  for (let cursor = index + 1; cursor < content.length; cursor += 1) {
    const char = content[cursor];
    if (char === '\n' || char === '\r') return undefined;
    if (char === '\\') {
      cursor += 1;
    } else if (char === '/' && !inClass) {
      const flags = matchAt(SOURCE_IDENTIFIER, content, cursor + 1);
      return cursor + 1 + (flags?.[0].length ?? 0);
    } else if (char === '[') {
      inClass = true;
    } else if (char === ']') {
      inClass = false;
    }
  }
  return undefined;
}

function blockCommentEnd(content, index, nested) {
  if (!nested) return delimiterEnd(content, index + 2, '*/');
  let depth = 1;
  for (let cursor = index + 2; cursor < content.length; cursor += 1) {
    if (content.startsWith('*/', cursor)) {
      depth -= 1;
      if (depth === 0) return cursor + 2;
      cursor += 1;
    } else if (content.startsWith('/*', cursor)) {
      depth += 1;
      cursor += 1;
    }
  }
  return content.length;
}

function cppBlockCommentEnd(content, index, position) {
  // Translation removes line splices before recognising comment delimiters.
  const start = afterCppLineSplices(content, index + 1) + 1;
  if (start < (position.cppNoModernBlockCloseFrom ?? content.length)) {
    CPP_BLOCK_CLOSE.lastIndex = start;
    if (CPP_BLOCK_CLOSE.test(content)) return CPP_BLOCK_CLOSE.lastIndex;
    // Reuse a failed suffix search across later legacy comment boundaries.
    position.cppNoModernBlockCloseFrom = start;
  }
  CPP_LEGACY_BLOCK_CLOSE.lastIndex = start;
  return CPP_LEGACY_BLOCK_CLOSE.test(content) ? CPP_LEGACY_BLOCK_CLOSE.lastIndex : content.length;
}

function cppLineCommentEnd(content, index) {
  let start = index;
  while (start < content.length) {
    const end = start + matchAt(CPP_PHYSICAL_LINE_TEXT, content, start)[0].length;
    let last = end - 1;
    while (last >= start && isWhitespace(content[last])) last -= 1;
    if (content[last] !== '\\' || end === content.length) return end;
    start = end + (content.startsWith('\r\n', end) ? 2 : 1);
  }
  return content.length;
}

function cppDirectiveTokenStart(content, index, position) {
  let cursor = afterCppLineSplices(content, index);
  for (;;) {
    const space = matchAt(CPP_DIRECTIVE_SPACE, content, cursor)[0];
    if (space.length > 0) {
      cursor = afterCppLineSplices(content, cursor + space.length);
    } else if (content[cursor] === '/' && content[afterCppLineSplices(content, cursor + 1)] === '*') {
      cursor = afterCppLineSplices(content, cppBlockCommentEnd(content, cursor, position));
    } else {
      return cursor;
    }
  }
}

function cppDirectiveWordEnd(content, start, word) {
  let cursor = start;
  for (const letter of word) {
    if (content[cursor] !== letter) return undefined;
    cursor = afterCppLineSplices(content, cursor + 1);
  }
  return matchAt(CPP_IDENTIFIER_CHARACTER, content, cursor) ? undefined : cursor;
}

function cppAngleHeader(content, start) {
  if (content[start] !== '<') return undefined;
  let cursor = afterCppLineSplices(content, start + 1);
  while (cursor < content.length && !'>\r\n'.includes(content[cursor])) {
    cursor = afterCppLineSplices(content, cursor + 1);
  }
  return content[cursor] === '>' ? { start, end: cursor + 1 } : undefined;
}

function cppDirectiveIntroducerEnd(content, index, extension) {
  const introducer = content[index];
  if (introducer === '#') return index + 1;
  if (introducer === '?' && (extension === 'c' || extension === 'h') && content.startsWith('??=', index)) return index + 3;
  if (introducer !== '%') return undefined;
  const colon = afterCppLineSplices(content, index + 1);
  return content[colon] === ':' ? colon + 1 : undefined;
}

function recordCppHeaderDirective(content, afterIntroducer, position) {
  const start = cppDirectiveTokenStart(content, afterIntroducer, position);
  const include = cppDirectiveWordEnd(content, start, 'include');
  if (include !== undefined) {
    // Keep scanning any intervening comments before reaching the header name.
    position.cppHeader = cppAngleHeader(content, cppDirectiveTokenStart(content, include, position));
  }
  const conditional = cppDirectiveWordEnd(content, start, 'if') ?? cppDirectiveWordEnd(content, start, 'elif');
  position.cppConditionalEnd = conditional === undefined ? undefined : cppLineCommentEnd(content, conditional);
}

function cppHasIncludeHeader(content, index, position) {
  if (!cppTokenBoundary(content, index)) return undefined;
  const word = cppDirectiveWordEnd(content, index, '__has_include');
  if (word === undefined) return undefined;
  const argument = cppDirectiveTokenStart(content, word, position);
  if (content[argument] !== '(') return undefined;
  const header = cppAngleHeader(content, cppDirectiveTokenStart(content, argument + 1, position));
  return header && content[cppDirectiveTokenStart(content, header.end, position)] === ')' ? header : undefined;
}

function advanceCppBlockComment(content, index, position) {
  const end = cppBlockCommentEnd(content, index, position);
  if (content.slice(index, end).includes('\n')) position.cppLeadingTriviaEnd = end;
  const conditionalEnd = position.cppConditionalEnd ?? 0;
  if (index < conditionalEnd && end > conditionalEnd) {
    position.cppConditionalEnd = cppLineCommentEnd(content, end);
  }
  return end;
}

function advanceCppHeader(content, position, extension) {
  if (!CPP_EXTENSIONS.has(extension)) return undefined;
  const { index, startOfLine, cppHeader } = position;
  if (cppHeader?.start === index) {
    position.cppHeader = undefined;
    return cppHeader.end;
  }
  if (content[index] === '_' && index < (position.cppConditionalEnd ?? 0)) {
    position.cppHeader = cppHasIncludeHeader(content, index, position) ?? cppHeader;
    return undefined;
  }
  const afterIntroducer = cppDirectiveIntroducerEnd(content, index, extension);
  if (afterIntroducer === undefined) return undefined;
  const triviaStart = Math.max(startOfLine, position.cppLeadingTriviaEnd ?? 0);
  if (beforeCppLineSplices(content, startOfLine) === startOfLine &&
      cppDirectiveTokenStart(content, triviaStart, position) === index) {
    recordCppHeaderDirective(content, afterIntroducer, position);
  }
  return undefined;
}

function javaScriptHtmlCommentPrefix(content, index, frame) {
  if (content.startsWith('<!--', index)) return '<!--';
  if (content.startsWith('-->', index) &&
    (frame.tokenEnd === undefined || JAVASCRIPT_LINE_BREAK.test(content.slice(frame.tokenEnd, index)))) return '-->';
  return undefined;
}

function sourceCommentPrefix(content, index, extension, frame) {
  if (extension === 'rb') return content[index] === '#' ? '#' : undefined;
  if (extension === 'js' || extension === 'cjs') {
    const html = javaScriptHtmlCommentPrefix(content, index, frame);
    if (html !== undefined) return html;
  }
  if (content[index] !== '/') return undefined;
  const next = CPP_EXTENSIONS.has(extension) ? afterCppLineSplices(content, index + 1) : index + 1;
  if (content[next] === '/') return '//';
  return content[next] === '*' ? '/*' : undefined;
}

function javaScriptCodeFrame(expressionDepth = 0, scriptGoal = false) {
  return {
    expressionDepth, scriptGoal, regexAllowed: true, statementAllowed: expressionDepth === 0,
    control: undefined, parentheses: [], braces: [], squareDepth: 0, words: new Set(), varWords: new Set(),
  };
}

const JS_TRIVIA = /\s*/uy;

function afterJavaScriptSpace(content, index) {
  return index + matchAt(JS_TRIVIA, content, index)[0].length;
}

// A bare await or yield in a simple parameter list is an identifier. This
// also holds for a parenthesized reference immediately before a statement block.
function contextualNamesBeforeBlock(content, open) {
  let cursor = open;
  const words = new Set();
  do {
    cursor = afterJavaScriptSpace(content, cursor + 1);
    const word = matchAt(SOURCE_IDENTIFIER, content, cursor)?.[0];
    if (!word) return undefined;
    if (word === 'await' || word === 'yield') words.add(word);
    cursor = afterJavaScriptSpace(content, cursor + word.length);
  } while (content[cursor] === ',');
  if (words.size === 0 || content[cursor] !== ')') return undefined;
  const body = afterJavaScriptSpace(content, cursor + 1);
  return content[body] === '{' ? { body, words } : undefined;
}


const JS_CONTEXTUAL_BINDING = /\b(?:await|yield)\b/;
const COMMONJS_PARAMETERS = ['exports', 'require', 'module', '__filename', '__dirname'];
const ORDINARY_JAVASCRIPT_GRAMMAR = Object.freeze({ await: false, yield: false });

function typeScriptHoistedScriptGoal(content, extension) {
  // A plain contextual reference and a var token are necessary for this ambiguity.
  if (!/\bvar\b/.test(content) || !JS_CONTEXTUAL_BINDING.test(content)) return false;
  const script = javaScriptCodeFrame();
  script.findHoistedBinding = true;
  const frames = [script];
  const position = { index: 0, line: 1, startOfLine: 0 };
  const ignoreComment = () => undefined;
  while (position.index < content.length && !script.hoistedBinding) {
    const end = nextLexicalSourcePosition(content, extension, true, position, frames, ignoreComment);
    advanceSourcePosition(content, position, end);
  }
  return script.hoistedBinding === true;
}

function javaScriptScriptGoal(content, extension) {
  if (extension === 'cjs') return true;
  if (extension === 'ts' || extension === 'tsx') return typeScriptHoistedScriptGoal(content, extension);
  if (extension !== 'js' || !JS_CONTEXTUAL_BINDING.test(content)) return false;
  const start = content.startsWith('#!') ? content.search(JAVASCRIPT_LINE_BREAK) : 0;
  if (start === -1) return true;
  try {
    // Check the CommonJS wrapper's syntax without running the source.
    compileFunction(content.slice(start), COMMONJS_PARAMETERS);
    return true;
  } catch (error) {
    if (error instanceof SyntaxError) return false;
    throw error;
  }
}

function javaScriptIdentifierValue(name) {
  if (!name.includes(String.raw`\u`)) return name;
  return name.replace(JAVASCRIPT_IDENTIFIER_ESCAPE, (escape) => {
    const hex = escape[2] === '{' ? escape.slice(3, -1) : escape.slice(2);
    const codePoint = Number.parseInt(hex, 16);
    return codePoint <= 0x10FFFF ? String.fromCodePoint(codePoint) : escape;
  });
}

function addJavaScriptParameterName(words, name) {
  if (name === undefined) return;
  const value = javaScriptIdentifierValue(name);
  if (value === 'await' || value === 'yield') words.add(value);
}

function skipJavaScriptParameterExpression(content, start, parameter, stop) {
  const code = javaScriptCodeFrame(0, true);
  code.parameterProbe = true;
  code.statementAllowed = false;
  code.contextualKeywords = parameter.contextualKeywords;
  const frames = [code];
  const position = { index: start, line: 1, startOfLine: start };
  while (position.index <= parameter.limit) {
    if (frames.length === 1 && atJavaScriptModuleLevel(code) && stop.includes(content[position.index] ?? '')) {
      return position.index;
    }
    if (position.index === parameter.limit) break;
    position.index = nextLexicalSourcePosition(content, parameter.extension, true, position, frames, () => {});
  }
  return undefined;
}

function readJavaScriptParameterKey(content, index, parameter) {
  const name = matchAt(JAVASCRIPT_IDENTIFIER, content, index)?.[0];
  if (name !== undefined) return { name, end: index + name.length };
  const char = content[index];
  if (char === '"' || char === "'") return { end: escapedLiteralEnd(content, index, false) };
  if (char === '[') {
    const end = skipJavaScriptParameterExpression(content, index + 1, parameter, ']');
    return end === undefined ? undefined : { end: end + 1 };
  }
  const end = typeScriptNumericLiteralEnd(content, index);
  return end === undefined ? undefined : { end };
}

function readJavaScriptParameterProperty(content, index, parameter, depth) {
  const key = readJavaScriptParameterKey(content, index, parameter);
  if (key === undefined) return undefined;
  const next = afterJavaScriptTrivia(content, key.end);
  if (content[next] === ':') return readJavaScriptParameterElement(content, next + 1, parameter, '}', depth);
  if (key.name === undefined) return undefined;
  addJavaScriptParameterName(parameter.words, key.name);
  return skipJavaScriptParameterDefault(content, next, parameter, '}');
}

function skipJavaScriptParameterDefault(content, index, parameter, close) {
  if (content[index] !== '=') return index;
  return skipJavaScriptParameterExpression(content, index + 1, parameter, ',' + close);
}

function readJavaScriptParameterElement(content, start, parameter, close, depth) {
  const index = afterJavaScriptTrivia(content, content.startsWith('...', start) ? start + 3 : start);
  const char = content[index];
  let end;
  if (char === '[' || char === '{') {
    end = readJavaScriptParameterList(content, index + 1, parameter, char === '[' ? ']' : '}', depth + 1);
    if (end !== undefined) end += 1;
  } else {
    const name = matchAt(JAVASCRIPT_IDENTIFIER, content, index)?.[0];
    if (name === undefined) return undefined;
    addJavaScriptParameterName(parameter.words, name);
    end = index + name.length;
  }
  return end === undefined ? undefined :
    skipJavaScriptParameterDefault(content, afterJavaScriptTrivia(content, end), parameter, close);
}

function readJavaScriptParameterList(content, start, parameter, close, depth = 0) {
  if (depth > 64) return undefined;
  let cursor = afterJavaScriptTrivia(content, start);
  while (cursor <= parameter.limit && content[cursor] !== close) {
    const char = content[cursor];
    if (close !== ']' || char !== ',') {
      cursor = close === '}' && !content.startsWith('...', cursor) ?
        readJavaScriptParameterProperty(content, cursor, parameter, depth) :
        readJavaScriptParameterElement(content, cursor, parameter, close, depth);
      if (cursor === undefined || content[cursor] !== ',') break;
    }
    cursor = afterJavaScriptTrivia(content, cursor + 1);
  }
  return cursor !== undefined && content[cursor] === close ? cursor : undefined;
}

function javaScriptParameterWords(content, start, limit, extension, contextualKeywords) {
  if (!JS_CONTEXTUAL_BINDING.test(content.slice(start, limit))) return undefined;
  const parameter = { limit, extension, contextualKeywords, words: new Set() };
  return readJavaScriptParameterList(content, start, parameter, ')') === limit ? parameter.words : undefined;
}

function sameJavaScriptLexicalScope(frame, header) {
  return header.brace === frame.braces.at(-1) && header.parenthesis === frame.parentheses.at(-1) &&
    header.squareDepth === frame.squareDepth;
}

function activeJavaScriptBodyHeader(frame) {
  const header = frame.bodyHeaders?.at(-1);
  return header && sameJavaScriptLexicalScope(frame, header) ? header : undefined;
}

function takeJavaScriptBodyHeader(frame) {
  const header = activeJavaScriptBodyHeader(frame);
  if (header === undefined || header.typeDepth > 0) return undefined;
  return frame.bodyHeaders.pop();
}

function opensJavaScriptCallable(frame, parent, annotated) {
  if (annotated !== undefined) return true;
  if (frame.tokenEnd === undefined) return false;
  if (frame.arrowAt === frame.tokenEnd) return true;
  if (frame.previousParen !== frame.tokenEnd) return false;
  if (frame.functionBody !== undefined) return true;
  return !frame.statementAllowed && (parent?.classBody || parent?.code === false);
}

function javaScriptBlockBindings(index, frame, arrow, annotated) {
  const parent = frame.braces.at(-1);
  const enclosing = parent ?? frame;
  const inField = enclosing.fieldInitializer !== undefined;
  const callable = opensJavaScriptCallable(frame, parent, annotated);
  const functionBody = callable ? annotated?.functionBody ?? frame.functionBody ?? arrow : undefined;
  const method = annotated?.method ?? (callable && frame.methodBody?.end === frame.tokenEnd ? frame.methodBody : undefined);
  const words = new Set(enclosing.words);
  if (callable) {
    // Capture visible outer var bindings without sharing the new function's var scope.
    for (const word of enclosing.varWords) words.add(word);
  }
  const parameters = annotated?.words ?? functionBody?.words ??
    (frame.parameterBody?.body === index ? frame.parameterBody.words : undefined);
  for (const word of parameters ?? []) words.add(word);
  addJavaScriptParameterName(words, functionBody?.name);
  const inheritedKeywords = inField ? javaScriptContextualGrammar(frame) : enclosing.contextualKeywords;
  const inheritedStart = inField ? javaScriptContextualBodyStart(enclosing) : enclosing.contextualStart;
  return {
    words,
    varWords: callable ? new Set() : enclosing.varWords,
    contextualKeywords: callable ? functionBody?.contextualKeywords ?? method?.contextualKeywords : inheritedKeywords,
    contextualStart: callable ? index : inheritedStart,
  };
}

function advanceJavaScriptBrace(content, index, frame, frames) {
  if (content[index] === '{') {
    const enclosing = frame.braces.at(-1) ?? frame;
    const arrow = frame.arrowAt !== undefined && frame.arrowAt === frame.tokenEnd ? enclosing.expressionArrows?.pop() : undefined;
    const declaration = takeJavaScriptBodyHeader(frame);
    const annotated = frame.annotatedBodies?.get(index);
    frame.annotatedBodies?.delete(index);
    const exportList = frame.exportListStart === index;
    const statement = declaration?.statement ?? annotated?.functionBody?.statement ?? frame.functionBody?.statement ??
      (frame.statementAllowed || frame.control === 'catch' || frame.moduleAttributes === index || exportList);
    const staticBlock = frame.methodName?.end === frame.tokenEnd && frame.methodName?.staticBlock;
    const code = statement || staticBlock || annotated !== undefined || frame.functionBody !== undefined ||
      frame.previousParen === frame.tokenEnd || frame.arrowAt === frame.tokenEnd;
    const bindings = javaScriptBlockBindings(index, frame, arrow, annotated);
    const classBody = declaration !== undefined && declaration.typeDepth === undefined;
    frame.braces.push({
      statement, code, classBody, arrowBody: arrow !== undefined, exportList, switchBody: frame.switchBody, ...bindings,
      findHoistedBinding: enclosing.findHoistedBinding && declaration === undefined,
      parentheses: frame.parentheses.length, squareDepth: frame.squareDepth,
    });
    frame.control = undefined;
    frame.moduleAttributes = undefined;
    frame.exportListStart = undefined;
    frame.switchBody = false;
    frame.functionBody = undefined;
    frame.parameterBody = undefined;
    frame.methodBody = undefined;
    frame.statementAllowed = true;
    frame.regexAllowed = true;
    return;
  }
  if (frame.braces.length === 0 && frame.expressionDepth > 0) {
    frames.pop();
    return;
  }
  const block = frame.braces.pop();
  frame.exportListEnd = block?.exportList ? index + 1 : undefined;
  frame.statementAllowed = block?.statement === true;
  frame.regexAllowed = frame.statementAllowed;
  if (block?.arrowBody) recordJavaScriptArrowBodyBoundary(content, index + 1, frame);
}

const JSX_TAG_NAME = /[\p{ID_Start}$_][\p{ID_Continue}\p{Join_Control}$.:-]*/uy;

function readJsxTag(content, index) {
  const start = afterJavaScriptSpace(content, index);
  const name = content[start] === '>' ? '' : matchAt(JSX_TAG_NAME, content, start)?.[0];
  return name === undefined ? undefined : { name, start, end: start + name.length };
}

function afterJavaScriptTrivia(content, index) {
  let cursor = afterJavaScriptSpace(content, index);
  while (cursor < content.length) {
    if (content.startsWith('/*', cursor)) {
      cursor = afterJavaScriptSpace(content, blockCommentEnd(content, cursor, false));
    } else if (content.startsWith('//', cursor)) {
      const newline = content.indexOf('\n', cursor);
      cursor = newline < 0 ? content.length : afterJavaScriptSpace(content, newline);
    } else {
      break;
    }
  }
  return cursor;
}

function startsTsxGenericArrow(content, tag) {
  // In TSX these continuations distinguish a generic arrow from a JSX tag.
  if (!tag.name || matchAt(SOURCE_IDENTIFIER, content, tag.start)?.[0] !== tag.name) return false;
  let cursor = afterJavaScriptTrivia(content, tag.end);
  if (tag.name === 'const') {
    const name = matchAt(SOURCE_IDENTIFIER, content, cursor)?.[0];
    if (name === undefined) return false;
    cursor = afterJavaScriptTrivia(content, cursor + name.length);
  }
  if (content[cursor] === ',' || content[cursor] === '=') return true;
  if (matchAt(SOURCE_IDENTIFIER, content, cursor)?.[0] !== 'extends') return false;
  const next = content[afterJavaScriptTrivia(content, cursor + 'extends'.length)];
  return next !== undefined && !'=/>'.includes(next);
}

function openJsxTag(content, index, extension, frames, root) {
  const tag = readJsxTag(content, index + 1);
  if (tag === undefined) return undefined;
  const suffix = content[tag.end];
  const typed = extension === 'tsx' && suffix === '<';
  if (!typed && !/[\s/>{]/u.test(suffix ?? '')) return undefined;
  if (root && extension === 'tsx' && startsTsxGenericArrow(content, tag)) return undefined;
  const parent = frames.at(-1);
  const enclosingCode = root ? parent : parent.enclosingCode;
  frames.push({ jsxMode: 'tag', jsxName: tag.name, typeDepth: 0, enclosingCode });
  return tag.end;
}

function finishJsxTag(frames, end) {
  frames.pop();
  const parent = frames.at(-1);
  if (parent.jsxMode === undefined) {
    parent.regexAllowed = false;
    parent.statementAllowed = false;
    parent.tokenEnd = end;
  }
  return end;
}

function advanceJsxOpeningTag(content, extension, position, frame, frames, onComment) {
  const { index } = position;
  const char = content[index];
  if (char === '"' || char === "'") {
    return frame.typeDepth ? escapedLiteralEnd(content, index, false) : delimiterEnd(content, index + 1, char);
  }
  const prefix = sourceCommentPrefix(content, index, extension);
  if (prefix !== undefined) return deliverLexicalComment(content, extension, position, frame, prefix, onComment);
  if (extension === 'tsx' && char === '<') frame.typeDepth += 1;
  if (frame.typeDepth) {
    if (char === '>' && content[index - 1] !== '=') frame.typeDepth -= 1;
    return index + 1;
  }
  if (content.startsWith('/>', index)) return finishJsxTag(frames, index + 2);
  if (char === '>') frame.jsxMode = 'text';
  if (char === '{') frames.push(javaScriptEmbeddedExpression(frame.enclosingCode));
  return index + 1;
}

function advanceJsxText(content, index, extension, frame, frames) {
  if (content.startsWith('</', index)) {
    const tag = readJsxTag(content, index + 2);
    const end = tag?.name === frame.jsxName ? afterJavaScriptSpace(content, tag.end) : index;
    if (content[end] === '>') return finishJsxTag(frames, end + 1);
  }
  if (content[index] === '<') return openJsxTag(content, index, extension, frames, false) ?? index + 1;
  if (content[index] === '{') frames.push(javaScriptEmbeddedExpression(frame.enclosingCode));
  return index + 1;
}

function advanceJsxPosition(content, extension, position, frame, frames, onComment) {
  const { index } = position;
  if (frame.jsxMode === 'tag') return advanceJsxOpeningTag(content, extension, position, frame, frames, onComment);
  if (frame.jsxMode === 'text') return advanceJsxText(content, index, extension, frame, frames);
  if (frame.regexAllowed && content[index] === '<') return openJsxTag(content, index, extension, frames, true);
  return undefined;
}

function activeForHeader(frame) {
  const header = frame.parentheses.at(-1);
  if (header?.control === 'for' && header.braces === frame.braces.length && header.square === frame.squareDepth) return header;
  return undefined;
}

function activeForBinding(frame) {
  const header = activeForHeader(frame);
  return header?.binding ? header : undefined;
}

function forHeaderExpectsOperand(identifier, frame) {
  const header = activeForBinding(frame);
  if (header === undefined) return false;
  if (identifier === 'in' || (identifier === 'of' && !frame.regexAllowed)) {
    header.binding = false;
    return true;
  }
  return frame.regexAllowed && (JAVASCRIPT_DECLARATION_WORDS.has(identifier) || identifier === 'using');
}

function declarationFollowsValue(frame) {
  // A declaration after a complete value starts a new statement through ASI.
  return Boolean(frame.statementAllowed || frame.declarationPrefix || !frame.regexAllowed);
}

function recordJavaScriptBodyHeader(content, afterKeyword, identifier, extension, frame) {
  if (frame.propertyName) return;
  const typeDeclaration = (extension === 'ts' || extension === 'tsx') && TYPESCRIPT_BODY_DECLARATIONS.has(identifier);
  if (identifier !== 'class' && !typeDeclaration) return;
  const next = afterJavaScriptTrivia(content, afterKeyword);
  const anonymousClass = !typeDeclaration && content[next] === '{';
  if (!anonymousClass && !matchAt(JAVASCRIPT_IDENTIFIER, content, next)) return;
  frame.bodyHeaders ??= [];
  frame.bodyHeaders.push({
    brace: frame.braces.at(-1), parenthesis: frame.parentheses.at(-1), squareDepth: frame.squareDepth,
    statement: typeDeclaration || declarationFollowsValue(frame), typeDepth: typeDeclaration ? 0 : undefined,
  });
}

function advanceTypeScriptBodyHeader(content, index, frame) {
  const char = content[index];
  if (char !== '<' && char !== '>') return;
  const header = activeJavaScriptBodyHeader(frame);
  if (header?.typeDepth === undefined) return;
  advanceTypeScriptAngles(content, index, header);
}

function advanceTypeScriptAngles(content, index, header) {
  const char = content[index];
  if (char === '<') header.typeDepth += 1;
  else if (char === '>' && header.typeDepth > 0 && content[index - 1] !== '=') header.typeDepth -= 1;
}

const TYPE_ALIAS_OPERAND_WORDS = new Set(['abstract', 'asserts', 'extends', 'infer', 'is', 'keyof', 'new', 'readonly', 'typeof', 'unique']);
const TYPE_ALIAS_CONTINUATION_WORDS = new Set(['extends', 'is']);

function recordTypeScriptAlias(content, afterKeyword, extension, frame) {
  if (extension !== 'ts' && extension !== 'tsx' || frame.propertyName || frame.braces.at(-1)?.code === false) return;
  const start = afterJavaScriptTrivia(content, afterKeyword);
  if (JAVASCRIPT_LINE_BREAK.test(content.slice(afterKeyword, start))) return;
  const name = matchAt(SOURCE_IDENTIFIER, content, start)?.[0];
  if (!name) return;
  const next = content[afterJavaScriptTrivia(content, start + name.length)];
  if (next !== '=' && next !== '<') return;
  frame.typeAlias = {
    brace: frame.braces.at(-1), parenthesis: frame.parentheses.at(-1), squareDepth: frame.squareDepth,
    typeDepth: 0, assigned: false, word: undefined,
  };
}

function endsTypeScriptAlias(content, index, tokenEnd, alias) {
  const char = content[index];
  if (char === ';' || char === '}') return true;
  if (!JAVASCRIPT_LINE_BREAK.test(content.slice(tokenEnd, index))) return false;
  if ('[<|&?:.'.includes(char) || '=|&?:.,<'.includes(content[tokenEnd - 1])) return false;
  if (TYPE_ALIAS_OPERAND_WORDS.has(alias.word) || content.startsWith('=>', tokenEnd - 2)) return false;
  return !TYPE_ALIAS_CONTINUATION_WORDS.has(matchAt(SOURCE_IDENTIFIER, content, index)?.[0]);
}

function advanceTypeScriptAlias(content, index, frame) {
  const alias = frame.typeAlias;
  if (alias === undefined || !sameJavaScriptLexicalScope(frame, alias)) return;
  if (alias.assigned && alias.typeDepth === 0 && endsTypeScriptAlias(content, index, frame.tokenEnd, alias)) {
    frame.typeAlias = undefined;
    frame.statementAllowed = true;
    frame.regexAllowed = true;
    return;
  }
  if (content[index] === '=' && alias.typeDepth === 0) alias.assigned = true;
  advanceTypeScriptAngles(content, index, alias);
  alias.word = matchAt(SOURCE_IDENTIFIER, content, index)?.[0];
}

function atJavaScriptModuleLevel(frame) {
  return frame.expressionDepth === 0 && frame.braces.length === 0 && frame.parentheses.length === 0 && frame.squareDepth === 0;
}

function recordJavaScriptModuleDeclaration(content, afterKeyword, identifier, frame) {
  if (frame.propertyName || !atJavaScriptModuleLevel(frame)) return;
  if (identifier === 'from' && (frame.exportListEnd === undefined || frame.exportListEnd !== frame.tokenEnd)) return;
  const next = afterJavaScriptTrivia(content, afterKeyword);
  const char = content[next];
  if (identifier === 'import') {
    frame.moduleSpecifierExpected = char !== '(' && char !== '.';
  } else if (identifier === 'export' && char === '{') {
    frame.exportListStart = next;
  } else if ((identifier === 'export' && char === '*') || (identifier === 'from' && ['"', "'"].includes(char))) {
    frame.moduleSpecifierExpected = true;
  }
}

function endsJavaScriptModuleSpecifier(content, index, literalEnd, frame) {
  if (!frame.moduleSpecifierExpected || !atJavaScriptModuleLevel(frame) || !['"', "'"].includes(content[index])) return false;
  frame.moduleSpecifierExpected = false;
  const afterSpecifier = afterJavaScriptTrivia(content, literalEnd);
  if (matchAt(SOURCE_IDENTIFIER, content, afterSpecifier)?.[0] === 'with') {
    const attributes = afterJavaScriptTrivia(content, afterSpecifier + 'with'.length);
    if (content[attributes] === '{') {
      frame.moduleAttributes = attributes;
      return false;
    }
  }
  return true;
}

function followsJavaScriptAsync(content, index, frame) {
  return frame.asyncPrefixEnd !== undefined && frame.asyncPrefixEnd === frame.tokenEnd &&
    !JAVASCRIPT_LINE_BREAK.test(content.slice(frame.asyncPrefixEnd, index));
}

function recordJavaScriptFunction(content, index, identifier, frame) {
  const async = followsJavaScriptAsync(content, index, frame);
  if (identifier === 'function' && !frame.propertyName) {
    const afterFunction = afterJavaScriptTrivia(content, index + identifier.length);
    const isGenerator = content[afterFunction] === '*';
    const nameStart = isGenerator ? afterJavaScriptTrivia(content, afterFunction + 1) : afterFunction;
    const name = matchAt(SOURCE_IDENTIFIER, content, nameStart)?.[0];
    const contextualKeywords = { await: async, yield: isGenerator };
    frame.functionDeclaration = { statement: declarationFollowsValue(frame), contextualKeywords, name };
  }
  frame.asyncArrowParametersEnd = async ? index + identifier.length : undefined;
  frame.asyncPrefixEnd = identifier === 'async' && !frame.propertyName ? index + identifier.length : undefined;
}

function recordJavaScriptHeader(content, index, identifier, frame, extension) {
  const statement = frame.statementAllowed || frame.declarationPrefix;
  recordJavaScriptFunction(content, index, identifier, frame);
  frame.declarationPrefix = statement && ['async', 'export', 'default'].includes(identifier);
  if (extension !== 'ts' && extension !== 'tsx') return;
  if (!frame.regexAllowed && !frame.propertyName && (identifier === 'as' || identifier === 'satisfies')) {
    frame.typeArgumentDepth = 0;
  }
}

function closesAssertedType(char, frame) {
  if (frame.typeArgumentDepth === undefined) return false;
  if (char === '<') {
    frame.typeArgumentDepth += 1;
  } else if (char === '>' && frame.typeArgumentDepth > 0) {
    frame.typeArgumentDepth -= 1;
    if (frame.typeArgumentDepth === 0) frame.typeArgumentDepth = undefined;
    return true;
  } else if (frame.typeArgumentDepth === 0 && char !== '.') {
    frame.typeArgumentDepth = undefined;
  }
  return false;
}

const TYPESCRIPT_INSTANTIATION_PUNCTUATION = /[<>,.|&]/;
const TYPESCRIPT_TYPE_GROUP_CLOSE = new Map([['(', ')'], ['[', ']'], ['{', '}']]);
const TYPESCRIPT_TYPE_GROUP_PUNCTUATION = /[<>,;:|&.?]/;
const TYPESCRIPT_TYPE_PREFIX = new Set(['keyof', 'readonly', 'typeof', 'unique']);
const TYPESCRIPT_PREFIXED_NUMBER = /-?0(?:[xX][\da-fA-F_]+|[oO][0-7_]+|[bB][01_]+)n?/y;
const TYPESCRIPT_DECIMAL_NUMBER = /-?(?:\d[\d_]*(?:\.[\d_]*)?|\.\d[\d_]*)/y;
const TYPESCRIPT_DECIMAL_SUFFIX = /(?:[eE][+-]?\d[\d_]*)?n?/y;

function typeScriptNumericLiteralEnd(content, index) {
  const prefixed = matchAt(TYPESCRIPT_PREFIXED_NUMBER, content, index);
  if (prefixed) return index + prefixed[0].length;
  const decimal = matchAt(TYPESCRIPT_DECIMAL_NUMBER, content, index);
  if (!decimal) return undefined;
  const suffix = matchAt(TYPESCRIPT_DECIMAL_SUFFIX, content, index + decimal[0].length);
  return index + decimal[0].length + suffix[0].length;
}

function typeScriptTypeLiteralEnd(content, index, probe) {
  const char = content[index];
  if (char !== undefined && "'\"\x60".includes(char)) {
    const end = escapedLiteralEnd(content, index, char === '\x60');
    probe.scanned = end;
    return end > index + 1 && content[end - 1] === char ? end : undefined;
  }
  return typeScriptNumericLiteralEnd(content, index);
}

function typeScriptTypeGroupTokenEnd(content, index, probe, angles) {
  if (content.startsWith('=>', index) || content.startsWith('-?', index) ||
      content.startsWith('+?', index)) return index + 2;
  if (angles && content[index] === '=') return index + 1;
  if (TYPESCRIPT_TYPE_GROUP_PUNCTUATION.test(content[index] ?? '')) return index + 1;
  const name = matchAt(SOURCE_IDENTIFIER, content, index);
  return name ? index + name[0].length : typeScriptTypeLiteralEnd(content, index, probe);
}

function typeScriptTypeGroupCloser(char, angles) {
  return angles && char === '<' ? '>' : TYPESCRIPT_TYPE_GROUP_CLOSE.get(char);
}

function typeScriptTypeGroupEnd(content, index, probe, angles = false) {
  const closers = [typeScriptTypeGroupCloser(content[index], angles)];
  let cursor = index + 1;
  while (cursor < content.length) {
    cursor = afterJavaScriptTrivia(content, cursor);
    probe.scanned = cursor;
    const char = content[cursor];
    const close = typeScriptTypeGroupCloser(char, angles);
    if (char === closers.at(-1)) {
      closers.pop();
      if (closers.length === 0) return cursor + 1;
    } else if (close !== undefined) {
      closers.push(close);
    } else {
      const end = typeScriptTypeGroupTokenEnd(content, cursor, probe, angles);
      if (end === undefined) break;
      cursor = end;
      continue;
    }
    cursor += 1;
  }
  return undefined;
}

function typeScriptTypeTermEnd(content, index, probe) {
  let cursor = index;
  let name = matchAt(SOURCE_IDENTIFIER, content, cursor);
  while (TYPESCRIPT_TYPE_PREFIX.has(name?.[0])) {
    cursor = afterJavaScriptTrivia(content, cursor + name[0].length);
    name = matchAt(SOURCE_IDENTIFIER, content, cursor);
  }
  if (name) return cursor + name[0].length;
  probe.scanned = cursor;
  if (TYPESCRIPT_TYPE_GROUP_CLOSE.has(content[cursor])) return typeScriptTypeGroupEnd(content, cursor, probe);
  return typeScriptTypeLiteralEnd(content, cursor, probe);
}

function typeScriptInstantiationTermEnd(content, index, needsName, probe) {
  if (needsName) return typeScriptTypeTermEnd(content, index, probe);
  if (content[index] !== '[') return index;
  const end = afterJavaScriptTrivia(content, index + 1);
  return content[end] === ']' ? end + 1 : undefined;
}

function typeScriptInstantiationOperator(content, index, termStart, functionTypes) {
  const char = content[index];
  if (TYPESCRIPT_INSTANTIATION_PUNCTUATION.test(char ?? '')) return char;
  if (functionTypes && content.startsWith('=>', index) && typeScriptFunctionArrow(content, termStart, index)) return '=>';
  return undefined;
}

function typeScriptInstantiation(content, index, functionTypes = false) {
  let cursor = index + 1;
  let termStart = cursor;
  let depth = 1;
  let needsName = true;
  const probe = { scanned: cursor };
  while (cursor < content.length) {
    cursor = afterJavaScriptTrivia(content, cursor);
    if (needsName) termStart = cursor;
    const termEnd = typeScriptInstantiationTermEnd(content, cursor, needsName, probe);
    if (termEnd === undefined) break;
    if (termEnd > cursor) {
      cursor = termEnd;
      needsName = false;
      continue;
    }
    const operator = typeScriptInstantiationOperator(content, cursor, termStart, functionTypes);
    if (operator === undefined) break;
    if (operator === '<') depth += 1;
    else if (operator === '>') depth -= 1;
    if (depth === 0) return { scanned: cursor, closing: cursor };
    cursor += operator.length;
    needsName = operator !== '>';
  }
  return { scanned: Math.max(cursor, probe.scanned) };
}

function typeScriptAnnotationSuffix(content, index) {
  const char = content[index];
  if (char === '<') {
    const { closing } = typeScriptInstantiation(content, index, true);
    return closing === undefined ? undefined : closing + 1;
  }
  return char === '[' ? typeScriptTypeGroupEnd(content, index, {}) : index;
}

const TYPESCRIPT_ANNOTATION_OPERATORS = new Set(['extends', 'is']);

function typeScriptAnnotationTermEnd(content, start) {
  let end = typeScriptTypeTermEnd(content, start, {});
  if (end === undefined) return undefined;
  for (;;) {
    const next = afterJavaScriptTrivia(content, end);
    const suffix = typeScriptAnnotationSuffix(content, next);
    if (suffix === undefined) return undefined;
    if (suffix === next) return end;
    end = suffix;
  }
}

function typeScriptAnnotationOperator(content, index) {
  if (content.startsWith('=>', index)) return { end: index + 2, conditionalDelta: 0 };
  const word = matchAt(SOURCE_IDENTIFIER, content, index)?.[0];
  if (TYPESCRIPT_ANNOTATION_OPERATORS.has(word)) return { end: index + word.length, conditionalDelta: 0 };
  const char = content[index];
  if (char === '?') return { end: index + 1, conditionalDelta: 1 };
  if (char === ':') return { end: index + 1, conditionalDelta: -1 };
  return ['.', '|', '&'].includes(char) ? { end: index + 1, conditionalDelta: 0 } : undefined;
}

function typeScriptFunctionArrow(content, start, arrow) {
  if (content[start] !== '(') return false;
  const end = typeScriptTypeGroupEnd(content, start, {});
  if (end === undefined || afterJavaScriptTrivia(content, end) !== arrow) return false;
  const parameter = afterJavaScriptTrivia(content, start + 1);
  if (content[parameter] === ')' || content.startsWith('...', parameter)) return true;
  const name = matchAt(SOURCE_IDENTIFIER, content, parameter)?.[0];
  let parameterEnd;
  if (name) parameterEnd = parameter + name.length;
  else if (TYPESCRIPT_TYPE_GROUP_CLOSE.has(content[parameter])) parameterEnd = typeScriptTypeGroupEnd(content, parameter, {});
  return parameterEnd !== undefined && ':,?=)'.includes(content[afterJavaScriptTrivia(content, parameterEnd)] ?? '\n');
}

function followsTypeScriptAnnotation(content, terminator, term, termEnd, cursor) {
  if (!content.startsWith(terminator, cursor)) return false;
  if (terminator === '/') return JAVASCRIPT_LINE_BREAK.test(content.slice(termEnd, cursor));
  return terminator === '{' || !typeScriptFunctionArrow(content, term, cursor);
}

function typeScriptAnnotationBoundary(content, start, terminator) {
  let cursor = start;
  let conditional = 0;
  while (cursor < content.length) {
    const term = afterJavaScriptTrivia(content, cursor);
    const termEnd = typeScriptAnnotationTermEnd(content, term);
    if (termEnd === undefined) return undefined;
    cursor = afterJavaScriptTrivia(content, termEnd);
    if (conditional === 0 && followsTypeScriptAnnotation(content, terminator, term, termEnd, cursor)) return cursor;
    const operator = typeScriptAnnotationOperator(content, cursor);
    if (operator === undefined || (operator.conditionalDelta < 0 && conditional === 0)) return undefined;
    conditional += operator.conditionalDelta;
    cursor = operator.end;
  }
  return undefined;
}

function closesTypeScriptInstantiation(content, index, extension, frame) {
  if (extension !== 'ts' && extension !== 'tsx') return false;
  // Only the close before a slash affects the regex-versus-division choice.
  // Remember how far failed probes reached so long type lists are read once.
  if (content[index] === '<' && !frame.regexAllowed && index >= (frame.typeInstantiationScanned ?? 0)) {
    const { scanned, closing } = typeScriptInstantiation(content, index);
    frame.typeInstantiationScanned = scanned;
    if (closing !== undefined) {
      const next = afterJavaScriptTrivia(content, closing + 1);
      if (content[next] === '/') frame.typeInstantiationEnd = closing;
    }
  }
  return index === frame.typeInstantiationEnd;
}

const JAVASCRIPT_LINE_BREAK = /[\r\n\u2028\u2029]/u;
const JAVASCRIPT_LINE_TEXT = /[^\r\n\u2028\u2029]*/uy;

const JAVASCRIPT_LINE_STATEMENTS = new Set(['break', 'continue', 'debugger', 'return']);

function statementAfterLineBreak(content, end, keyword) {
  let next = afterJavaScriptTrivia(content, end);
  if (JAVASCRIPT_LINE_BREAK.test(content.slice(end, next))) return next;
  if (keyword !== 'break' && keyword !== 'continue') return undefined;
  const label = matchAt(JAVASCRIPT_IDENTIFIER, content, next)?.[0];
  if (!label) return undefined;
  end = next + label.length;
  next = afterJavaScriptTrivia(content, end);
  return JAVASCRIPT_LINE_BREAK.test(content.slice(end, next)) ? next : undefined;
}

function regexpAfterLineBreak(content, end, next) {
  return content[next] === '/' && JAVASCRIPT_LINE_BREAK.test(content.slice(end, next)) ? next : undefined;
}

function regexpAfterBareBinding(content, end, extension) {
  const next = afterJavaScriptTrivia(content, end);
  if (content[next] === ':' && (extension === 'ts' || extension === 'tsx')) {
    return typeScriptAnnotationBoundary(content, next + 1, '/');
  }
  return regexpAfterLineBreak(content, end, next);
}

function recordJavaScriptArrowBodyBoundary(content, end, frame) {
  const enclosing = frame.braces.at(-1);
  if (enclosing?.code === false || enclosing?.classBody || (!enclosing && frame.expressionDepth > 0)) return;
  if (frame.parentheses.length !== (enclosing?.parentheses ?? 0) || frame.squareDepth !== (enclosing?.squareDepth ?? 0)) return;
  // At statement depth a block-bodied arrow cannot continue with division.
  const next = regexpAfterLineBreak(content, end, afterJavaScriptTrivia(content, end));
  if (next !== undefined) frame.nextStatement = next;
}

function recordJavaScriptStatementBoundary(content, end, identifier, extension, frame) {
  if (frame.propertyName) return;
  if (JAVASCRIPT_LINE_STATEMENTS.has(identifier)) {
    frame.nextStatement = statementAfterLineBreak(content, end, identifier);
  } else if ((frame.declaringName === 'let' || frame.declaringName === 'var') &&
      activeJavaScriptVariableDeclaration(frame) && !activeForHeader(frame)) {
    const next = regexpAfterBareBinding(content, end, extension);
    if (next !== undefined) frame.nextStatement = next;
  }
}

function recordStatementColon(content, index, identifier, frame) {
  const block = frame.braces.at(-1);
  if (block?.switchBody && !frame.propertyName && (identifier === 'case' || identifier === 'default')) {
    block.clause = { parentheses: frame.parentheses.length, squareDepth: frame.squareDepth, ternaries: 0 };
    return;
  }
  if (!frame.statementAllowed || block?.code === false) return;
  const colon = afterJavaScriptTrivia(content, index + identifier.length);
  if (content[colon] === ':') frame.labelColon = colon;
}

function statementColon(content, index, frame) {
  const char = content[index];
  if (char === ':' && frame.labelColon === index) return true;
  const block = frame.braces.at(-1);
  const clause = block?.clause;
  if (!clause || frame.parentheses.length !== clause.parentheses || frame.squareDepth !== clause.squareDepth) return false;
  if (char === '?' && content[index - 1] !== '?' && !['?', '.'].includes(content[index + 1])) clause.ternaries += 1;
  if (char !== ':') return false;
  if (clause.ternaries > 0) {
    clause.ternaries -= 1;
    return false;
  }
  block.clause = undefined;
  return true;
}

function endJavaScriptArrowExpressions(frame, body) {
  const arrows = body.expressionArrows;
  while (arrows?.length) {
    const arrow = arrows.at(-1);
    if (arrow.parentheses !== frame.parentheses.length || arrow.squareDepth !== frame.squareDepth) return;
    arrows.pop();
  }
}

function endJavaScriptArrowsBeforeStatement(content, index, identifier, frame) {
  const body = frame.braces.at(-1) ?? frame;
  if (!body.expressionArrows?.length || frame.regexAllowed || frame.propertyName) return;
  if (identifier !== 'await' && identifier !== 'yield' && !JAVASCRIPT_DECLARATION_WORDS.has(identifier)) return;
  if (JAVASCRIPT_LINE_BREAK.test(content.slice(frame.tokenEnd, index))) endJavaScriptArrowExpressions(frame, body);
}

function activeJavaScriptVariableDeclaration(frame) {
  const declaration = frame.variableDeclarations?.at(-1);
  return declaration && sameJavaScriptLexicalScope(frame, declaration) ? declaration : undefined;
}

function recordJavaScriptVariableDeclaration(content, end, frame) {
  if (!frame.declaringName || frame.parameterProbe) return;
  const next = afterJavaScriptTrivia(content, end);
  if (content[next] !== '{' && content[next] !== '[' && !matchAt(JAVASCRIPT_IDENTIFIER, content, next)) return;
  frame.variableDeclarations ??= [];
  if (activeJavaScriptVariableDeclaration(frame)) frame.variableDeclarations.pop();
  frame.variableDeclarations.push({
    kind: frame.declaringName, brace: frame.braces.at(-1),
    parenthesis: frame.parentheses.at(-1), squareDepth: frame.squareDepth,
  });
}

function endJavaScriptVariableDeclaration(frame) {
  if (activeJavaScriptVariableDeclaration(frame)) frame.variableDeclarations.pop();
}

function advanceJavaScriptVariableDeclaration(char, frame) {
  const declaration = activeJavaScriptVariableDeclaration(frame);
  if (!declaration) return;
  if (char === ',') frame.declaringName = declaration.kind;
  else if (';})]'.includes(char)) frame.variableDeclarations.pop();
}

function isJavaScriptUpdateOperator(content, index) {
  const char = content[index];
  return (char === '+' || char === '-') && content[index + 1] === char;
}

function continuesJavaScriptDeclaration(content, index, extension) {
  const char = content[index];
  if (isJavaScriptUpdateOperator(content, index)) return false;
  if ('[.(`?+-*/%&|^<>=,'.includes(char)) return true;
  const word = matchAt(SOURCE_IDENTIFIER, content, index)?.[0];
  if (word === 'in' || word === 'instanceof') return true;
  return (extension === 'ts' || extension === 'tsx') && (word === 'as' || word === 'satisfies');
}

function endJavaScriptDeclarationAtLineBreak(content, index, extension, frame) {
  if (activeJavaScriptVariableDeclaration(frame) && javaScriptExpressionEndsAtLineBreak(content, index, extension, frame)) {
    endJavaScriptVariableDeclaration(frame);
  }
}

function javaScriptExpressionEndsAtLineBreak(content, index, extension, frame) {
  return !frame.regexAllowed && JAVASCRIPT_LINE_BREAK.test(content.slice(frame.tokenEnd, index)) &&
    !continuesJavaScriptDeclaration(content, index, extension);
}

function javaScriptDecoratorArguments(content, start, extension) {
  let cursor = afterJavaScriptTrivia(content, start);
  if (content[cursor] === '(') return cursor;
  while (matchAt(JAVASCRIPT_IDENTIFIER, content, cursor)) {
    cursor = afterJavaScriptTrivia(content, JAVASCRIPT_IDENTIFIER.lastIndex);
    if (content[cursor] !== '.') break;
    cursor = afterJavaScriptTrivia(content, cursor + 1);
  }
  if (content[cursor] === '<' && (extension === 'ts' || extension === 'tsx')) {
    const end = typeScriptTypeGroupEnd(content, cursor, {}, true);
    if (end !== undefined) cursor = afterJavaScriptTrivia(content, end);
  }
  return content[cursor] === '(' ? cursor : undefined;
}

function advanceJavaScriptClassMember(content, index, extension, frame) {
  const body = frame.braces.at(-1);
  if (!body?.classBody || body.parentheses !== frame.parentheses.length || body.squareDepth !== frame.squareDepth) return;
  const char = content[index];
  if (body.fieldInitializer !== undefined && (char === ';' || javaScriptExpressionEndsAtLineBreak(content, index, extension, frame))) {
    body.fieldInitializer = undefined;
    body.expressionArrows = undefined;
  }
  if (body.fieldInitializer === undefined && char === '=' && !'=>'.includes(content[index + 1] ?? '\n')) {
    body.fieldInitializer = index;
  }
  if (body.fieldInitializer === undefined && char === '@') {
    body.decoratorArguments = javaScriptDecoratorArguments(content, index + 1, extension);
  }
}

function recordJavaScriptDeclaredName(identifier, frame, body) {
  // Declaring either name in the outer body rules out the module grammar.
  if (body === frame && frame.expressionDepth === 0) frame.scriptGoal = true;
  const words = frame.declaringName === 'var' ? body.varWords : body.words;
  words.add(identifier);
  // Only a var in the outer script scope can establish the source goal for preceding tokens.
  if (body.findHoistedBinding && frame.declaringName === 'var' && words === frame.varWords) frame.hoistedBinding = true;
}

function recordJavaScriptDestructuring(content, index, extension, frame) {
  if (!frame.declaringName || frame.parameterProbe) return;
  const char = content[index];
  if (char !== '{' && char !== '[') return;
  const parameter = { limit: content.length, extension, words: new Set() };
  const end = readJavaScriptParameterList(content, index + 1, parameter, char === '{' ? '}' : ']');
  if (end === undefined) return;
  const body = frame.braces.at(-1) ?? frame;
  for (const name of parameter.words) recordJavaScriptDeclaredName(name, frame, body);
}

function javaScriptContextualGrammar(frame) {
  const body = frame.braces.at(-1) ?? frame;
  const arrow = body.expressionArrows?.at(-1);
  const parameters = frame.parameterGrammars?.at(-1);
  const bodyStart = javaScriptContextualBodyStart(body) ?? -1;
  if (parameters !== undefined && parameters.start > bodyStart) return parameters.contextualKeywords;
  if (arrow !== undefined) return arrow.contextualKeywords;
  return body.fieldInitializer === undefined ? body.contextualKeywords : ORDINARY_JAVASCRIPT_GRAMMAR;
}

function javaScriptContextualBodyStart(body) {
  return body.expressionArrows?.at(-1)?.start ?? body.fieldInitializer ?? body.contextualStart;
}

function ordinaryJavaScriptContextualName(token, frame) {
  // Only binding identity uses the decoded spelling. Keyword checks use the token.
  const identifier = frame.declaringName ? javaScriptIdentifierValue(token) : token;
  if (identifier !== 'await' && identifier !== 'yield') return false;
  const body = frame.braces.at(-1) ?? frame;
  const arrow = body.expressionArrows?.at(-1);
  const keywords = javaScriptContextualGrammar(frame);
  if (keywords?.[identifier]) return false;
  if (frame.declaringName) recordJavaScriptDeclaredName(identifier, frame, body);
  // Inside a recognized callable its grammar selects the operator. An ordinary
  // identifier can refer to a hoisted declaration later in the same function.
  if (keywords !== undefined) return true;
  return frame.scriptGoal || arrow?.words?.has(identifier) ||
    body.words.has(identifier) || body.varWords.has(identifier);
}

function advanceJavaScriptIdentifier(identifier, frame) {
  const ordinaryName = ordinaryJavaScriptContextualName(identifier, frame);
  const keyword = !frame.propertyName && !ordinaryName;
  frame.declaringName = keyword && JAVASCRIPT_DECLARATION_WORDS.has(identifier) ? identifier : undefined;
  const expectsOperand = keyword && forHeaderExpectsOperand(identifier, frame);
  frame.propertyName = false;
  frame.statementAllowed = keyword && JAVASCRIPT_BLOCK_WORDS.has(identifier);
  frame.regexAllowed = frame.statementAllowed || expectsOperand || (keyword && REGEX_PREFIX_WORDS.has(identifier));
  if (frame.control === 'for' && identifier === 'await') return;
  frame.control = keyword && JAVASCRIPT_CONTROL_WORDS.has(identifier) ? identifier : undefined;
}

function javaScriptMethodContainer(frame) {
  const parent = frame.braces.at(-1);
  return parent?.classBody || parent?.code === false;
}

function plainJavaScriptMember(content, index, frame) {
  const parent = frame.braces.at(-1);
  if (!javaScriptMethodContainer(frame) || parent.parentheses !== frame.parentheses.length ||
      parent.squareDepth !== frame.squareDepth) return false;
  if (parent.classBody) {
    return parent.fieldInitializer === undefined && index >= (parent.decoratorArguments ?? 0);
  }
  const previous = content[frame.tokenEnd - 1];
  const modifier = frame.methodName?.end === frame.tokenEnd && frame.methodName?.modifier;
  return modifier || previous === '{' || previous === ',';
}

function javaScriptMethodKeywords(content, index, frame) {
  if (!javaScriptMethodContainer(frame)) return undefined;
  const generator = frame.methodStar !== undefined && frame.methodStar.end === frame.tokenEnd;
  const async = followsJavaScriptAsync(content, index, frame) || (generator && frame.methodStar.async);
  return async || generator ? { await: async, yield: generator } : undefined;
}

function javaScriptMemberKeywords(content, index, frame) {
  return javaScriptMethodKeywords(content, index, frame) ??
    (plainJavaScriptMember(content, index, frame) ? ORDINARY_JAVASCRIPT_GRAMMAR : undefined);
}

function recordJavaScriptMethodName(content, index, end, frame) {
  const contextualKeywords = javaScriptMemberKeywords(content, index, frame);
  if (contextualKeywords) {
    const name = content.slice(index, end);
    const modifier = name === 'get' || name === 'set';
    const staticBlock = name === 'static' && frame.braces.at(-1)?.classBody === true;
    frame.methodName = { end, contextualKeywords, modifier, staticBlock };
  }
}

function typeScriptOptionalMethodMarker(content, index, extension) {
  if (content[index] !== '?' || (extension !== 'ts' && extension !== 'tsx')) return false;
  const next = afterJavaScriptTrivia(content, index + 1);
  return '(<'.includes(content[next] ?? '\n');
}

function javaScriptNumericMethodEnd(content, index, extension, frame) {
  if (!/[\d.]/.test(content[index] ?? '') || !javaScriptMemberKeywords(content, index, frame)) return undefined;
  const end = typeScriptNumericLiteralEnd(content, index);
  if (end === undefined) return undefined;
  const next = afterJavaScriptTrivia(content, end);
  return '(<'.includes(content[next] ?? '\n') || typeScriptOptionalMethodMarker(content, next, extension)
    ? end : undefined;
}

function recordJavaScriptPrivateMethodName(content, index, frame) {
  if (!frame.braces.at(-1)?.classBody) return;
  const name = matchAt(JAVASCRIPT_IDENTIFIER, content, index + 1)?.[0];
  if (name) recordJavaScriptMethodName(content, index, index + 1 + name.length, frame);
}

function recordJavaScriptMethodPunctuation(content, index, char, frame) {
  if (char === '*' && javaScriptMethodContainer(frame)) {
    frame.methodStar = { end: index + 1, async: followsJavaScriptAsync(content, index, frame) };
  } else if (char === '#') {
    recordJavaScriptPrivateMethodName(content, index, frame);
  } else if (char === '[') {
    const contextualKeywords = javaScriptMemberKeywords(content, index, frame);
    if (contextualKeywords) {
      frame.computedMethods ??= [];
      frame.computedMethods.push({ square: frame.squareDepth, contextualKeywords });
    }
  } else if (char === ']' && frame.computedMethods?.at(-1)?.square === frame.squareDepth - 1) {
    const name = frame.computedMethods.pop();
    frame.methodName = { end: index + 1, contextualKeywords: name.contextualKeywords };
  }
}

function javaScriptMethodNameKeywords(frame) {
  const name = frame.methodName;
  return name?.end === frame.tokenEnd ? name?.contextualKeywords : undefined;
}

function advanceTypeScriptOptionalMethod(content, index, extension, frame) {
  const name = frame.methodName;
  if (name === undefined || name.end !== frame.tokenEnd ||
      !typeScriptOptionalMethodMarker(content, index, extension)) return false;
  name.end = index + 1;
  frame.control = undefined;
  frame.regexAllowed = false;
  frame.statementAllowed = false;
  return true;
}

function recordTypeScriptGenericParameters(content, index, extension, frame) {
  if (extension !== 'ts' && extension !== 'tsx') return;
  const asyncArrow = followsJavaScriptAsync(content, index, frame);
  const methodKeywords = javaScriptMethodNameKeywords(frame);
  if (!asyncArrow && !methodKeywords) return;
  const end = typeScriptTypeGroupEnd(content, index, {}, true);
  if (end === undefined) return;
  const open = afterJavaScriptTrivia(content, end);
  if (content[open] !== '(') return;
  frame.genericParameters ??= new Map();
  frame.genericParameters.set(open, { asyncArrow, methodKeywords });
}

function recordTypeScriptAnnotatedBody(content, index, extension, frame, header, annotation) {
  const body = typeScriptAnnotationBoundary(content, annotation + 1, '{');
  frame.functionBody = undefined;
  if (body === undefined) return;
  frame.annotatedBodies ??= new Map();
  frame.annotatedBodies.set(body, {
    functionBody: header.functionDeclaration,
    method: header.method ? { contextualKeywords: header.methodKeywords ?? ORDINARY_JAVASCRIPT_GRAMMAR } : undefined,
    words: javaScriptParameterWords(content, header.start + 1, index, extension,
      header.parameterGrammar?.contextualKeywords),
  });
}

function recordTypeScriptReturnAnnotation(content, index, extension, frame, header, annotation) {
  if ((extension !== 'ts' && extension !== 'tsx') || content[annotation] !== ':') return false;
  if (header.functionDeclaration || header.methodKeywords) {
    recordTypeScriptAnnotatedBody(content, index, extension, frame, header, annotation);
    return true;
  }
  if (!header.asyncArrow || header.conditional) return false;
  const arrow = typeScriptAnnotationBoundary(content, annotation + 1, '=>');
  if (arrow === undefined) return false;
  frame.annotatedAsyncArrows ??= new Set();
  frame.annotatedAsyncArrows.add(arrow);
  return true;
}

function recordJavaScriptClosedParameters(content, index, extension, frame, header) {
  frame.parameterBody = undefined;
  frame.methodBody = undefined;
  if (!header || frame.parameterProbe) return;
  const next = afterJavaScriptTrivia(content, index + 1);
  const callable = header.functionDeclaration || header.method || header.control === 'catch';
  if (recordTypeScriptReturnAnnotation(content, index, extension, frame, header, next)) return;
  const arrow = content.startsWith('=>', next);
  if (arrow || (callable && content[next] === '{')) {
    const words = javaScriptParameterWords(content, header.start + 1, index, extension,
      header.parameterGrammar?.contextualKeywords);
    if (words !== undefined) frame.parameterBody = { words, body: next, end: index + 1 };
    if (header.method) {
      frame.methodBody = { end: index + 1, contextualKeywords: header.methodKeywords ?? ORDINARY_JAVASCRIPT_GRAMMAR };
    }
  } else {
    // Keep the existing simple-name probe for a parenthesized statement condition.
    frame.parameterBody = contextualNamesBeforeBlock(content, header.start);
  }
}

function advanceJavaScriptPunctuation(content, index, char, frame) {
  const binding = activeForBinding(frame);
  if (binding && (char === ';' || char === '=')) binding.binding = false;
  recordJavaScriptMethodPunctuation(content, index, char, frame);
  if (char === '[') frame.squareDepth += 1;
  if (char === ']') frame.squareDepth -= 1;
  if (char === '(') {
    const generic = frame.genericParameters?.get(index);
    frame.genericParameters?.delete(index);
    const methodKeywords = generic?.methodKeywords ?? javaScriptMethodNameKeywords(frame);
    const control = methodKeywords === undefined ? frame.control : undefined;
    const contextualKeywords = frame.functionDeclaration?.contextualKeywords ?? methodKeywords;
    const parameterGrammar = contextualKeywords === undefined ? undefined : { start: index, contextualKeywords };
    if (parameterGrammar !== undefined) {
      frame.parameterGrammars ??= [];
      frame.parameterGrammars.push(parameterGrammar);
    }
    frame.parentheses.push({
      functionDeclaration: frame.functionDeclaration, control, binding: control === 'for',
      braces: frame.braces.length, square: frame.squareDepth,
      asyncArrow: generic?.asyncArrow || followsJavaScriptAsync(content, index, frame),
      conditional: activeTypeScriptConditional(frame),
      start: index, method: !frame.functionDeclaration && !control && javaScriptMethodContainer(frame),
      methodKeywords, parameterGrammar,
    });
    frame.functionDeclaration = undefined;
  }
}

function activeTypeScriptConditional(frame) {
  const last = frame.typeScriptConditionals?.at(-1);
  return last !== undefined && sameJavaScriptLexicalScope(frame, last);
}

function advanceTypeScriptConditional(content, index, extension, frame) {
  if (extension !== 'ts' && extension !== 'tsx') return;
  const char = content[index];
  if (char === ':' && activeTypeScriptConditional(frame)) frame.typeScriptConditionals.pop();
  if (char !== '?' || frame.regexAllowed || content[index - 1] === '?' || content.startsWith('?.', index)) return;
  const next = afterJavaScriptTrivia(content, index + 1);
  if ('?:,)=>];'.includes(content[next] ?? ';')) return;
  frame.typeScriptConditionals ??= [];
  frame.typeScriptConditionals.push({
    brace: frame.braces.at(-1), parenthesis: frame.parentheses.at(-1), squareDepth: frame.squareDepth,
  });
}

function openJavaScriptArrow(index, frame, body) {
  const annotatedAsync = frame.annotatedAsyncArrows?.delete(index);
  body.expressionArrows ??= [];
  body.expressionArrows.push({
    start: index,
    parentheses: frame.parentheses.length,
    squareDepth: frame.squareDepth,
    contextualKeywords: { await: annotatedAsync || (frame.asyncArrowParametersEnd !== undefined &&
      frame.asyncArrowParametersEnd === frame.tokenEnd) },
    words: frame.parameterBody && frame.parameterBody.end === frame.tokenEnd ? frame.parameterBody.words : undefined,
  });
  frame.arrowAt = index + 2;
}

function advanceJavaScriptOperator(content, index, extension, frame, frames) {
  const char = content[index];
  const body = frame.braces.at(-1) ?? frame;
  if (advanceTypeScriptOptionalMethod(content, index, extension, frame)) return index + 1;
  advanceTypeScriptConditional(content, index, extension, frame);
  advanceJavaScriptVariableDeclaration(char, frame);
  if (char === '=' && content[index + 1] === '>') openJavaScriptArrow(index, frame, body);
  if (';,)]'.includes(char)) endJavaScriptArrowExpressions(frame, body);
  if (content.startsWith('...', index)) {
    frame.regexAllowed = true;
    frame.propertyName = false;
    return index + 3;
  }
  frame.propertyName = char === '.' || char === '#';
  if (char === '{' || char === '}') {
    advanceJavaScriptBrace(content, index, frame, frames);
    return index + 1;
  }
  if (char === ')') {
    const header = frame.parentheses.pop();
    if (header?.parameterGrammar !== undefined) frame.parameterGrammars.pop();
    frame.functionBody = header?.functionDeclaration;
    recordJavaScriptClosedParameters(content, index, extension, frame, header);
    frame.previousParen = index + 1;
    frame.asyncArrowParametersEnd = header?.asyncArrow ? index + 1 : undefined;
    frame.switchBody = header?.control === 'switch';
    frame.statementAllowed = header?.control !== undefined;
    frame.regexAllowed = frame.statementAllowed;
    frame.control = undefined;
    return index + 1;
  }
  advanceJavaScriptPunctuation(content, index, char, frame);
  frame.control = undefined;
  frame.statementAllowed = char === ';';
  if (isJavaScriptUpdateOperator(content, index)) {
    // A line break prevents postfix use of the update operator.
    frame.regexAllowed ||= frame.tokenEnd !== undefined && JAVASCRIPT_LINE_BREAK.test(content.slice(frame.tokenEnd, index));
    return index + 2;
  }
  frame.regexAllowed = '=([{;,!~?:&|^%*+-<>/'.includes(char);
  return index + 1;
}

function advanceJavaScriptToken(content, index, extension, frame, frames) {
  const char = content[index];
  // Keep the original spelling so an escaped property name stays a name.
  const identifier = matchAt(JAVASCRIPT_IDENTIFIER, content, index)?.[0];
  if (identifier !== undefined) {
    endJavaScriptArrowsBeforeStatement(content, index, identifier, frame);
    if (identifier === 'import' || identifier === 'export' || identifier === 'from') {
      recordJavaScriptModuleDeclaration(content, index + identifier.length, identifier, frame);
    }
    recordJavaScriptStatementBoundary(content, index + identifier.length, identifier, extension, frame);
    recordStatementColon(content, index, identifier, frame);
    if (identifier === 'type') recordTypeScriptAlias(content, index + identifier.length, extension, frame);
    recordJavaScriptBodyHeader(content, index + identifier.length, identifier, extension, frame);
    if (!frame.propertyName) recordJavaScriptMethodName(content, index, index + identifier.length, frame);
    recordJavaScriptHeader(content, index, identifier, frame, extension);
    advanceJavaScriptIdentifier(identifier, frame);
    recordJavaScriptVariableDeclaration(content, index + identifier.length, frame);
    return index + identifier.length;
  }
  frame.declarationPrefix = false;
  recordJavaScriptDestructuring(content, index, extension, frame);
  frame.declaringName = false;
  if (frame.moduleSpecifierExpected && (char === '=' || char === ';') && atJavaScriptModuleLevel(frame)) {
    frame.moduleSpecifierExpected = false;
  }
  advanceTypeScriptBodyHeader(content, index, frame);
  if (statementColon(content, index, frame)) {
    frame.statementAllowed = true;
    frame.regexAllowed = true;
    return index + 1;
  }
  if (closesAssertedType(char, frame) || closesTypeScriptInstantiation(content, index, extension, frame)) {
    frame.regexAllowed = false;
    frame.statementAllowed = false;
    return index + 1;
  }
  return advanceJavaScriptOperator(content, index, extension, frame, frames);
}

function javaScriptEmbeddedExpression(parent) {
  const enclosing = parent.braces.at(-1) ?? parent;
  const frame = javaScriptCodeFrame(1, parent.scriptGoal);
  frame.parameterProbe = parent.parameterProbe;
  // Embedded expressions have independent token state and inherit the surrounding lexical context.
  for (const word of enclosing.words) frame.words.add(word);
  for (const word of enclosing.varWords) frame.words.add(word);
  frame.contextualKeywords = javaScriptContextualGrammar(parent);
  return frame;
}

function advanceJavaScriptTemplate(content, index, frames) {
  if (content[index] === '\\') return Math.min(index + 2, content.length);
  if (content[index] === '`') {
    frames.pop();
    frames.at(-1).tokenEnd = index + 1;
  }
  if (content.startsWith('${', index)) {
    frames.push(javaScriptEmbeddedExpression(frames.at(-2)));
    return index + 2;
  }
  return index + 1;
}

function cNumberBeforeCharacter(content, end, lastSeparator, extension) {
  if (extension !== 'c' && extension !== 'h') return end;
  if (lastSeparator === undefined || content[end] !== "'") return end;
  // These inputs have no dialect flags. Prefer the modern interpretation if
  // another complete character token begins here. Otherwise a C17 character
  // token can begin at the last apparent modern digit separator.
  return cppQuotedLiteralEnd(content, end, true) === undefined ? lastSeparator : end;
}

function cppPreprocessingNumberEnd(content, index, extension) {
  const digit = content[index] === '.' ? afterCppLineSplices(content, index + 1) : index;
  if (!/\d/.test(content[digit] ?? '')) return undefined;
  let cursor = afterCppLineSplices(content, digit + 1);
  let lastSeparator;
  while (cursor < content.length) {
    const char = content[cursor];
    const start = char === "'" ? afterCppLineSplices(content, cursor + 1) : cursor;
    const token = char === '.' ? '.' : matchAt(CPP_IDENTIFIER_CHARACTER, content, start)?.[0];
    if (token === undefined) break;
    if (char === "'") lastSeparator = cursor;
    cursor = afterCppLineSplices(content, start + token.length);
    if ('eEpP'.includes(char) && '+-'.includes(content[cursor] ?? '\n')) {
      cursor = afterCppLineSplices(content, cursor + 1);
    }
  }
  return cNumberBeforeCharacter(content, cursor, lastSeparator, extension);
}

function sourceLiteralEnd(content, index, extension, jsFrame, onUnclosedQuote) {
  const char = content[index];
  const rawEnd = rawLiteralEnd(content, index, extension);
  if (rawEnd !== undefined) return rawEnd;
  if (CPP_EXTENSIONS.has(extension) && /[.0-9]/.test(char) && cppTokenBoundary(content, index)) {
    const number = cppPreprocessingNumberEnd(content, index, extension);
    if (number !== undefined) return number;
  }
  if (jsFrame?.regexAllowed && char === '/') return regexLiteralEnd(content, index);
  if (char !== '"' && char !== "'") return undefined;
  if (CPP_EXTENSIONS.has(extension)) return cppSourceQuotedLiteralEnd(content, index, extension, onUnclosedQuote);
  if (char === "'" && extension === 'rs') return index + narrowQuoteWidth(content, index);
  return escapedLiteralEnd(content, index, extension === 'rb' || extension === 'rs');
}

function advanceSourcePosition(content, position, end) {
  for (let index = position.index; index < end; index += 1) {
    if (content[index] === '\n') {
      position.line += 1;
      position.startOfLine = index + 1;
    }
  }
  position.index = end;
}

function advanceRubyLiteral(content, index, frames, ruby, knownOperand = false) {
  const char = content[index];
  if (char === '?') return advanceRubyCharacter(content, index, ruby);
  if (char === '$') {
    const end = rubyPunctuationGlobalEnd(content, index);
    if (end !== undefined) ruby.literalEnd = end;
    return end;
  }
  if (char === '"' || char === "'" || char === '`') {
    if (char !== '`' || rubyBacktickStartsLiteral(content, index)) {
      frames.push({ delimiter: char, end: char, depth: 1, interpolates: char !== "'" });
    }
    return index + 1;
  }
  if (char === '/' && rubyStartsLiteral(content, index, ruby, !isWhitespace(content[index + 1]))) {
    frames.push({ delimiter: '/', end: '/', depth: 1, interpolates: true, regexp: true, start: index, body: index + 1 });
    return index + 1;
  }
  const literal = rubyPercentFrame(content, index, ruby, knownOperand);
  if (literal !== undefined) {
    literal.start = index;
    literal.body = index + literal.width;
    frames.push(literal);
    return index + literal.width;
  }
  if (content.startsWith('<<', index)) return enqueueRubyHeredoc(content, index, ruby);
  return undefined;
}

function rubyMethodNameOperandExpected(content, index, code, ruby) {
  const operands = code.methodNameOperands;
  if (!operands || rubyEscapedNewlineEnd(content, index) !== undefined) return false;
  const char = content[index];
  if (isWhitespace(char)) {
    if (operands.expectsComma && '\r\n'.includes(char) && !ruby.continuesStatement) code.methodNameOperands = undefined;
    return false;
  }
  if (operands.expectsComma) {
    if (char === ',') operands.expectsComma = false;
    else code.methodNameOperands = undefined;
    return false;
  }
  if (operands.list) operands.expectsComma = true;
  else if (--operands.remaining === 0) code.methodNameOperands = undefined;
  return true;
}

function advanceRubyMethodNameOperand(content, index, code, frames, ruby) {
  if (!rubyMethodNameOperandExpected(content, index, code, ruby)) return undefined;
  ruby.continuesStatement = false;
  // Leave symbol literals in the ordinary literal scanner, including interpolation.
  if (content.startsWith('%s', index)) return advanceRubyLiteral(content, index, frames, ruby, true);
  const char = content[index];
  const start = char === ':' ? index + 1 : index;
  if (char === ':' && (content[start] === '"' || content[start] === "'")) {
    return advanceRubyLiteral(content, start, frames, ruby);
  }
  const name = rubyMethodName(content, start) ?? matchAt(RUBY_ALIAS_GLOBAL, content, start)?.[0];
  return name === undefined ? rubyPunctuationGlobalEnd(content, start) : start + name.length;
}

// Track pattern delimiters separately so a hash pattern preserves its surrounding local scope.
function openRubyPattern(content, index, code, ruby) {
  const width = rubyPatternOperatorWidth(content, index, code, ruby);
  if (width === 0) return undefined;
  code.rubyPattern = { expectsOperand: true, delimiters: [] };
  return index + width;
}

function advanceRubyPatternOrLiteral(content, index, code, frames, ruby) {
  const pattern = code.rubyPattern;
  if (pattern === undefined) {
    const end = advanceRubyLiteral(content, index, frames, ruby) ?? openRubyPattern(content, index, code, ruby);
    if (end !== undefined) ruby.continuesStatement = false;
    return end;
  }
  const quotedKey = pattern.delimiters.at(-1)?.pinned ? undefined : matchAt(RUBY_QUOTED_PATTERN_KEY, content, index);
  if (quotedKey) {
    return recordRubyPatternKey(content, index + quotedKey[0].length, quotedKey[2], pattern, ruby);
  }
  const literalEnd = advanceRubyLiteral(content, index, frames, ruby);
  if (literalEnd !== undefined) {
    pattern.expectsOperand = false;
    return literalEnd;
  }
  const end = advanceRubyPattern(content, index, pattern, ruby);
  if (end !== undefined) return end;
  code.rubyPattern = undefined;
  return openRubyPattern(content, index, code, ruby);
}

function recordRubyStatementStart(content, index, ruby) {
  const char = content[index];
  if (isWhitespace(char)) {
    // Newlines after a comma or line continuation stay in the command's arguments.
    if ('\r\n'.includes(char) && !ruby.continuesStatement) ruby.statementStart = index + 1;
    return;
  }
  ruby.continuesStatement = char === ',' || rubyEscapedNewlineEnd(content, index) !== undefined;
  if (char === ';' || (char === '=' && matchAt(RUBY_PARALLEL_ASSIGNMENT, content, index) &&
      !'=<>!~'.includes(content[index - 1] ?? '\n'))) {
    ruby.statementStart = index + 1;
  }
}

function recordRubyTernary(content, index, code, ruby) {
  const char = content[index];
  if (char === '?' && !rubyMethodSuffix(content, index)) {
    code.ternaries ??= [];
    code.ternaries.push({ depth: ruby.delimiters.length, scopeDepth: ruby.scopes.length });
  }
  if (char !== ':' || content[index - 1] === ':' || content[index + 1] === ':') return;
  const ternary = code.ternaries?.at(-1);
  if (!ternary || ternary.depth !== ruby.delimiters.length || ternary.scopeDepth !== ruby.scopes.length ||
      rubyPunctuationStartsOperand(content, previousRubyNonSpace(content, index), code, ruby)) return;
  code.ternaries.pop();
  code.ternaryColon = index;
}

function rubyLoopHeaderEnds(content, index, code, ruby) {
  const char = content[index];
  if (char === ';') return true;
  if (!'\r\n'.includes(char) || ruby.continuesStatement ||
      rubyExpressionContinuesAfterLineBreak(content, index)) return false;
  const end = rubyCodeEndBeforeLineBreak(content, index, code);
  return !rubyPunctuationStartsOperand(content, end - 1, code, ruby) && !rubyLogicalWordStartsOperand(content, end);
}

function closeRubyLoopHeader(content, index, code, ruby) {
  const loop = ruby.scopes.at(-1);
  if (loop?.loopAt === undefined || index < loop.loopAt || loop.loopDepth !== ruby.delimiters.length) return;
  if (rubyLoopHeaderEnds(content, index, code, ruby)) loop.loopAt = undefined;
}

function advanceRubyBrace(content, index, frame, frames, ruby, lambdaBody) {
  if (content[index] === '{') {
    if (frame?.expressionDepth !== undefined) frame.expressionDepth += 1;
    if (lambdaBody) return;
    const sharedBody = frame?.enclosingScopeBrace === index;
    if (sharedBody) frame.enclosingScopeBrace = undefined;
    if (sharedBody || ruby.delimiters.at(-1)?.associations) enterRubyScope(ruby, '}', []);
    else enterRubyBlockFromHeader(content, index + 1, ruby, '}');
    return;
  }
  if (frame?.expressionDepth === 1) {
    frames.pop();
    return;
  }
  if (frame?.expressionDepth !== undefined) frame.expressionDepth -= 1;
  leaveRubyScope(ruby, '}');
}

function advanceRubyCode(content, index, frame, frames) {
  if (frames.length === 0) {
    frames.push({ ruby: { locals: new Set(), scopes: [], pendingHeredocs: [], listDepth: 0, delimiters: [], statementStart: 0 } });
  }
  const { ruby } = frames[0];
  const code = frame ?? frames[0];
  code.delimiterFloor ??= ruby.delimiters.length;
  if (ruby.methodName?.start === index) {
    const { end } = ruby.methodName;
    ruby.methodName = undefined;
    return end;
  }
  finishRubyRegexpMatches(content, index, code, ruby);
  closeRubyBareParameterHeader(content, index, ruby, code);
  advanceRubyEndlessMethod(content, index, code, ruby);
  return advanceRubyClassHeader(content, index, code, ruby) ??
    advanceRubyRescueHeader(content, index, code, ruby) ??
    advanceRubyMethodNameOperand(content, index, code, frames, ruby) ??
    advanceRubyPatternOrLiteral(content, index, code, frames, ruby) ??
    advanceRubyOrdinaryCode(content, index, frame, frames, ruby);
}

function recordRubyContinuedReceiver(content, index, ruby) {
  if (ruby.methodName) return;
  const qualifier = matchAt(RUBY_COMMAND_QUALIFIER, content, index)?.[0];
  if (!qualifier || (qualifier === '.' && (content[index - 1] === '.' || content[index + 1] === '.'))) return;
  const afterQualifier = index + qualifier.length;
  const start = rubyPatternTriviaEnd(content, afterQualifier, true);
  if (!content.slice(afterQualifier, start).includes('\n')) return;
  const method = rubyMethodName(content, start);
  if (method) ruby.methodName = { start, end: start + method.length };
}

function advanceRubyOrdinaryCode(content, index, frame, frames, ruby) {
  if (content.startsWith('->', index)) return enterRubyLambda(content, index, ruby);
  const char = content[index];
  const code = frame ?? frames[0];
  closeRubyLoopHeader(content, index, code, ruby);
  recordRubyTernary(content, index, code, ruby);
  const lambdaBody = char === '{' && openRubyLambdaBody(ruby, '}');
  recordRubyParallelAssignment(content, index, ruby, code);
  recordRubyParameter(content, index, ruby, code);
  recordRubyStatementStart(content, index, ruby);
  if (char !== '}' || frame?.expressionDepth !== 1) advanceRubyDelimiter(content, index, ruby, lambdaBody);
  if (char === '(' || char === '[') ruby.listDepth += 1;
  if (char === ')' || char === ']') {
    ruby.listDepth = Math.max(0, ruby.listDepth - 1);
    if (char === ')') closeRubyMethodReceiver(content, index, ruby, code);
  }
  if (char === '{' || char === '}') advanceRubyBrace(content, index, frame, frames, ruby, lambdaBody);
  if (char === '.' || char === ':') recordRubyContinuedReceiver(content, index, ruby);
  return recordRubyLocal(content, index, ruby, code);
}

function deliverLexicalComment(content, extension, position, frame, prefix, onComment) {
  const { index, line, startOfLine } = position;
  let end;
  if (prefix === '/*') {
    end = CPP_EXTENSIONS.has(extension)
      ? advanceCppBlockComment(content, index, position) : blockCommentEnd(content, index, extension === 'rs');
  } else if (prefix === '//' && CPP_EXTENSIONS.has(extension)) {
    end = cppLineCommentEnd(content, index);
  } else if (prefix === '<!--' || prefix === '-->') {
    end = index + matchAt(JAVASCRIPT_LINE_TEXT, content, index)[0].length;
  } else {
    const newline = content.indexOf('\n', index);
    end = newline < 0 ? content.length : newline;
  }
  if (extension === 'rb' && frame) frame.expressionComment = { start: index, end };
  onComment({ index, end, line, column: index - startOfLine, prefix, inExpression: (frame?.expressionDepth ?? 0) > 0 });
  return end;
}

function nextJavaScriptPosition(content, index, extension, frame, frames) {
  const char = content[index];
  if (/\s/u.test(char)) return index + 1;
  if (char === '<') recordTypeScriptGenericParameters(content, index, extension, frame);
  advanceJavaScriptClassMember(content, index, extension, frame);
  endJavaScriptDeclarationAtLineBreak(content, index, extension, frame);
  advanceTypeScriptAlias(content, index, frame);
  if (char === '`') {
    frames.push('template');
    frame.regexAllowed = false;
    frame.statementAllowed = false;
    return index + 1;
  }
  const literalEnd = sourceLiteralEnd(content, index, extension, frame) ??
    javaScriptNumericMethodEnd(content, index, extension, frame);
  if (literalEnd !== undefined) {
    recordJavaScriptMethodName(content, index, literalEnd, frame);
    const endsDeclaration = endsJavaScriptModuleSpecifier(content, index, literalEnd, frame);
    frame.regexAllowed = endsDeclaration;
    frame.statementAllowed = endsDeclaration;
    frame.tokenEnd = literalEnd;
    return literalEnd;
  }
  // A TypeScript non-null assertion can follow an expression on the same line.
  // Whitespace and block comments between the two can include line terminators.
  if (char === '!' && !frame.regexAllowed && (extension === 'ts' || extension === 'tsx') &&
      !JAVASCRIPT_LINE_BREAK.test(content.slice(frame.tokenEnd, index))) {
    frame.tokenEnd = index + 1;
    return frame.tokenEnd;
  }
  frame.tokenEnd = advanceJavaScriptToken(content, index, extension, frame, frames);
  return frame.tokenEnd;
}

function advanceSourceCode(content, position, extension, frame, onCode) {
  const { index } = position;
  const end = sourceLiteralEnd(content, index, extension, frame, position.onUnclosedQuote);
  if (end !== undefined) return end;
  onCode?.(index, position.line);
  return index + 1;
}

function nextLexicalSourcePosition(content, extension, js, position, frames, onComment, onCode) {
  const { index } = position;
  const frame = frames.at(-1);
  if (frame === 'template') return advanceJavaScriptTemplate(content, index, frames);
  if (frame?.nextStatement === index) {
    endJavaScriptVariableDeclaration(frame);
    frame.statementAllowed = true;
    frame.regexAllowed = true;
    frame.nextStatement = undefined;
  }
  if (extension === 'rb') {
    const rubyDataEnd = advanceRubyLiteralOrDocumentation(content, position, frame, frames);
    if (rubyDataEnd !== undefined) return rubyDataEnd;
  }
  if (extension === 'jsx' || extension === 'tsx') {
    const jsxNext = advanceJsxPosition(content, extension, position, frame, frames, onComment);
    if (jsxNext !== undefined) return jsxNext;
  }
  const prefix = sourceCommentPrefix(content, index, extension, frame);
  if (prefix !== undefined) return deliverLexicalComment(content, extension, position, frame, prefix, onComment);
  if (js) return nextJavaScriptPosition(content, index, extension, frame, frames);
  const rubyNext = extension === 'rb' ? advanceRubyCode(content, index, frame, frames) : undefined;
  return rubyNext ?? advanceCppHeader(content, position, extension) ??
    advanceSourceCode(content, position, extension, frame, onCode);
}

// One pass over the source preserves real comment boundaries across hunks.
// Rust can also report code positions outside comments and literals.
function scanLexicalSourceComments(content, file, onComment, onRustCode, onUnclosedQuote) {
  // Compilers use the exact uppercase .C suffix for C++ sources.
  const extension = file.endsWith('.C') ? 'cpp' : fileExtension(file);
  const js = JAVASCRIPT_EXTENSIONS.has(extension);
  const onCode = extension === 'rs' ? onRustCode : undefined;
  const frames = js ? [javaScriptCodeFrame(0, javaScriptScriptGoal(content, extension))] : [];
  const position = { index: 0, line: 1, startOfLine: 0, onUnclosedQuote };
  if (js && content.startsWith('#!')) {
    const lineBreak = content.search(JAVASCRIPT_LINE_BREAK);
    advanceSourcePosition(content, position, lineBreak === -1 ? content.length : lineBreak);
  }
  while (position.index < content.length) {
    const end = nextLexicalSourcePosition(content, extension, js, position, frames, onComment, onCode);
    advanceSourcePosition(content, position, end);
  }
}

function lexicalMarkerIndexes(lines, file) {
  if (!usesLexicalCommentScan(file)) return undefined;
  const indexes = new Map();
  scanLexicalSourceComments(lines.join('\n'), file, ({ line, column, prefix, end, index }) => {
    if (indexes.has(line)) return;
    const content = lines[line - 1];
    if (fileExtension(file) !== 'go' && !isCommentBoundary(content, column, file, prefix)) return;
    const comment = content.slice(column, column + end - index);
    const marker = markerIndexInLexicalComment(comment, prefix, file);
    if (marker !== -1) indexes.set(line, column + marker);
  });
  return indexes;
}

function markerIndexInLexicalComment(comment, prefix, file) {
  if (hasMarkerAfterCommentPrefix(comment, markerStartAfterPrefix(comment, 0, prefix))) return 0;
  if (prefix === '/*') return -1;
  // Preserve existing matching within line comments. Block comment prose is
  // handled above as a single lexical region.
  return commentPrefixIndexForMarker(comment, file);
}

function commentPrefixIndexForMarker(content, file, initialQuote, shellScan) {
  const prefixes = commentPrefixesFor(file);
  const activeShellScan = typeof file === 'string' && SHELL_EXTENSIONS.has(fileExtension(file)) ? (shellScan ?? scanShellLine(content)) : undefined;
  for (let index = 0; index < content.length; index += 1) {
    // The boundary rule for "#" depends on which language this file is, so
    // the candidate prefix must be known before it can be checked.
    const prefix = prefixes.find((candidate) => content.startsWith(candidate, index));
    if (!prefix) {
      continue;
    }
    if (!isCommentBoundary(content, index, file, prefix, activeShellScan)) {
      continue;
    }
    if (index !== activeShellScan?.commentIndex && isInsideQuotedRegion(content, index, file, initialQuote, activeShellScan)) {
      continue;
    }
    if (hasMarkerAfterCommentPrefix(content, markerStartAfterPrefix(content, index, prefix))) {
      return index;
    }
  }
  return -1;
}

function hasInlineSuppressionMarker(content, file) {
  return markerIndexesInFile(content.split('\n').map(stripTrailingCR), file).size !== 0;
}

function parseHunkHeader(rawLine, file) {
  const match = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/.exec(rawLine);
  if (!match) {
    throw new SyntaxError(`Unable to parse inline suppression diff hunk for ${file}.`);
  }
  return {
    oldLines: match[2] === undefined ? 1 : Number.parseInt(match[2], 10),
    newStart: Number.parseInt(match[3], 10),
    newLines: match[4] === undefined ? 1 : Number.parseInt(match[4], 10),
  };
}

function parseHunkStart(rawLine, file) {
  return parseHunkHeader(rawLine, file).newStart;
}

function patchLines(patch) {
  return (patch.endsWith('\n') ? patch.slice(0, -1) : patch).split('\n');
}

// Git's patch (and a CRLF-encoded file's own content) retains the line's
// original trailing "\r" for a CRLF-encoded source file; comparing or
// validating that content without stripping it would either reject an
// otherwise valid suppression as containing a disallowed control character
// or desync the fingerprint/occurrence count from the self-hosted shell
// gate, which reads the same file through a different path.
function stripTrailingCR(line) {
  return line.endsWith('\r') ? line.slice(0, -1) : line;
}

function truncatedPatchError(file) {
  return new RangeError(`Inline suppression diff patch for ${file} is incomplete or truncated; refusing to publish tracking mutations.`);
}

function assertCompleteHunk(file, hunk) {
  if (!hunk) {
    return;
  }
  if (hunk.oldSeen !== hunk.oldLines || hunk.newSeen !== hunk.newLines) {
    throw truncatedPatchError(file);
  }
}

function patchLineStats(patch, file) {
  const stats = { additions: 0, deletions: 0 };
  let hunk;
  for (const rawLine of patchLines(patch)) {
    if (rawLine.startsWith('@@ ')) {
      assertCompleteHunk(file, hunk);
      const header = parseHunkHeader(rawLine, file);
      hunk = { oldLines: header.oldLines, newLines: header.newLines, oldSeen: 0, newSeen: 0 };
      continue;
    }
    if (!hunk) {
      continue;
    }
    if (rawLine.startsWith('+')) {
      stats.additions += 1;
      hunk.newSeen += 1;
      continue;
    }
    if (rawLine.startsWith('-')) {
      stats.deletions += 1;
      hunk.oldSeen += 1;
      continue;
    }
    if (rawLine.startsWith('\\')) {
      continue;
    }
    hunk.oldSeen += 1;
    hunk.newSeen += 1;
  }
  assertCompleteHunk(file, hunk);
  return stats;
}

function assertCompletePatch(file) {
  if (typeof file.patch !== 'string') {
    return;
  }
  if (!Number.isInteger(file.additions) || !Number.isInteger(file.deletions)) {
    throw truncatedPatchError(file.filename);
  }
  const stats = patchLineStats(file.patch, file.filename);
  if (stats.additions !== file.additions || stats.deletions !== file.deletions) {
    throw truncatedPatchError(file.filename);
  }
}

function patchCouldContainMarker(patch) {
  const lower = patch.toLowerCase();
  return MARKER_SUBSTRINGS.some((substring) => lower.includes(substring));
}

async function scanPatch(records, { github, file, patch, context, headSHA }) {
  validateFile(file);
  if (typeof patch !== 'string') {
    throw new TypeError(`Inline suppression diff patch is unavailable for ${file}; refusing to publish tracking mutations.`);
  }

  // No recognized marker name appears anywhere in this patch, so no line
  // in it -- regardless of comment or quote state -- could possibly match
  // one; skip the Contents/Blob API fetch entirely rather than paying for
  // it on every scanned file.
  if (!patchCouldContainMarker(patch)) {
    return;
  }

  // The diff's own context window (GitHub's default 3 lines) cannot reveal
  // a multi-line construct that opens further above a hunk than that
  // window reaches; only the complete head file can. Fetch it once per
  // file and reuse it both to seed each hunk's starting quote state and to
  // derive each marker's true occurrence ordinal -- the self-hosted shell
  // gate reads the same complete file and must land on the same answers
  // for both.
  const headContent = await fetchFullFileContent({ github, context, file, ref: headSHA });
  const headLines = headContent.split('\n').map(stripTrailingCR);

  scanPatchLines(records, { file, patch, context, headSHA, headLines });
}

// The queue audits the complete immutable tree, including unchanged files.
// Return locations without allowing tracking metadata to waive a marker.
function markerIndexesInFile(lines, file) {
  const lexical = lexicalMarkerIndexes(lines, file);
  if (lexical !== undefined) return lexical;
  let state = {};
  const indexes = new Map();
  for (const [index, line] of lines.entries()) {
    const shellScan = typeof file === 'string' && SHELL_EXTENSIONS.has(fileExtension(file)) ? scanShellLine(line, state.shellState) : undefined;
    const marker = commentPrefixIndexForMarker(line, file, state.quoteState, shellScan);
    if (marker !== -1) {
      indexes.set(index + 1, marker);
    }
    state = {
      quoteState: carryQuoteState(line, file, state.quoteState, shellScan),
      shellState: shellScan?.state ?? state.shellState,
    };
  }
  return indexes;
}

function scanFullFileMarkers(content, file) {
  return [...markerIndexesInFile(content.split('\n').map(stripTrailingCR), file).keys()];
}

function localAddedLines(diff) {
  const additions = new Map();
  let file;
  let line = 0;
  let remaining = 0;
  for (const raw of patchLines(diff)) {
    if (remaining === 0 && raw.startsWith('+++ b/')) {
      file = raw.slice(6).replace(/\t$/, '');
    } else if (raw.startsWith('@@ ')) {
      const hunk = parseHunkHeader(raw, file);
      line = hunk.newStart;
      remaining = hunk.newLines;
    } else if (remaining > 0 && (raw.startsWith('+') || raw.startsWith(' '))) {
      if (file && isSourceFile(file) && raw.startsWith('+')) {
        if (!additions.has(file)) additions.set(file, new Map());
        additions.get(file).set(line, stripTrailingCR(raw.slice(1)));
      }
      line += 1;
      remaining -= 1;
    }
  }
  return additions;
}

function writeLocalFileMarkers(file, lines, addedLines, stdout) {
  if (addedLines === undefined) return;
  const markers = markerIndexesInFile(lines, file);
  for (const [line, content] of addedLines) {
    if (lines[line - 1] !== content) throw new Error(`Inline suppression diff does not match ${file}:${line} in the checked tree.`);
    const column = markers.get(line);
    if (column === undefined) continue;
    const fields = [file, String(line), content, content.slice(column)];
    if (fields.some((field) => field.includes('\0'))) throw new Error(`Unsupported inline suppression record in ${file}:${line}.`);
    stdout.write(`${fields.join('\0')}\0`);
  }
}

async function* localBundleLines(input) {
  let partial = [];
  for await (const chunk of input) {
    const lines = chunk.split('\n');
    partial.push(lines[0]);
    if (lines.length === 1) continue;
    yield stripTrailingCR(partial.join(''));
    for (let index = 1; index < lines.length - 1; index += 1) {
      yield stripTrailingCR(lines[index]);
    }
    partial = [lines.at(-1)];
  }
  const remainder = partial.join('');
  if (remainder !== '') yield stripTrailingCR(remainder);
}

async function scanLocalDiffBundle(input, diff, stdout) {
  const additions = localAddedLines(diff);
  let file;
  let lines = [];
  for await (const rawLine of localBundleLines(input)) {
    if (rawLine.startsWith('\u0001')) {
      writeLocalFileMarkers(file, lines, additions.get(file), stdout);
      additions.delete(file);
      file = rawLine.slice(1);
      lines = [];
    } else if (additions.has(file)) {
      lines.push(rawLine);
    }
  }
  writeLocalFileMarkers(file, lines, additions.get(file), stdout);
  additions.delete(file);
  if (additions.size > 0) throw new Error('Inline suppression source bundle omitted changed files.');
}

function scanPatchLines(records, { file, patch, context, headSHA, headLines }) {
  const markers = markerIndexesInFile(headLines, file);
  let line = 0;
  for (const rawLine of patchLines(patch)) {
    if (rawLine.startsWith('@@ ')) {
      line = parseHunkStart(rawLine, file);
      continue;
    }
    if (rawLine.startsWith('-') || rawLine.startsWith('\\')) continue;
    if (rawLine.startsWith('+')) {
      const content = stripTrailingCR(rawLine.slice(1));
      if (content !== headLines[line - 1]) throw new Error(`Inline suppression diff does not match ${file}:${line} in the head tree.`);
      const markerIndex = markers.get(line);
      if (markerIndex !== undefined) recordPatchMarker(records, { file, line, content, context, headSHA, headLines, markerIndex });
    }
    line += 1;
  }
}

function recordPatchMarker(records, { file, line, content, context, headSHA, headLines, markerIndex }) {
  if (records.size >= MAX_RECORDS) {
    throw new RangeError(`Inline suppression records exceed the ${MAX_RECORDS}-record publication limit.`);
  }
  const occurrence = occurrenceInLines(headLines, line, content);
  addSuppression(records, { file, line, content, context, headSHA, occurrence, markerIndex });
}

async function changedFileCount({ github, context, pull }) {
  if (Number.isInteger(pull.changed_files)) {
    return pull.changed_files;
  }
  const response = await github.rest.pulls.get({
    owner: context.repo.owner,
    repo: context.repo.repo,
    pull_number: pull.number,
  });
  if (!Number.isInteger(response.data.changed_files)) {
    throw new TypeError('Pull request changed file count is unavailable; refusing to publish tracking mutations.');
  }
  return response.data.changed_files;
}

async function fetchCurrentPull({ github, context, pull }) {
  const response = await github.rest.pulls.get({
    owner: context.repo.owner,
    repo: context.repo.repo,
    pull_number: pull.number,
  });
  return response.data;
}

function assertMutablePull(pull) {
  if (!pull?.number || !pull?.base?.sha || !pull?.head?.sha) {
    throw new TypeError('Pull request base and head SHAs are required to recompute inline suppression records.');
  }
  if (pull.state && pull.state !== 'open') {
    throw new RangeError(`Pull request #${pull.number} is ${pull.state}; refusing to publish tracking mutations.`);
  }
}

function assertCurrentPullMatchesEvent({ eventPull, currentPull }) {
  if (!currentPull?.head?.sha) {
    throw new TypeError('Current pull request head SHA is unavailable; refusing to publish tracking mutations.');
  }
  if (currentPull.head.sha !== eventPull.head.sha) {
    throw new RangeError(
      `Pull request #${eventPull.number} head changed from event SHA ${eventPull.head.sha} to ${currentPull.head.sha}; refusing to use stale inline suppression diff records.`,
    );
  }
  if (!currentPull?.base?.sha) {
    throw new TypeError('Current pull request base SHA is unavailable; refusing to publish tracking mutations.');
  }
  if (currentPull.base.sha !== eventPull.base.sha) {
    throw new RangeError(
      `Pull request #${eventPull.number} base changed from event SHA ${eventPull.base.sha} to ${currentPull.base.sha}; refusing to use a diff computed against a different base than the event.`,
    );
  }
}

function assertTrustedFileCount(count) {
  if (count > MAX_CHANGED_FILES) {
    throw new RangeError(`Pull request changed file count ${count} exceeds the ${MAX_CHANGED_FILES}-file trusted diff limit; refusing to publish tracking mutations.`);
  }
}

async function listChangedFiles({ github, context, pull, expectedCount }) {
  const files = await github.paginate(github.rest.pulls.listFiles, {
    owner: context.repo.owner,
    repo: context.repo.repo,
    pull_number: pull.number,
    per_page: 100,
  });
  if (files.length !== expectedCount) {
    throw new RangeError(`Trusted inline suppression recomputation saw ${files.length} changed files but GitHub reports ${expectedCount}; refusing to publish tracking mutations.`);
  }
  return files;
}

function tracksSource(file) {
  return TRACKED_FILE_STATUSES.has(file.status) && isSourceFile(file.filename);
}

function hasMissingPatch(file) {
  return file.patch === undefined || file.patch === null;
}

function isPatchlessRename(file) {
  return file.status === 'renamed' && hasMissingPatch(file) && file.additions === 0 && file.deletions === 0;
}

async function collectSuppressionRecords({ github, files, context, pull }) {
  // Each scan consumes the preceding record set so the publication limit
  // stops later content reads, and record order follows GitHub's file order.
  const records = await files.reduce((previous, file) => previous.then(async (collected) => {
    if (!tracksSource(file) || isPatchlessRename(file)) {
      return collected;
    }
    if (hasMissingPatch(file)) {
      await verifyPatchlessSource({ github, context, file, ref: pull.head.sha });
      return collected;
    }
    assertCompletePatch(file);
    await scanPatch(collected, {
      github,
      file: file.filename,
      patch: file.patch,
      context,
      headSHA: pull.head.sha,
    });
    return collected;
  }), Promise.resolve(new Map()));
  if (records.size > MAX_RECORDS) {
    throw new RangeError(`Inline suppression records exceed the ${MAX_RECORDS}-record publication limit.`);
  }
  return records;
}

async function recomputeSuppressionRecords({ github, context }) {
  const eventPull = context.payload.pull_request;
  assertMutablePull(eventPull);
  const pull = await fetchCurrentPull({ github, context, pull: eventPull });
  assertMutablePull(pull);
  assertCurrentPullMatchesEvent({ eventPull, currentPull: pull });
  const count = await changedFileCount({ github, context, pull });
  assertTrustedFileCount(count);
  const files = await listChangedFiles({ github, context, pull, expectedCount: count });
  const patchlessCount = files.filter((file) => tracksSource(file) && hasMissingPatch(file) && !isPatchlessRename(file)).length;
  if (patchlessCount > MAX_PATCHLESS_FILES) {
    throw new RangeError(`Pull request exceeds the ${MAX_PATCHLESS_FILES}-file missing patch verification limit.`);
  }
  await assertUnchangedPull({ github, context, eventPull, count });
  const records = await collectSuppressionRecords({ github, files, context, pull });
  if (patchlessCount > 0) {
    await assertUnchangedPull({ github, context, eventPull, count });
  }
  return { records, pull };
}

async function assertUnchangedPull({ github, context, eventPull, count }) {
  const refreshedPull = await fetchCurrentPull({ github, context, pull: eventPull });
  assertMutablePull(refreshedPull);
  assertCurrentPullMatchesEvent({ eventPull, currentPull: refreshedPull });
  if (refreshedPull.changed_files !== count) {
    throw new RangeError('Pull request changed file count drifted while recomputing inline suppression records; refusing to publish tracking mutations.');
  }
}

function pullMarkerFor(pullNumber) {
  return `lopper-inline-suppression-pr:${pullNumber}`;
}

function trackingBody(record, pullNumber) {
  return [
    `<!-- lopper-inline-suppression:${record.fingerprint} -->`,
    `<!-- ${pullMarkerFor(pullNumber)} -->`,
    '',
    '## Inline analysis suppression tracking',
    '',
    `- Location: \`${record.file}:${record.line}\``,
    `- Source: ${record.source}`,
    `- Rationale: ${record.rationale}`,
    `- Owner: ${record.owner}`,
    `- Removal condition: ${record.remove_when}`,
    '',
    'Source line:',
    '',
    '```text',
    escapeFence(record.content),
    '```',
  ].join('\n');
}

function fingerprintFromIssueBody(body) {
  if (typeof body !== 'string') {
    return undefined;
  }
  return /lopper-inline-suppression:([0-9a-f]{64})/.exec(body)?.[1];
}

function issueBodyIncludesMarker(issue, marker) {
  if (typeof issue.body !== 'string') {
    return false;
  }
  // trackingBody() always writes the fingerprint marker on the issue
  // body's first line and the pull marker on its second; requiring an
  // exact match there (rather than a substring search anywhere in the
  // body) keeps a suppression's own attacker-controlled source-line
  // content -- also echoed into this same body, further down -- from
  // being able to spoof a canonical marker for a fingerprint or pull
  // number it doesn't actually own.
  const headerLines = issue.body.split('\n', 2);
  return headerLines.includes(`<!-- ${marker} -->`);
}

function issueHasTrustedTrackerOwner(issue) {
  return issue.user?.type === 'Bot' && TRUSTED_TRACKER_LOGINS.has(issue.user?.login);
}

function isTrustedTrackingIssue(issue, marker) {
  return (
    issue &&
    !issue.pull_request &&
    Number.isInteger(issue.number) &&
    issueHasTrustedTrackerOwner(issue) &&
    issueBodyIncludesMarker(issue, marker)
  );
}

async function upsertTrackingIssue({ github, context, record, pullNumber }) {
  const marker = `lopper-inline-suppression:${record.fingerprint}`;
  const pullMarker = pullMarkerFor(pullNumber);
  const title = `ci: track inline suppression in ${record.file}:${record.line}`;
  const body = trackingBody(record, pullNumber);
  // Scope reuse to (fingerprint, pull) so two different pull requests that
  // happen to add an identical suppression never share one tracking issue:
  // closing one PR's suppression would otherwise close the issue for the
  // other PR's still-present exception.
  // Constrain the search itself to the trusted author: without this, an
  // untrusted issue matching the marker text could occupy the capped
  // result set ahead of the real trusted issue and make this incorrectly
  // conclude none exists, creating an accumulating duplicate each run.
  const searchTrackingIssue = async () => github.rest.search.issuesAndPullRequests({
    q: `repo:${context.repo.owner}/${context.repo.repo} is:issue is:open author:github-actions[bot] ${marker} ${pullMarker}`,
    per_page: 2,
  });
  const findTrustedExisting = async () => {
    const results = await searchTrackingIssue();
    return results.data.items.find(
      (item) => isTrustedTrackingIssue(item, marker) && issueBodyIncludesMarker(item, pullMarker),
    );
  };
  const existing = await findTrustedExisting();
  if (existing) {
    await github.rest.issues.update({
      owner: context.repo.owner,
      repo: context.repo.repo,
      issue_number: existing.number,
      title,
      body,
    });
    return { action: 'updated', number: existing.number };
  }
  let created;
  try {
    created = await github.rest.issues.create({
      owner: context.repo.owner,
      repo: context.repo.repo,
      title,
      body,
    });
  } catch (error) {
    const concurrentExisting = await findTrustedExisting();
    if (concurrentExisting) {
      await github.rest.issues.update({
        owner: context.repo.owner,
        repo: context.repo.repo,
        issue_number: concurrentExisting.number,
        title,
        body,
      });
      return { action: 'updated', number: concurrentExisting.number };
    }
    throw error;
  }
  return { action: 'opened', number: created.data.number };
}

async function findTrustedTrackingIssuesForPull({ github, context, pullNumber }) {
  const marker = pullMarkerFor(pullNumber);
  const results = await github.rest.search.issuesAndPullRequests({
    q: `repo:${context.repo.owner}/${context.repo.repo} is:issue is:open author:github-actions[bot] ${marker}`,
    per_page: 100,
  });
  return results.data.items.filter((item) => isTrustedTrackingIssue(item, marker));
}

async function reconcileDisappearedSuppressions({ github, context, pull, records, core }) {
  const tracked = await findTrustedTrackingIssuesForPull({ github, context, pullNumber: pull.number });
  const disappeared = tracked.filter((issue) => {
    const fingerprint = fingerprintFromIssueBody(issue.body);
    return fingerprint && !records.has(fingerprint);
  });
  await closeTrackingIssues({
    github, context, core, issues: disappeared,
    reason: `the suppression no longer appears in pull request #${pull.number}`,
  });
}

function closeTrackingIssues({ github, context, core, issues, reason }) {
  // GitHub writes remain serialized and fail fast; do not burst mutations
  // against the secondary rate limit or continue after a failed close.
  return issues.reduce((previous, issue) => previous.then(async () => {
    await github.rest.issues.update({
      owner: context.repo.owner,
      repo: context.repo.repo,
      issue_number: issue.number,
      state: 'closed',
      state_reason: 'not_planned',
    });
    core.info(`Closed inline suppression tracking issue #${issue.number}; ${reason}.`);
  }), Promise.resolve());
}

async function cleanupClosedPullTrackingIssues({ github, context, core }) {
  const pull = context.payload.pull_request;
  if (!pull?.number) {
    throw new TypeError('Pull request number is required to clean up inline suppression tracking issues.');
  }
  const tracked = await findTrustedTrackingIssuesForPull({ github, context, pullNumber: pull.number });
  await closeTrackingIssues({
    github, context, core, issues: tracked,
    reason: `pull request #${pull.number} closed without merging`,
  });
}

async function trackInlineSuppressions({ github, context, core }) {
  if (context.payload.action === 'closed') {
    // Every other trigger (opened/edited/synchronize/reopened/ready_for_review)
    // only ever runs while the pull request is open, so reconciliation for a
    // suppression that disappears mid-review is already handled by
    // reconcileDisappearedSuppressions on the next such event. A pull request
    // that closes without merging gets no further event, so its bot-created
    // issues would otherwise stay open indefinitely for suppressions that
    // never entered the repository. A merged pull request's suppressions did
    // land, so its tracking issues correctly remain open; nothing to do.
    const pull = context.payload.pull_request;
    if (pull?.merged) {
      core.info(`Pull request #${pull.number} merged; its inline suppression tracking issues remain open.`);
      return;
    }
    await cleanupClosedPullTrackingIssues({ github, context, core });
    return;
  }

  const { records, pull } = await recomputeSuppressionRecords({ github, context });
  await reconcileDisappearedSuppressions({ github, context, pull, records, core });
  if (records.size === 0) {
    core.info('No inline suppression records were produced.');
    return;
  }

  // Preserve the same serialized, fail-fast write policy used for closes.
  await [...records.values()].reduce((previous, record) => previous.then(async () => {
    const result = await upsertTrackingIssue({ github, context, record, pullNumber: pull.number });
    const verb = result.action === 'updated' ? 'Updated' : 'Opened';
    core.info(`${verb} inline suppression tracking issue #${result.number} for ${record.file}:${record.line}.`);
  }), Promise.resolve());
}

module.exports = trackInlineSuppressions;
module.exports.scanLocalDiffBundle = scanLocalDiffBundle;
module.exports.testables = {
  MAX_CHANGED_FILES,
  MAX_RECORDS,
  addSuppression,
  commentPrefixesFor,
  escapeFence,
  fingerprintFor,
  hasInlineSuppressionMarker,
  isSourceFile,
  isTrustedTrackingIssue,
  metadataValue,
  parseHunkStart,
  recomputeSuppressionRecords,
  scanFullFileMarkers,
  scanLexicalSourceComments,
  scanPatch,
  trackingBody,
  usesLexicalCommentScan,
  validateFile,
};
