'use strict';

const crypto = require('node:crypto');

const MAX_CHANGED_FILES = 3000;
const MAX_RECORDS = 100;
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

function startShellCase(frame) {
  if (frame.caseMode) frame.enclosingCase = { mode: frame.caseMode, parent: frame.enclosingCase };
  frame.caseMode = 'word';
}

function endShellCase(frame) {
  frame.caseMode = frame.enclosingCase?.mode;
  frame.enclosingCase = frame.enclosingCase?.parent;
}

function finishShellWord(state) {
  const frame = shellCurrentCommandFrame(state);
  if (!frame || (!frame.word && frame.wordEligible)) return;
  if (frame.word === 'case' && frame.commandStart && frame.wordEligible && !shellInCasePattern(frame)) startShellCase(frame);
  else if (frame.word === 'in' && frame.caseMode === 'word') frame.caseMode = 'pattern';
  else if (shellWordClosesCase(frame)) endShellCase(frame);
  frame.commandStart = shellWordStartsCommand(frame);
  frame.word = '';
  frame.wordEligible = true;
}

function enterShellExpansion(state, kind) {
  state.frames.push({ kind, returnQuote: state.quote, word: '', wordEligible: true, commandStart: true });
  state.quote = undefined;
}

function shellHereDelimiterEscape(content, index, quote) {
  const next = content[index + 1];
  if (next === undefined) return undefined;
  if (quote === '"' && !['"', '\\', '$', '`'].includes(next)) {
    return { text: content[index], width: 1 };
  }
  return { text: next, width: 2 };
}

function shellHereDelimiterToken(content, index, quote) {
  const char = content[index];
  if (char === quote) return { text: '', quote: undefined, width: 1 };
  if (!quote && (char === "'" || char === '"')) return { text: '', quote: char, width: 1, quoted: true };
  if (char === '\\' && quote !== "'") {
    const escape = shellHereDelimiterEscape(content, index, quote);
    return escape && { ...escape, quote, quoted: true };
  }
  // Complex expansion-shaped delimiter words are ambiguous to this lexer.
  if (!quote && (char === '$' || char === '`')) return undefined;
  return { text: char, quote, width: 1 };
}

function readShellHereDelimiter(content, start) {
  let index = start;
  while (content[index] === ' ' || content[index] === '\t') index += 1;
  if (content[index] === '#') return undefined;
  const wordStart = index;
  let delimiter = '';
  let quote;
  let quoted = false;
  while (index < content.length) {
    if (!quote && /[ \t;&|()<>]/.test(content[index])) break;
    const token = shellHereDelimiterToken(content, index, quote);
    if (!token) return undefined;
    delimiter += token.text;
    quote = token.quote;
    quoted ||= Boolean(token.quoted);
    index += token.width;
  }
  if (quote || index === wordStart) return undefined;
  return { delimiter, quoted, end: index };
}

function readShellHereDocument(content, index, state) {
  if (state.quote || !content.startsWith('<<', index) || content[index - 1] === '<' ||
      content[index + 2] === '<') return undefined;
  const frame = state.frames.findLast((entry) => entry.kind !== 'group');
  if (frame && frame.kind !== 'command' && frame.kind !== 'subshell') return undefined;
  const stripTabs = content[index + 2] === '-';
  const word = readShellHereDelimiter(content, index + (stripTabs ? 3 : 2));
  return word && { ...word, start: index, stripTabs, topLevel: state.frames.length === 0 };
}

function nextShellQuotedIndex(content, index, state) {
  const char = content[index];
  if (!state.quote) return undefined;
  if (state.quote === 'heredoc') {
    if (char === '\\' && ['\\', '$', '`'].includes(content[index + 1])) return index + 2;
    return char !== '$' ? index + 1 : undefined;
  }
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

// A POSIX function declarator introduces another command position. Its
// parentheses belong to the name, so they do not open a group or close the
// surrounding substitution. Bash's separate function-keyword syntax is excluded.
function shellFunctionDeclarator(content, index, frame) {
  if (!frame?.commandStart || !frame.wordEligible || (frame.caseMode && frame.caseMode !== 'body')) return 0;
  if (!/^[A-Za-z_]\w*$/.test(frame.word)) return 0;
  const suffix = /^[ \t]*\([ \t]*\)/.exec(content.slice(index));
  return suffix?.[0].length ?? 0;
}

function finishShellFrameWord(content, index, state) {
  if (!shellWordBoundary(content[index])) return 0;
  const command = shellCurrentCommandFrame(state);
  const width = shellFunctionDeclarator(content, index, command);
  if (width) command.word = '';
  else finishShellWord(state);
  return width;
}

function advanceShellFrame(content, index, state, expansionClosers) {
  const char = content[index];
  const declaratorWidth = finishShellFrameWord(content, index, state);
  if (declaratorWidth) return declaratorWidth;
  const frame = state.frames.at(-1);
  if (char === '(' && frame?.kind !== 'parameter') openShellGroup(state);
  else if (char === '}' && frame?.kind === 'parameter') {
    closeShellFrame(state, frame);
  } else if (char === ')' && content[index + 1] === ')' &&
      (frame?.kind === 'arithmetic' || frame?.kind === 'arithmetic-command')) {
    closeShellFrame(state, frame);
    if (frame.kind === 'arithmetic') expansionClosers.add(index + 1);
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

function advanceShellSyntax(content, index, state, expansionClosers) {
  const char = content[index];
  if (char === "'" || char === '"' || char === '`') {
    makeShellWordIneligible(state);
    state.quote = char;
    return 1;
  }
  if (!state.quote && char === '$' && content[index + 1] === "'") {
    makeShellWordIneligible(state);
    state.quote = 'ansi';
    return 2;
  }
  if (!state.quote && content.startsWith('((', index) && state.frames.at(-1)?.kind !== 'parameter') {
    enterShellExpansion(state, 'arithmetic-command');
    return 2;
  }
  return shellExpansionWidth(content, index, state) ?? advanceShellFrame(content, index, state, expansionClosers);
}

function scanShellLine(content, initialState = {}) {
  const state = {
    quote: initialState.quote,
    frames: (initialState.frames ?? []).map((frame) => ({ ...frame })),
    pendingHereDocuments: [...(initialState.pendingHereDocuments ?? [])],
  };
  const continuedHereDocument = Boolean(initialState.lineContinues) || state.pendingHereDocuments.length > 0;
  const expansionClosers = new Set();
  const literalHashIndices = new Set();
  let commentIndex = -1;
  let lineContinues = false;
  let index = 0;
  while (index < content.length) {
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
    const hereDocument = readShellHereDocument(content, index, state);
    if (hereDocument) {
      finishShellWord(state);
      state.pendingHereDocuments.push(hereDocument);
      index = hereDocument.end;
      continue;
    }
    index += advanceShellSyntax(content, index, state, expansionClosers);
  }
  finishShellLine(state, lineContinues);
  state.lineContinues = lineContinues;
  const hereDocuments = !lineContinues && !state.quote ? state.pendingHereDocuments.splice(0) : [];
  return { state, expansionClosers, commentIndex, literalHashIndices, hereDocuments, continuedHereDocument };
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

async function fetchFullFileContent({ github, context, file, ref }) {
  const { data } = await github.rest.repos.getContent({
    owner: context.repo.owner,
    repo: context.repo.repo,
    path: file,
    ref,
  });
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
const CPP_PP_NUMBER = /\.?\d(?:[eEpP][+-]|'\p{ID_Continue}|[.\p{ID_Continue}])*/uy;
const REGEX_PREFIX_WORDS = new Set(['await', 'case', 'delete', 'extends', 'in', 'instanceof', 'new', 'return', 'throw', 'typeof', 'void', 'yield']);
const JAVASCRIPT_CONTROL_WORDS = new Set(['catch', 'for', 'if', 'switch', 'while', 'with']);
const JAVASCRIPT_BLOCK_WORDS = new Set(['do', 'else', 'finally', 'try']);
const JAVASCRIPT_DECLARATION_WORDS = new Set(['const', 'let', 'var']);
const TYPESCRIPT_BODY_DECLARATIONS = new Set(['enum', 'interface', 'module', 'namespace']);
const CPP_RAW_START = /(?:u8|u|U|L)?R"([^\s()\\]{0,16})\(/y;
const RUST_RAW_START = /(?:br|cr|r)(#{0,255})"/y;
const SOURCE_IDENTIFIER = /[$_\p{ID_Start}][$\p{ID_Continue}\p{Join_Control}]*/uy;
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

function rawLiteralEnd(content, index, extension) {
  if (extension === 'go' && content[index] === '`') {
    return delimiterEnd(content, index + 1, '`');
  }
  if (!sourceTokenBoundary(content, index)) return undefined;
  const cpp = CPP_EXTENSIONS.has(extension) ? matchAt(CPP_RAW_START, content, index) : null;
  if (cpp) return delimiterEnd(content, index + cpp[0].length, `)${cpp[1]}"`);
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
const RUBY_LOCAL_ASSIGNMENT = /[ \t]*(?:=(?![=>~])|(?:&&|\|\||\*\*|<<|>>|[+*/%&|^-])=)/y;
const RUBY_PARALLEL_ASSIGNMENT = /=(?![=>~])/y;
const RUBY_PARALLEL_BINDING = /[ \t\r\n]*\*?([\p{ID_Start}_]\p{ID_Continue}*)/uy;
const RUBY_COMMAND_NAME = /^[\p{ID_Start}_]\p{ID_Continue}*[!?]?$/u;
const RUBY_METHOD_NAME = /[ \t]+(?:self\.)?[\p{ID_Start}_]\p{ID_Continue}*[!?=]?/uy;
const RUBY_HEADER_SPACE = /[ \t]*/y;
const RUBY_PARAMETER_LINE = /[^\r\n]*/y;
const RUBY_BARE_PARAMETERS = /([^()#;\r\n]+)(?=[#;\r\n]|$)/y;
const RUBY_BLOCK_SCOPE = /[ \t]*\|([^|\r\n]*)\|/y;
const RUBY_PARAMETER_NAME = /^[\p{ID_Start}_]\p{ID_Continue}*$/u;
const RUBY_RESCUE_TARGET = /[ \t]*=>[ \t]*([\p{ID_Start}_]\p{ID_Continue}*)/uy;
const RUBY_RESCUE_CLASS = /[ \t]*(?:::)?\p{Uppercase_Letter}\p{ID_Continue}*(?:::\p{Uppercase_Letter}\p{ID_Continue}*)*/uy;
const RUBY_RESCUE_CONTINUATION = /[ \t]*,[ \t\r\n]*/y;
const RUBY_RESCUE_BODY = /[ \t]*(?:[;\r\n#]|then\b|$)/y;
const RUBY_FOR_SEPARATOR = /[ \t]+in(?![!?\p{ID_Continue}])/uy;
const RUBY_FOR_TARGET = /[ \t\r\n]*(?:([(),*])|((?:@{1,2}|\$)?[\p{ID_Start}_]\p{ID_Continue}*))/uy;
const RUBY_LOCAL_NAME = /^(?!\p{Uppercase_Letter})[\p{ID_Start}_]/u;
const RUBY_NESTED_SCOPES = new Set(['begin', 'case']);
const RUBY_EXPRESSION_PREFIXES = new Set(['and', 'begin', 'case', 'else', 'elsif', 'if', 'next', 'not', 'or',
  'return', 'then', 'unless', 'until', 'when', 'while', 'yield']);
const RUBY_HASH_ARGUMENT_KEYWORDS = new Set(['break', 'next', 'return', 'yield']);
const RUBY_COMMAND_CONTEXT_KEYWORDS = new Set(['and', 'case', 'do', 'else', 'elsif', 'end', 'if', 'not', 'or',
  'then', 'unless', 'until', 'when', 'while']);
const RUBY_PATTERN_END_WORDS = new Set(['and', 'else', 'end', 'if', 'in', 'or', 'then', 'unless']);
const RUBY_PATTERN_DELIMITERS = new Map([['(', ')'], ['[', ']'], ['{', '}']]);
const RUBY_QUOTED_PATTERN_KEY = /(['"])([\p{ID_Start}_]\p{ID_Continue}*)\1:(?!:)/uy;
const RUBY_COMMAND_PART = /[ \t]*([\p{ID_Start}_]\p{ID_Continue}*[!?]?)/uy;
const RUBY_COMMAND_QUALIFIER = /(?:&?\.|::)/y;
const RUBY_COMMAND_SPACE = /(?:[ \t]|\\\r?\n)*/y;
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
const RUBY_HEREDOC_HEAD = /<<([-~]?)(?:([\p{ID_Start}_]\p{ID_Continue}*)|'([^'\r\n]+)'|"([^"\r\n]+)"|`([^`\r\n]+)`)/uy;
const RUBY_DOCUMENTATION_BEGIN = /=begin(?=[ \t\r\n\f\v]|$)/y;
const RUBY_DOCUMENTATION_END = /=end(?=[ \t\r\n\f\v]|$)/y;

function rubyPercentFrame(content, index, ruby) {
  if (content[index] !== '%') return undefined;
  const form = content[index + 1];
  const explicitForm = /[qQwWiIrsx]/.test(form ?? '');
  const start = index + (explicitForm ? 2 : 1);
  const raw = content[start];
  // A percent delimiter is one non-alphanumeric ASCII byte.
  if (raw === undefined || raw.codePointAt(0) > 127 || /[a-zA-Z0-9]/.test(raw)) return undefined;
  if (!rubyStartsLiteral(content, index, ruby, explicitForm || !isWhitespace(raw))) return undefined;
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

const RUBY_PARAMETER_BINDING = /^(?:\*{1,2}|&)?([\p{ID_Start}_]\p{ID_Continue}*)/u;
const RUBY_PARAMETER_TRAILER = /^[ \t]*(?::(?!:)|=(?![=>~])|$)/u;
const RUBY_PARAMETER_ANONYMOUS = new Set(['', '*', '**', '&', '...']);
const RUBY_PARAMETER_DEFAULT_CLOSE = new Map([['(', ')'], ['[', ']'], ['{', '}']]);

function advanceRubyParameterDefault(text, index, closers) {
  const char = text[index];
  if ("'\"\x60".includes(char)) {
    const end = escapedLiteralEnd(text, index, false);
    return end > index + 1 && text[end - 1] === char ? end - 1 : undefined;
  }
  // Defaults with separate literal grammar need the enclosing Ruby parser.
  if ('/%#\\'.includes(char)) return undefined;
  if (RUBY_PARAMETER_DEFAULT_CLOSE.has(char)) closers.push(RUBY_PARAMETER_DEFAULT_CLOSE.get(char));
  else if (')]}'.includes(char) && closers.pop() !== char) return undefined;
  return index;
}

function rubyParameterEntries(text, closing) {
  const entries = [];
  const closers = [];
  let start = 0;
  let cursor = 0;
  while (cursor < text.length) {
    const char = text[cursor];
    if (closers.length === 0 && char === closing) return [...entries, text.slice(start, cursor)];
    if (closers.length === 0 && ',;'.includes(char)) {
      entries.push(text.slice(start, cursor));
      cursor += 1;
      start = cursor;
      continue;
    }
    const next = advanceRubyParameterDefault(text, cursor, closers);
    if (next === undefined) return [];
    cursor = next + 1;
  }
  return closing === undefined && closers.length === 0 ? [...entries, text.slice(start)] : [];
}

function rubyParameterNames(argumentsText, closing) {
  if (!argumentsText?.trim()) return [];
  const names = [];
  for (const entry of rubyParameterEntries(argumentsText, closing)) {
    const parameter = entry.trim();
    if (RUBY_PARAMETER_ANONYMOUS.has(parameter)) continue;
    const binding = RUBY_PARAMETER_BINDING.exec(parameter);
    if (!binding || !RUBY_PARAMETER_TRAILER.test(parameter.slice(binding[0].length))) return [];
    const name = binding[1];
    if (!RUBY_LOCAL_NAME.test(name)) return [];
    names.push(name);
  }
  return names;
}

function rubyMethodParameters(content, index) {
  const method = matchAt(RUBY_METHOD_NAME, content, index);
  if (!method) return [];
  const end = index + method[0].length;
  const start = end + matchAt(RUBY_HEADER_SPACE, content, end)[0].length;
  if (content[start] === '(') return rubyParameterNames(matchAt(RUBY_PARAMETER_LINE, content, start + 1)?.[0], ')');
  if (start === end) return [];
  return rubyParameterNames(matchAt(RUBY_BARE_PARAMETERS, content, start)?.[1]);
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
  const localAdditions = isolated ? undefined : state.scopes.at(-1)?.localAdditions;
  const delimiterFloor = state.scopes.at(-1)?.delimiterFloor;
  state.scopes.push({ closing, additions, outer, loopAt, localAdditions, delimiterFloor });
}

function enterRubyBlockScope(state, closing, names) {
  enterRubyScope(state, closing, names);
  const scope = state.scopes.at(-1);
  scope.localAdditions = scope.additions;
  scope.delimiterFloor = state.delimiters.length;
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

function enterRubyDoScope(content, index, end, state) {
  const loop = state.scopes.at(-1);
  if (loop?.loopAt !== undefined) {
    const loopAt = loop.loopAt;
    loop.loopAt = undefined;
    // A same-line do can belong to for, while, or until rather than a block.
    if (!/[\r\n;]/u.test(content.slice(loopAt, index))) return;
  }
  enterRubyBlockScope(state, 'end', rubyParameterNames(matchAt(RUBY_BLOCK_SCOPE, content, end)?.[1]));
}

function advanceRubyForTarget(match, targets) {
  const [, operator, name] = match;
  if (operator === '(' && targets.needsTarget) targets.depth += 1;
  else if (operator === ')' && !targets.needsTarget && targets.depth > 0) targets.depth -= 1;
  else if (operator === ',' && !targets.needsTarget) targets.needsTarget = true;
  else if (operator === '*' && targets.needsTarget) return true;
  else if (name && targets.needsTarget) {
    if (RUBY_LOCAL_NAME.test(name)) targets.names.push(name);
    targets.needsTarget = false;
  } else return false;
  return true;
}

function rubyForTargets(content, start) {
  let cursor = start;
  const targets = { depth: 0, needsTarget: true, names: [] };
  while (cursor < content.length) {
    if (!targets.needsTarget && targets.depth === 0 && matchAt(RUBY_FOR_SEPARATOR, content, cursor)) {
      return { names: targets.names, end: RUBY_FOR_SEPARATOR.lastIndex };
    }
    const match = matchAt(RUBY_FOR_TARGET, content, cursor);
    if (!match || !advanceRubyForTarget(match, targets)) return undefined;
    cursor += match[0].length;
  }
  return undefined;
}

function addRubyEnclosingLocal(state, name) {
  if (state.locals.has(name)) return;
  state.locals.add(name);
  state.scopes.at(-1)?.localAdditions?.push(name);
}

function enterRubyForScope(content, start, state) {
  const targets = rubyForTargets(content, start);
  // A for loop uses its enclosing local scope, including after its end.
  for (const name of targets?.names ?? []) addRubyEnclosingLocal(state, name);
  enterRubyScope(state, 'end', [], false, targets?.end ?? start);
}

function rubyRescueTarget(content, start) {
  let cursor = start;
  // A rescue clause can omit the exception classes or list ordinary constant names.
  while (matchAt(RUBY_RESCUE_CLASS, content, cursor)) {
    cursor = RUBY_RESCUE_CLASS.lastIndex;
    if (!matchAt(RUBY_RESCUE_CONTINUATION, content, cursor)) break;
    cursor = RUBY_RESCUE_CONTINUATION.lastIndex;
  }
  const target = matchAt(RUBY_RESCUE_TARGET, content, cursor);
  if (!target || !RUBY_LOCAL_NAME.test(target[1])) return undefined;
  if (!matchAt(RUBY_RESCUE_BODY, content, RUBY_RESCUE_TARGET.lastIndex)) return undefined;
  return { name: target[1], arrow: cursor + matchAt(RUBY_HEADER_SPACE, content, cursor)[0].length };
}

function recordRubyRescueTarget(content, end, state, qualifier) {
  // A postfix rescue expression has no exception binding.
  if (!'\r\n;'.includes(qualifier ?? '\n')) return;
  const target = rubyRescueTarget(content, end);
  if (target !== undefined) {
    state.rescueArrow = target.arrow;
    addRubyEnclosingLocal(state, target.name);
  }
}

function advanceRubyScopeWord(content, index, end, word, state, qualifier) {
  if (content[end] === ':' || content[end] === '?' || content[end] === '!') return;
  if (word === 'def' || word === 'class' || word === 'module') {
    const parameters = word === 'def' ? rubyMethodParameters(content, end) : [];
    enterRubyScope(state, 'end', parameters, true);
  } else if (word === 'end') {
    leaveRubyScope(state, 'end');
  } else if (word === 'do') {
    enterRubyDoScope(content, index, end, state);
  } else if (word === 'for') {
    enterRubyForScope(content, end, state);
  } else if (word === 'rescue') {
    recordRubyRescueTarget(content, end, state, qualifier);
  } else if (RUBY_NESTED_SCOPES.has(word) ||
      (RUBY_CONDITIONAL_SCOPES.has(word) && '\r\n=([{;,'.includes(qualifier ?? '\n'))) {
    const loopAt = word === 'until' || word === 'while' ? end : undefined;
    enterRubyScope(state, 'end', [], false, loopAt);
  }
}

function rubyParallelBindings(content, end, first, state) {
  let cursor = end + matchAt(RUBY_HEADER_SPACE, content, end)[0].length;
  if (content[cursor] !== ',') return undefined;
  const names = [first];
  do {
    state.parallelScanned = cursor + 1;
    const binding = matchAt(RUBY_PARALLEL_BINDING, content, cursor + 1);
    if (!binding) return undefined;
    names.push(binding[1]);
    const next = cursor + 1 + binding[0].length;
    cursor = next + matchAt(RUBY_HEADER_SPACE, content, next)[0].length;
  } while (content[cursor] === ',');
  return matchAt(RUBY_PARALLEL_ASSIGNMENT, content, cursor) ? { names, end: cursor + 1 } : undefined;
}

function startsRubyParallelAssignment(index, qualifier, word, state) {
  // A comma inside an argument or array list separates expressions.
  return state.listDepth === 0 && '\r\n;'.includes(qualifier ?? '\n') &&
    index >= (state.parallelScanned ?? 0) && RUBY_PARAMETER_NAME.test(word);
}

function recordRubyLocal(content, index, state) {
  const word = matchAt(SOURCE_IDENTIFIER, content, index)?.[0];
  if (!word) return undefined;
  const end = index + word.length;
  const qualifier = content[previousRubyNonSpace(content, index)];
  if (startsRubyParallelAssignment(index, qualifier, word, state)) {
    const bindings = rubyParallelBindings(content, end, word, state);
    if (bindings) {
      for (const name of bindings.names) state.locals.add(name);
      return bindings.end;
    }
  }
  if ('@.:$'.includes(qualifier ?? '\n') || word.startsWith('$')) return end;
  if (matchAt(RUBY_LOCAL_ASSIGNMENT, content, end)) {
    state.locals.add(word);
    return end;
  }
  // A condition or same-line branch can begin a command with hash arguments.
  if (RUBY_COMMAND_CONTEXT_KEYWORDS.has(word) && !'!?:'.includes(content[end] ?? '\n')) {
    state.statementStart = end + matchAt(RUBY_COMMAND_SPACE, content, end)[0].length;
  }
  advanceRubyScopeWord(content, index, end, word, state, qualifier);
  return end;
}

function rubyStartsGroupedExpression(content, index) {
  const prior = previousRubyNonSpace(content, index);
  if (prior < 0 || '\r\n=([{,;!~&|+-*/%^<>?:'.includes(content[prior])) return true;
  return RUBY_EXPRESSION_PREFIXES.has(rubyWordBefore(content, index).word);
}

function advanceRubyDelimiter(content, index, ruby) {
  const char = content[index];
  const close = RUBY_PATTERN_DELIMITERS.get(char);
  if (!close) {
    if (ruby.delimiters.at(-1)?.close === char) ruby.delimiters.pop();
    return;
  }
  const grouped = rubyStartsGroupedExpression(content, index);
  const before = previousRubyNonSpace(content, index);
  const lambda = char === '{' && content.slice(before - 1, before + 1) === '->';
  const associations = char === '[' || (char === '{' ? grouped && !lambda : !grouped);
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
  if (ruby.rescueArrow === index) return false;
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

function closeRubyDelimitedLiteral(content, index, frame, frames) {
  const end = index + 1;
  frame.depth -= 1;
  if (frame.depth > 0) return end;
  frames.pop();
  const { ruby } = frames[0];
  // Ruby requires escaping the literal delimiter inside a regexp class
  // as well. Regexp option letters are part of the completed literal.
  ruby.literalEnd = frame.regexp ? end + matchAt(RUBY_REGEXP_OPTIONS, content, end)[0].length : end;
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

function advanceRubyHeredocBody(content, index, frame, frames) {
  const heredoc = frame.heredocs[frame.activeHeredoc];
  if (content[index - 1] === '\n') {
    const end = frame.continued ? undefined : rubyHeredocEnd(content, index, heredoc);
    frame.continued = false;
    if (end !== undefined) {
      frame.activeHeredoc += 1;
      if (frame.activeHeredoc === frame.heredocs.length) frames.pop();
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

function advanceRubyHeredoc(content, index, frame, frames) {
  const ruby = frames[0]?.ruby;
  if (content[index] === '\n' && ruby?.pendingHeredocs.length) {
    frames.push({ heredocs: ruby.pendingHeredocs, activeHeredoc: 0 });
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
  if (content.startsWith('//', index)) return '//';
  return content.startsWith('/*', index) ? '/*' : undefined;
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

function opensJavaScriptCallable(frame, parent) {
  if (frame.tokenEnd === undefined) return false;
  if (frame.arrowAt === frame.tokenEnd) return true;
  if (frame.previousParen !== frame.tokenEnd) return false;
  if (frame.functionBody !== undefined) return true;
  return !frame.statementAllowed && (parent?.classBody || parent?.code === false);
}

function javaScriptBlockBindings(index, frame, arrow) {
  const parent = frame.braces.at(-1);
  const enclosing = parent ?? frame;
  const callable = opensJavaScriptCallable(frame, parent);
  const functionBody = callable ? frame.functionBody ?? arrow : undefined;
  const outer = !callable || functionBody ? enclosing : undefined;
  const words = new Set(outer?.words);
  if (functionBody) {
    // Capture visible outer var bindings without sharing the new function's var scope.
    for (const word of enclosing.varWords) words.add(word);
  }
  if (frame.parameterBody?.body === index) {
    for (const word of frame.parameterBody.words) words.add(word);
  }
  return {
    words,
    varWords: callable ? new Set() : enclosing.varWords,
    contextualKeywords: callable ? functionBody?.contextualKeywords : enclosing.contextualKeywords,
  };
}

function advanceJavaScriptBrace(char, index, frame, frames) {
  if (char === '{') {
    const enclosing = frame.braces.at(-1) ?? frame;
    const arrow = frame.arrowAt !== undefined && frame.arrowAt === frame.tokenEnd ? enclosing.expressionArrows?.pop() : undefined;
    const declaration = takeJavaScriptBodyHeader(frame);
    const exportList = frame.exportListStart === index;
    const statement = declaration?.statement ?? frame.functionBody?.statement ??
      (frame.statementAllowed || frame.control === 'catch' || frame.moduleAttributes === index || exportList);
    const code = statement || frame.functionBody !== undefined || frame.previousParen === frame.tokenEnd || frame.arrowAt === frame.tokenEnd;
    const bindings = javaScriptBlockBindings(index, frame, arrow);
    const classBody = declaration !== undefined && declaration.typeDepth === undefined;
    frame.braces.push({ statement, code, classBody, exportList, switchBody: frame.switchBody, ...bindings });
    frame.control = undefined;
    frame.moduleAttributes = undefined;
    frame.exportListStart = undefined;
    frame.switchBody = false;
    frame.functionBody = undefined;
    frame.parameterBody = undefined;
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

function activeForBinding(frame) {
  const header = frame.parentheses.at(-1);
  if (header?.binding && header.braces === frame.braces.length && header.square === frame.squareDepth) return header;
  return undefined;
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
  if (!anonymousClass && !matchAt(SOURCE_IDENTIFIER, content, next)) return;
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
    const contextualKeywords = {
      await: async,
      yield: content[afterJavaScriptTrivia(content, index + identifier.length)] === '*',
    };
    frame.functionDeclaration = { statement: declarationFollowsValue(frame), contextualKeywords };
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

function typeScriptTypeGroupTokenEnd(content, index, probe) {
  if (content.startsWith('=>', index) || content.startsWith('-?', index) ||
      content.startsWith('+?', index)) return index + 2;
  if (TYPESCRIPT_TYPE_GROUP_PUNCTUATION.test(content[index] ?? '')) return index + 1;
  const name = matchAt(SOURCE_IDENTIFIER, content, index);
  return name ? index + name[0].length : typeScriptTypeLiteralEnd(content, index, probe);
}

function typeScriptTypeGroupEnd(content, index, probe) {
  const closers = [TYPESCRIPT_TYPE_GROUP_CLOSE.get(content[index])];
  let cursor = index + 1;
  while (cursor < content.length) {
    cursor = afterJavaScriptTrivia(content, cursor);
    probe.scanned = cursor;
    const char = content[cursor];
    if (char === closers.at(-1)) {
      closers.pop();
      if (closers.length === 0) return cursor + 1;
    } else if (TYPESCRIPT_TYPE_GROUP_CLOSE.has(char)) {
      closers.push(TYPESCRIPT_TYPE_GROUP_CLOSE.get(char));
    } else {
      const end = typeScriptTypeGroupTokenEnd(content, cursor, probe);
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

function typeScriptInstantiation(content, index) {
  let cursor = index + 1;
  let depth = 1;
  let needsName = true;
  const probe = { scanned: cursor };
  while (cursor < content.length) {
    cursor = afterJavaScriptTrivia(content, cursor);
    const termEnd = typeScriptInstantiationTermEnd(content, cursor, needsName, probe);
    if (termEnd === undefined) break;
    if (termEnd > cursor) {
      cursor = termEnd;
      needsName = false;
      continue;
    }
    const char = content[cursor];
    if (!TYPESCRIPT_INSTANTIATION_PUNCTUATION.test(char ?? '')) break;
    if (char === '<') depth += 1;
    if (char === '>') depth -= 1;
    if (depth === 0) return { scanned: cursor, closing: cursor };
    cursor += 1;
    needsName = char !== '>';
  }
  return { scanned: Math.max(cursor, probe.scanned) };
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
  const label = matchAt(SOURCE_IDENTIFIER, content, next)?.[0];
  if (!label) return undefined;
  end = next + label.length;
  next = afterJavaScriptTrivia(content, end);
  return JAVASCRIPT_LINE_BREAK.test(content.slice(end, next)) ? next : undefined;
}

function statementAfterBareDeclaration(content, end) {
  let cursor = end;
  while (cursor < content.length) {
    const start = afterJavaScriptTrivia(content, cursor);
    const binding = matchAt(SOURCE_IDENTIFIER, content, start)?.[0];
    if (!binding) return undefined;
    const bindingEnd = start + binding.length;
    const next = afterJavaScriptTrivia(content, bindingEnd);
    if (content[next] !== ',') {
      return content[next] === '/' && JAVASCRIPT_LINE_BREAK.test(content.slice(bindingEnd, next)) ? next : undefined;
    }
    cursor = next + 1;
  }
  return undefined;
}

function recordJavaScriptStatementBoundary(content, end, identifier, frame) {
  if (frame.propertyName) return;
  if (JAVASCRIPT_LINE_STATEMENTS.has(identifier)) {
    frame.nextStatement = statementAfterLineBreak(content, end, identifier);
  } else if ((identifier === 'let' || identifier === 'var') && !activeForBinding(frame)) {
    const next = statementAfterBareDeclaration(content, end);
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

function ordinaryJavaScriptContextualName(identifier, frame) {
  if (identifier !== 'await' && identifier !== 'yield') return false;
  const body = frame.braces.at(-1) ?? frame;
  const arrow = body.expressionArrows?.at(-1);
  const keywords = arrow?.contextualKeywords ?? body.contextualKeywords;
  if (keywords?.[identifier]) return false;
  const inScriptBody = body === frame && frame.expressionDepth === 0;
  const declaration = frame.declaringName;
  // Declaring either name in the outer body rules out the module grammar.
  if (declaration) {
    if (inScriptBody) frame.scriptGoal = true;
    const words = declaration === 'var' ? body.varWords : body.words;
    words.add(identifier);
  }
  return (body === frame && frame.scriptGoal) || body.words.has(identifier) || body.varWords.has(identifier);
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

function advanceJavaScriptPunctuation(content, index, char, frame) {
  const binding = activeForBinding(frame);
  if (binding && (char === ';' || char === '=')) binding.binding = false;
  if (char === '[') frame.squareDepth += 1;
  if (char === ']') frame.squareDepth -= 1;
  if (char === '(') {
    frame.parentheses.push({
      functionDeclaration: frame.functionDeclaration, control: frame.control, binding: frame.control === 'for',
      braces: frame.braces.length, square: frame.squareDepth,
      asyncArrow: followsJavaScriptAsync(content, index, frame),
    });
    frame.functionDeclaration = undefined;
  }
}

function openJavaScriptArrow(index, frame, body) {
  body.expressionArrows ??= [];
  body.expressionArrows.push({
    parentheses: frame.parentheses.length,
    squareDepth: frame.squareDepth,
    contextualKeywords: { await: frame.asyncArrowParametersEnd !== undefined && frame.asyncArrowParametersEnd === frame.tokenEnd },
  });
  frame.arrowAt = index + 2;
}

function advanceJavaScriptOperator(content, index, frame, frames) {
  const char = content[index];
  const body = frame.braces.at(-1) ?? frame;
  if (char === '=' && content[index + 1] === '>') openJavaScriptArrow(index, frame, body);
  if (';,)]'.includes(char)) endJavaScriptArrowExpressions(frame, body);
  if (content.startsWith('...', index)) {
    frame.regexAllowed = true;
    frame.propertyName = false;
    return index + 3;
  }
  frame.propertyName = char === '.' || char === '#';
  if (char === '{' || char === '}') {
    advanceJavaScriptBrace(char, index, frame, frames);
    return index + 1;
  }
  if (char === ')') {
    const header = frame.parentheses.pop();
    frame.previousParen = index + 1;
    frame.asyncArrowParametersEnd = header?.asyncArrow ? index + 1 : undefined;
    frame.switchBody = header?.control === 'switch';
    frame.functionBody = header?.functionDeclaration;
    frame.statementAllowed = header?.control !== undefined;
    frame.regexAllowed = frame.statementAllowed;
    frame.control = undefined;
    return index + 1;
  }
  if (char === '(') frame.parameterBody = contextualNamesBeforeBlock(content, index);
  advanceJavaScriptPunctuation(content, index, char, frame);
  frame.control = undefined;
  frame.statementAllowed = char === ';';
  if ((char === '+' || char === '-') && content[index + 1] === char) return index + 2;
  frame.regexAllowed = '=([{;,!~?:&|^%*+-<>/'.includes(char);
  return index + 1;
}

function advanceJavaScriptToken(content, index, extension, frame, frames) {
  const char = content[index];
  const identifier = matchAt(SOURCE_IDENTIFIER, content, index)?.[0];
  if (identifier !== undefined) {
    endJavaScriptArrowsBeforeStatement(content, index, identifier, frame);
    if (identifier === 'import' || identifier === 'export' || identifier === 'from') {
      recordJavaScriptModuleDeclaration(content, index + identifier.length, identifier, frame);
    }
    recordJavaScriptStatementBoundary(content, index + identifier.length, identifier, frame);
    recordStatementColon(content, index, identifier, frame);
    if (identifier === 'type') recordTypeScriptAlias(content, index + identifier.length, extension, frame);
    recordJavaScriptBodyHeader(content, index + identifier.length, identifier, extension, frame);
    recordJavaScriptHeader(content, index, identifier, frame, extension);
    advanceJavaScriptIdentifier(identifier, frame);
    return index + identifier.length;
  }
  frame.declarationPrefix = false;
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
  return advanceJavaScriptOperator(content, index, frame, frames);
}

function javaScriptEmbeddedExpression(parent) {
  const enclosing = parent.braces.at(-1) ?? parent;
  const frame = javaScriptCodeFrame(1, enclosing === parent && parent.scriptGoal);
  // Embedded expressions have independent token state and inherit the surrounding lexical context.
  for (const word of enclosing.words) frame.words.add(word);
  for (const word of enclosing.varWords) frame.words.add(word);
  frame.contextualKeywords = enclosing.expressionArrows?.at(-1)?.contextualKeywords ?? enclosing.contextualKeywords;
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

function sourceLiteralEnd(content, index, extension, jsFrame) {
  const char = content[index];
  const rawEnd = rawLiteralEnd(content, index, extension);
  if (rawEnd !== undefined) return rawEnd;
  if (CPP_EXTENSIONS.has(extension) && /[.0-9]/.test(char) && sourceTokenBoundary(content, index)) {
    const number = matchAt(CPP_PP_NUMBER, content, index);
    if (number) return index + number[0].length;
  }
  if (jsFrame?.regexAllowed && char === '/') return regexLiteralEnd(content, index);
  if (char !== '"' && char !== "'") return undefined;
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

function advanceRubyLiteral(content, index, frames, ruby) {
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
    frames.push({ delimiter: '/', end: '/', depth: 1, interpolates: true, regexp: true });
    return index + 1;
  }
  const literal = rubyPercentFrame(content, index, ruby);
  if (literal !== undefined) {
    frames.push(literal);
    return index + literal.width;
  }
  if (content.startsWith('<<', index)) return enqueueRubyHeredoc(content, index, ruby);
  return undefined;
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

function advanceRubyBrace(content, index, frame, frames, ruby) {
  if (content[index] === '{') {
    if (frame?.expressionDepth !== undefined) frame.expressionDepth += 1;
    if (ruby.delimiters.at(-1)?.associations) enterRubyScope(ruby, '}', []);
    else enterRubyBlockScope(ruby, '}', rubyParameterNames(matchAt(RUBY_BLOCK_SCOPE, content, index + 1)?.[1]));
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
  const char = content[index];
  const next = advanceRubyPatternOrLiteral(content, index, code, frames, ruby);
  if (next !== undefined) return next;
  recordRubyStatementStart(content, index, ruby);
  if (char !== '}' || frame?.expressionDepth !== 1) advanceRubyDelimiter(content, index, ruby);
  if (char === '(' || char === '[') ruby.listDepth += 1;
  if (char === ')' || char === ']') ruby.listDepth = Math.max(0, ruby.listDepth - 1);
  if (char === '{' || char === '}') advanceRubyBrace(content, index, frame, frames, ruby);
  return recordRubyLocal(content, index, ruby);
}

function deliverLexicalComment(content, extension, position, frame, prefix, onComment) {
  const { index, line, startOfLine } = position;
  let end;
  if (prefix === '/*') {
    end = blockCommentEnd(content, index, extension === 'rs');
  } else if (prefix === '//' && CPP_EXTENSIONS.has(extension)) {
    end = cppLineCommentEnd(content, index);
  } else if (prefix === '<!--' || prefix === '-->') {
    end = index + matchAt(JAVASCRIPT_LINE_TEXT, content, index)[0].length;
  } else {
    const newline = content.indexOf('\n', index);
    end = newline < 0 ? content.length : newline;
  }
  onComment({ index, end, line, column: index - startOfLine, prefix, inExpression: (frame?.expressionDepth ?? 0) > 0 });
  return end;
}

function nextJavaScriptPosition(content, index, extension, frame, frames) {
  const char = content[index];
  if (/\s/u.test(char)) return index + 1;
  advanceTypeScriptAlias(content, index, frame);
  if (char === '`') {
    frames.push('template');
    frame.regexAllowed = false;
    frame.statementAllowed = false;
    return index + 1;
  }
  const literalEnd = sourceLiteralEnd(content, index, extension, frame);
  if (literalEnd !== undefined) {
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

function nextLexicalSourcePosition(content, extension, js, position, frames, onComment) {
  const { index } = position;
  const frame = frames.at(-1);
  if (frame === 'template') return advanceJavaScriptTemplate(content, index, frames);
  if (frame?.nextStatement === index) {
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
  if (rubyNext !== undefined) return rubyNext;
  return sourceLiteralEnd(content, index, extension, frame) ?? index + 1;
}

// One pass over the source preserves real comment boundaries across hunks.
// The callback receives only comments, with offsets in the original text.
function scanLexicalSourceComments(content, file, onComment) {
  const extension = fileExtension(file);
  const js = JAVASCRIPT_EXTENSIONS.has(extension);
  const frames = js ? [javaScriptCodeFrame(0, extension === 'cjs')] : [];
  const position = { index: 0, line: 1, startOfLine: 0 };
  if (js && content.startsWith('#!')) {
    const lineBreak = content.search(JAVASCRIPT_LINE_BREAK);
    advanceSourcePosition(content, position, lineBreak === -1 ? content.length : lineBreak);
  }
  while (position.index < content.length) {
    const end = nextLexicalSourcePosition(content, extension, js, position, frames, onComment);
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
  return markerIndexesInFile(splitPhysicalLines(content).map(stripTrailingCR), file).size !== 0;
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

function splitPhysicalLines(source) {
  return (source.endsWith('\n') ? source.slice(0, -1) : source).split('\n');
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
  for (const rawLine of splitPhysicalLines(patch)) {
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
  const headLines = splitPhysicalLines(headContent).map(stripTrailingCR);

  scanPatchLines(records, { file, patch, context, headSHA, headLines });
}

// The queue audits the complete immutable tree, including unchanged files.
// Return locations without allowing tracking metadata to waive a marker.
function escapedHereDocumentNewline(line) {
  let backslashes = 0;
  while (line[line.length - 1 - backslashes] === '\\') backslashes += 1;
  return backslashes % 2 !== 0;
}

function hereDocumentClosingLines(lines, start, limit, { delimiter, quoted, stripTabs }) {
  let first = start;
  let continued = '';
  let continuedBody = false;
  for (let index = start; index < limit; index += 1) {
    const line = lines[index];
    if (!quoted && escapedHereDocumentNewline(line)) {
      continued += line.slice(0, -1);
      continue;
    }
    const logical = continued + line;
    if ((stripTabs ? logical.replace(/^\t+/, '') : logical) === delimiter) {
      return { first, last: index, continuedBody };
    }
    continuedBody ||= first !== index;
    first = index + 1;
    continued = '';
  }
  return undefined;
}

function shellHereDocumentBounds(lines, start, limit, documents) {
  const bounds = [];
  for (const document of documents) {
    const close = hereDocumentClosingLines(lines, start, limit, document);
    if (!close) return undefined;
    bounds.push({ ...document, firstBody: start, close });
    start = close.last + 1;
  }
  return bounds;
}

function directCatHereDocuments(line, documents, commentIndex) {
  const command = commentIndex < 0 ? line : line.slice(0, commentIndex);
  if (documents.some((document) => !document.topLevel || document.end > command.length) ||
      !/^\s*cat[ \t]+$/.test(command.slice(0, documents[0].start))) return false;
  return documents.every((document, index) =>
    /^[ \t]*$/.test(command.slice(document.end, documents[index + 1]?.start)));
}

function joinHereDocumentBody(lines, first, limit) {
  const rows = [];
  let parts = [];
  let text = '';
  for (let index = first; index < limit; index += 1) {
    const line = lines[index];
    const continued = escapedHereDocumentNewline(line);
    parts.push({ index, offset: text.length });
    text += continued ? line.slice(0, -1) : line;
    if (continued) continue;
    rows.push({ text, parts });
    parts = [];
    text = '';
  }
  return rows;
}

function scanJoinedHereDocument(lines, firstBody, limit, layout, depth, bodyKind) {
  const rows = joinHereDocumentBody(lines, firstBody, limit);
  const nested = { payload: new Map(), comments: new Map(), incomplete: false };
  rows.forEach((_, index) => nested.payload.set(index, bodyKind));
  scanHereDocumentRange(rows.map(({ text }) => text), 0, rows.length, nested, depth);
  layout.incomplete ||= nested.incomplete;
  for (const [index, { parts }] of rows.entries()) {
    const kind = nested.payload.get(index);
    for (const part of parts) layout.payload.set(part.index, kind);
    const comment = nested.comments.get(index);
    if (comment === undefined) continue;
    const origin = parts.findLast(({ offset }) => offset <= comment);
    const column = comment - origin.offset;
    layout.comments.set(origin.index, column);
    layout.observe?.(origin.index, lines[origin.index], { commentIndex: column }, kind);
  }
}

function scanHereDocumentRange(lines, start, limit, layout, depth) {
  const state = scanShellSourceRange(lines, start, limit, { quote: 'heredoc' }, layout, depth + 1);
  if (state.quote !== 'heredoc' || (state.frames?.length ?? 0) > 0) layout.incomplete = true;
}

function scanHereDocumentBody(lines, document, layout, trustedData, depth) {
  const { firstBody, close, quoted } = document;
  const directData = trustedData && (quoted ||
    !lines.slice(firstBody, close.first).some((line) => line.includes('`')));
  const bodyKind = directData ? 'trusted' : 'ambiguous';
  for (let index = firstBody; index <= close.last; index += 1) {
    layout.payload.set(index, index < close.first ? bodyKind : 'delimiter');
  }
  if (quoted) return;
  if (close.continuedBody) {
    scanJoinedHereDocument(lines, firstBody, close.first, layout, depth, bodyKind);
  } else {
    scanHereDocumentRange(lines, firstBody, close.first, layout, depth);
  }
}

function scanShellSourceRange(lines, start, limit, initialState, layout, depth = 0) {
  let state = initialState;
  let cursor = start;
  while (cursor < limit) {
    const index = cursor;
    cursor += 1;
    const line = lines[index];
    const scan = scanShellLine(line, state);
    state = scan.state;
    const kind = layout.payload.get(index);
    if (kind && scan.commentIndex >= 0) layout.comments.set(index, scan.commentIndex);
    layout.observe?.(index, line, scan, kind);
    if (layout.incomplete || scan.hereDocuments.length === 0) continue;
    const bounds = shellHereDocumentBounds(lines, index + 1, limit, scan.hereDocuments);
    if (!bounds || depth >= 32) {
      layout.incomplete = true;
      continue;
    }
    const trustedData = depth === 0 && !scan.continuedHereDocument && directCatHereDocuments(line, bounds, scan.commentIndex);
    for (const document of bounds) {
      scanHereDocumentBody(lines, document, layout, trustedData, depth);
    }
    cursor = bounds.at(-1).close.last + 1;
  }
  if (state.pendingHereDocuments?.length) layout.incomplete = true;
  return state;
}

function scanShellHereDocuments(lines, observe) {
  const layout = { payload: new Map(), comments: new Map(), incomplete: false, observe };
  scanShellSourceRange(lines, 0, lines.length, {}, layout);
  return layout;
}

function markerIndexesInFile(lines, file) {
  const lexical = lexicalMarkerIndexes(lines, file);
  if (lexical !== undefined) return lexical;
  const shell = typeof file === 'string' && SHELL_EXTENSIONS.has(fileExtension(file));
  let quoteState;
  const indexes = new Map();
  function addMarker(index, line, scan, kind) {
    if (kind) {
      const comment = scan.commentIndex;
      if (comment === -1) return;
      const marker = commentPrefixIndexForMarker(line.slice(comment), file);
      if (marker !== -1) indexes.set(index + 1, comment + marker);
      return;
    }
    const marker = commentPrefixIndexForMarker(line, file, quoteState, scan);
    if (marker !== -1) indexes.set(index + 1, marker);
    quoteState = carryQuoteState(line, file, quoteState, scan);
  }
  if (!shell) {
    lines.forEach((line, index) => addMarker(index, line));
  } else if (scanShellHereDocuments(lines, addMarker).incomplete) {
    // Incomplete syntax cannot establish a data exemption, even when an
    // earlier delimiter happened to match before the incomplete construct.
    indexes.clear();
    quoteState = undefined;
    scanShellSourceRange(lines, 0, lines.length, {}, {
      payload: new Map(), comments: new Map(), incomplete: true, observe: addMarker,
    });
  }
  return indexes;
}

function scanFullFileMarkers(content, file) {
  return [...markerIndexesInFile(splitPhysicalLines(content).map(stripTrailingCR), file).keys()];
}

function localAddedLines(diff) {
  const additions = new Map();
  let file;
  let line = 0;
  let remaining = 0;
  for (const raw of splitPhysicalLines(diff)) {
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
  // The bundle adds a separator newline after each source file.
  if (lines.at(-1) === '') lines.pop();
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
  for (const rawLine of splitPhysicalLines(patch)) {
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

async function collectSuppressionRecords({ github, files, context, pull }) {
  // Each scan consumes the preceding record set so the publication limit
  // stops later content reads, and record order follows GitHub's file order.
  const records = await files.reduce((previous, file) => previous.then(async (collected) => {
    if (!TRACKED_FILE_STATUSES.has(file.status) || !isSourceFile(file.filename)) {
      return collected;
    }
    if (
      file.status === 'renamed' &&
      (file.patch === undefined || file.patch === null) &&
      file.additions === 0 &&
      file.deletions === 0
    ) {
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
  const refreshedPull = await fetchCurrentPull({ github, context, pull: eventPull });
  assertMutablePull(refreshedPull);
  assertCurrentPullMatchesEvent({ eventPull, currentPull: refreshedPull });
  if (refreshedPull.changed_files !== count) {
    throw new RangeError('Pull request changed file count drifted while recomputing inline suppression records; refusing to publish tracking mutations.');
  }
  const records = await collectSuppressionRecords({ github, files, context, pull });
  return { records, pull };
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
  scanShellHereDocuments,
  splitPhysicalLines,
  scanLexicalSourceComments,
  scanPatch,
  trackingBody,
  usesLexicalCommentScan,
  validateFile,
};
