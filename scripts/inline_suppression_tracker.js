'use strict';

const crypto = require('node:crypto');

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
// This Go-only scan is deliberately independent from the generic quote
// heuristic. Only raw strings and block comments carry across lines; quoted
// strings and rune literals end with the physical line. It reports the first
// colon-adjacent marker proven to be in Go code and whether a real colon-
// adjacent line comment began, which is the sole Go-specific input to legacy
// quote carry handling.
function skipGoQuotedRegion(content, cursor) {
  const quote = content[cursor];
  for (let index = cursor + 1; index < content.length; index += 1) {
    if (content[index] === '\\') {
      index += 1;
    } else if (content[index] === quote) {
      return index;
    }
  }
  return content.length;
}

function goCommentPrefixAt(content, index) {
  const next = content[index + 1];
  return content[index] === '/' && (next === '/' || next === '*') ? `/${next}` : undefined;
}

function advanceGoMultilineState(content, cursor, state) {
  if (state === 'block') {
    return content[cursor] === '*' && content[cursor + 1] === '/'
      ? { state: undefined, cursor: cursor + 1 }
      : { state, cursor };
  }
  if (state === 'raw') {
    return { state: content[cursor] === '`' ? undefined : state, cursor };
  }
  return undefined;
}

function isGoColonAdjacent(content, cursor) {
  return cursor > 0 && content[cursor - 1] === ':';
}

function goColonMarkerIndex(content, cursor, prefix, currentMarkerIndex) {
  if (currentMarkerIndex !== -1 || !isGoColonAdjacent(content, cursor)) {
    return currentMarkerIndex;
  }
  return hasMarkerAfterCommentPrefix(content, markerStartAfterPrefix(content, cursor, prefix))
    ? cursor
    : currentMarkerIndex;
}

function scanGoLine(content, file, initialState) {
  if (typeof file !== 'string' || fileExtension(file) !== 'go') {
    return { state: undefined, markerIndex: -1, hasColonLineComment: false };
  }

  let state = initialState;
  let markerIndex = -1;
  let hasColonLineComment = false;
  let cursor = 0;
  while (cursor < content.length) {
    const char = content[cursor];
    const carriedState = advanceGoMultilineState(content, cursor, state);
    if (carriedState !== undefined) {
      state = carriedState.state;
      cursor = carriedState.cursor + 1;
      continue;
    }
    const prefix = goCommentPrefixAt(content, cursor);
    if (prefix !== undefined) {
      markerIndex = goColonMarkerIndex(content, cursor, prefix, markerIndex);
      if (prefix === '//') {
        hasColonLineComment ||= isGoColonAdjacent(content, cursor);
        break;
      }
      state = 'block';
      cursor += 2;
      continue;
    }
    if (char === '`') {
      state = 'raw';
      cursor += 1;
      continue;
    }
    if (char === '"' || char === "'") {
      cursor = skipGoQuotedRegion(content, cursor) + 1;
      continue;
    }
    cursor += 1;
  }
  return { state, markerIndex, hasColonLineComment };
}

function shellCharacterIsEscaped(content, index) {
  let backslashes = 0;
  for (let cursor = index - 1; content[cursor] === '\\'; cursor -= 1) backslashes += 1;
  return backslashes % 2 !== 0;
}

function hasUnescapedShellOperatorBefore(content, index, expansionClosers = new Set()) {
  const prior = content[index - 1];
  if (!';|&()'.includes(prior)) {
    return false;
  }
  return !shellCharacterIsEscaped(content, index - 1) && !(prior === ')' && expansionClosers.has(index - 1));
}

function isUnescapedShellOperatorBoundary(content, index, shellScan) {
  return hasUnescapedShellOperatorBefore(content, index, shellScan?.expansionClosers);
}

// A closing command/arithmetic substitution delimiter is part of the word it
// expands, unlike a grouping or case-clause `)`. Keep this deliberately small
// shell lexer separate from the generic quote heuristic. It tracks word
// boundaries and lexical state across physical lines so a hunk can use the
// complete file.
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
  return frame?.kind === 'command' || frame?.kind === 'subshell' || frame?.kind === 'root' ? frame : undefined;
}

function shellAtRoot(frames = []) {
  return frames.length === 0 || (frames.length === 1 && frames[0].kind === 'root');
}

function makeShellWordIneligible(state) {
  const frame = shellCurrentCommandFrame(state);
  if (frame) frame.wordEligible = false;
}

const SHELL_COMPOUND_LIST_PREFIXES = new Set(['if', 'then', 'elif', 'else', 'while', 'until', 'do', 'time', '!', '{']);

function shellInCasePattern(frame) {
  return frame.caseMode === 'pattern' || frame.caseMode === 'pattern-data';
}

function shellWordClosesCase(frame) {
  return frame.word === 'esac' && frame.wordEligible &&
    (frame.caseMode === 'pattern' || (frame.caseMode === 'body' && frame.commandStart));
}

function shellWordStartsCommand(frame) {
  return frame.commandStart && frame.wordEligible && frame.caseMode !== 'word' &&
    !shellInCasePattern(frame) && (SHELL_COMPOUND_LIST_PREFIXES.has(frame.word) ||
      (frame.timeOption && frame.word === '-p'));
}

function startShellCase(frame) {
  if (frame.caseMode) frame.enclosingCase = { mode: frame.caseMode, parent: frame.enclosingCase };
  frame.caseMode = 'word';
}

function endShellCase(frame) {
  frame.caseMode = frame.enclosingCase?.mode;
  frame.enclosingCase = frame.enclosingCase?.parent;
}

function unsupportedHereCommand(content, index, frame, state) {
  const { word } = frame;
  if (word !== 'function' && word !== 'time' && word !== 'coproc') return false;
  if (!frame.commandStart || !frame.wordEligible || frame.caseMode === 'word' ||
      shellInCasePattern(frame) || !inExpandingHereDocument(state)) return false;
  if (word !== 'time') return true;
  return content !== undefined &&
    /^[ \t]+(?:-p[ \t]+)?(?:case|coproc)(?:[ \t]|$)/.test(content.slice(index));
}

function beginsShellConditional(frame, state) {
  return frame.word === '[[' && frame.commandStart && frame.wordEligible &&
    (!frame.caseMode || frame.caseMode === 'body') && ['bash', 'ksh', 'sh', 'zsh'].includes(state.dialect);
}

function finishShellConditionalWord(frame, state) {
  if (beginsShellConditional(frame, state)) {
    frame.conditional = 'left';
    return true;
  }
  if (!frame.conditional) return false;
  const word = frame.wordEligible ? frame.word : undefined;
  if (word === ']]') {
    frame.conditional = undefined;
  } else if (frame.conditional === 'left' && word !== '!') {
    frame.conditional = /^-[A-Za-z]$/.test(word ?? '') ? 'value' : 'operator';
  } else if (frame.conditional === 'operator') {
    frame.conditional = word === '=~' ? 'regex' : 'value';
    frame.regexStarted = false;
    frame.regexGroups = 0;
    frame.regexClass = undefined;
    frame.regexClassSpecial = undefined;
  } else if (frame.conditional === 'value') {
    frame.conditional = 'after';
  }
  return true;
}

function finishShellWord(state, content, index) {
  const frame = shellCurrentCommandFrame(state);
  if (!frame || (!frame.word && frame.wordEligible)) return;
  if (finishShellConditionalWord(frame, state)) {
    frame.commandStart = false;
    frame.afterAssignment = false;
  } else {
    if (unsupportedHereCommand(content, index, frame, state)) state.unresolvedHereDocument = true;
    if (frame.word === 'case' && frame.commandStart && frame.wordEligible && !shellInCasePattern(frame)) startShellCase(frame);
    else if (frame.word === 'in' && frame.caseMode === 'word') frame.caseMode = 'pattern';
    else if (shellWordClosesCase(frame)) endShellCase(frame);
    frame.commandStart = shellWordStartsCommand(frame);
    // An assignment prefix permits another assignment before the command name.
    frame.afterAssignment = frame.assignmentPrefix;
  }
  frame.assignmentPrefix = false;
  frame.timeOption = state.allowTimeOption && frame.commandStart && frame.word === 'time';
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

function readShellHereDocument(content, index, state, continuesInputOperator) {
  const split = continuesInputOperator && index === content.length - 2;
  if (state.quote || (!split && !content.startsWith('<<', index)) || content[index + 2] === '<') return undefined;
  // An escaped preceding less-than character is word data, so it does not
  // make this pair part of a here-string operator.
  if (content[index - 1] === '<' && !shellCharacterIsEscaped(content, index - 1)) return undefined;
  const frame = state.frames.findLast((entry) => entry.kind !== 'group');
  if (frame?.kind === 'possible-subscript') state.unresolvedHereDocument = true;
  if (frame && !['command', 'subshell', 'root'].includes(frame.kind)) return undefined;
  if (split) {
    state.unresolvedHereDocument = true;
    return undefined;
  }
  const stripTabs = content[index + 2] === '-';
  const word = readShellHereDelimiter(content, index + (stripTabs ? 3 : 2));
  if (!word) {
    state.unresolvedHereDocument = true;
    return undefined;
  }
  return { ...word, start: index, stripTabs, topLevel: shellAtRoot(state.frames) };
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

function shellDialect(file, firstLine) {
  const extension = typeof file === 'string' ? fileExtension(file) : '';
  if (extension !== 'sh') return extension;
  const interpreter = /^#![ \t]*(?:\/(?:usr\/)?bin\/|\/usr\/bin\/env[ \t]+)(bash|dash|ksh|zsh)(?:[ \t\r]|$)/.exec(firstLine);
  return interpreter?.[1] ?? extension;
}

function shellCaseTerminatorWidth(content, index, state) {
  if (content[index] !== ';') return 0;
  // Portable input may still be run by Bash. Keep existing case-arm boundaries
  // within its expanding here-documents so executable comments stay visible.
  const dialect = (!state.dialect || state.dialect === 'sh') && inExpandingHereDocument(state) ? 'bash' : state.dialect;
  if (content.startsWith(';;&', index)) return dialect === 'bash' ? 3 : 0;
  if (content.startsWith(';;', index)) return 2;
  if (content.startsWith(';&', index) && ['bash', 'ksh', 'zsh'].includes(dialect)) return 2;
  return dialect === 'zsh' && content.startsWith(';|', index) ? 2 : 0;
}

function isShellProcessSubstitution(content, index, state) {
  const char = content[index];
  return (char === '<' || char === '>') && content[index + 1] === '(' &&
    ['bash', 'ksh', 'zsh'].includes(state.dialect) &&
    !['arithmetic', 'arithmetic-command', 'legacy-arithmetic'].includes(state.frames.at(-1)?.kind) &&
    !inExpandingHereDocument(state);
}

function shellExpansionWidth(content, index, state) {
  const next = content[index + 1];
  const char = content[index];
  if (isShellProcessSubstitution(content, index, state)) {
    makeShellWordIneligible(state);
    enterShellExpansion(state, 'command');
    if (state.dialect === 'ksh') state.frames.at(-1).standaloneCloser = true;
    return 2;
  }
  if (char !== '$' || (next !== '(' && next !== '{')) return undefined;
  const arithmetic = next === '(' && content[index + 2] === '(';
  makeShellWordIneligible(state);
  let kind = 'command';
  if (next === '{') kind = 'parameter';
  else if (arithmetic) kind = 'arithmetic';
  enterShellExpansion(state, kind);
  return kind === 'arithmetic' ? 3 : 2;
}

function startsPossibleShellSubscript(content, index, state) {
  const afterIdentifier = index === 0 ? state.continuesIdentifier : /\w/.test(content[index - 1]);
  return state.recognizeHereDocuments && content[index] === '[' && !state.quote &&
    afterIdentifier && !/^\[\d+\]/.test(content.slice(index));
}

function shellContinuesIdentifier(content, lineContinues, startedInIdentifier) {
  if (!lineContinues) return false;
  return content.length === 1 ? startedInIdentifier : /\w/.test(content.at(-2));
}

// An identifier next to a bracket can begin an array assignment or an
// ordinary word. A shift within that span cannot establish a here-document.
function shellBracketWidth(content, index, state) {
  const char = content[index];
  const frame = state.frames.at(-1);
  if (char === '$' && content[index + 1] === '[') {
    makeShellWordIneligible(state);
    enterShellExpansion(state, 'legacy-arithmetic');
    return 2;
  }
  const kind = frame?.kind;
  if (kind === 'legacy-arithmetic' || kind === 'possible-subscript') {
    if (state.quote) return undefined;
    if (char === '[') enterShellExpansion(state, kind);
    else if (char === ']') closeShellFrame(state, frame);
    else return undefined;
    return 1;
  }
  if (!startsPossibleShellSubscript(content, index, state)) return undefined;
  makeShellWordIneligible(state);
  enterShellExpansion(state, 'possible-subscript');
  return 1;
}

function closeShellFrame(state, frame) {
  if (frame.pendingHereDocuments) state.unresolvedHereDocument = true;
  state.frames.pop();
  state.quote = frame.returnQuote;
}

function resetShellCommandStart(frame) {
  frame.commandStart = true;
  frame.afterAssignment = false;
  frame.timeOption = false;
}

function closeShellCommandFrame(state, frame, index, expansionClosers) {
  if (shellInCasePattern(frame)) {
    frame.caseMode = 'body';
    resetShellCommandStart(frame);
    return 1;
  }
  if (frame.kind === 'root') return 1;
  closeShellFrame(state, frame);
  if (frame.kind === 'command' && !frame.standaloneCloser) expansionClosers.add(index);
  return 1;
}

function advanceShellCommandWord(content, index, frame, state) {
  const char = content[index];
  if (char === '|' && shellInCasePattern(frame)) {
    frame.caseMode = 'pattern-data';
    return 1;
  }
  if (';|&'.includes(char)) {
    resetShellCommandStart(frame);
    const width = frame.caseMode === 'body' ? shellCaseTerminatorWidth(content, index, state) : 0;
    if (width) {
      frame.caseMode = 'pattern';
      return width;
    }
  } else if (!shellWordBoundary(char)) {
    frame.word += char;
    if (char === '=' && isShellAssignment(frame)) frame.assignmentPrefix = true;
  }
  return 1;
}

function isShellAssignment(frame) {
  return frame && (frame.commandStart || frame.afterAssignment) && frame.wordEligible && !shellInCasePattern(frame) &&
    /^[A-Za-z_]\w*(?:\[\d+\])?\+?=$/.test(frame.word);
}

function opensLiteralShellAssignment(state) {
  return (state.dialect === 'bash' || state.dialect === 'sh') && isShellAssignment(shellCurrentCommandFrame(state));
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
  else finishShellWord(state, content, index);
  return width;
}

function closeShellParenthesis(content, index, state, expansionClosers) {
  const frame = state.frames.at(-1);
  if (content[index + 1] === ')' && (frame?.kind === 'arithmetic' || frame?.kind === 'arithmetic-command')) {
    closeShellFrame(state, frame);
    if (frame.kind === 'arithmetic') expansionClosers.add(index + 1);
    return 2;
  }
  if (shellCurrentCommandFrame(state)) return closeShellCommandFrame(state, frame, index, expansionClosers);
  if (frame?.kind === 'assignment') {
    closeShellFrame(state, frame);
    expansionClosers.add(index);
  } else if (frame?.kind === 'group') closeShellFrame(state, frame);
  return 1;
}

function advanceShellFrame(content, index, state, expansionClosers) {
  const char = content[index];
  if (char === '(' && opensLiteralShellAssignment(state)) {
    finishShellWord(state);
    enterShellExpansion(state, 'assignment');
    return 1;
  }
  const declaratorWidth = finishShellFrameWord(content, index, state);
  if (declaratorWidth) return declaratorWidth;
  if (char === ')') return closeShellParenthesis(content, index, state, expansionClosers);

  const frame = state.frames.at(-1);
  if (char === '(' && frame?.kind !== 'parameter') openShellGroup(state);
  else if (char === '}' && frame?.kind === 'parameter') {
    closeShellFrame(state, frame);
  } else if (shellCurrentCommandFrame(state)) {
    return advanceShellCommandWord(content, index, frame, state);
  }
  return 1;
}

function nextShellEscapedIndex(content, index, state) {
  if (content[index] !== '\\') return undefined;
  if (index + 1 < content.length) makeShellWordIneligible(state);
  return index + 2;
}

function shellConditionalOperatorWidth(content, index, frame) {
  if (content.startsWith('&&', index) || content.startsWith('||', index)) {
    frame.conditional = 'left';
    return 2;
  }
  const char = content[index];
  if (char !== '(' && char !== ')') return undefined;
  frame.conditional = char === '(' ? 'left' : 'after';
  return 1;
}

function shellRegexContinues(frame, dialect) {
  return frame.regexGroups > 0 || (dialect === 'ksh' && frame.regexClass !== undefined);
}

function shellRegexWordEnds(content, index, frame, dialect) {
  if (shellRegexContinues(frame, dialect)) return false;
  const char = content[index];
  return isWhitespace(char) || (frame.regexClass === undefined &&
    (char === ')' || char === ';' || content.startsWith('&&', index) || content.startsWith('||', index)));
}

function advanceShellRegexClass(content, index, frame) {
  const char = content[index];
  const next = content[index + 1];
  if (frame.regexClassSpecial) {
    if (char !== frame.regexClassSpecial || next !== ']') return 1;
    frame.regexClassSpecial = undefined;
    return 2;
  }
  if (char === '[' && next !== undefined && ':.='.includes(next)) {
    frame.regexClass = 'body';
    frame.regexClassSpecial = next;
    return 2;
  }
  if (char === '^' && frame.regexClass === 'first') frame.regexClass = 'member';
  else if (char === ']' && frame.regexClass === 'body') frame.regexClass = undefined;
  else frame.regexClass = 'body';
  return 1;
}

function shellRegexExpansionOrQuote(content, index) {
  const char = content[index];
  const next = content[index + 1];
  return char === '\\' || char === "'" || char === '"' || char === '`' ||
    (char === '$' && (next === '(' || next === '{' || next === "'")) ||
    ((char === '<' || char === '>') && next === '(');
}

function finishShellRegexOperand(frame) {
  frame.conditional = 'after';
  frame.word = '';
  frame.wordEligible = true;
}

function advanceShellRegexOperand(content, index, frame, dialect, regexHashes) {
  if (shellRegexWordEnds(content, index, frame, dialect)) {
    if (frame.regexStarted) finishShellRegexOperand(frame);
    return undefined;
  }
  const char = content[index];
  if (char === '#' && !frame.regexStarted) return undefined;
  if (char === '\\' && index === content.length - 1) return undefined;
  frame.regexStarted = true;
  if (shellRegexExpansionOrQuote(content, index)) {
    if (frame.regexClass) frame.regexClass = 'body';
    return undefined;
  }
  if (char === '#') regexHashes.add(index);
  // Bash and Zsh parse a final group closer before an explicit conditional
  // terminator even when the regex's own bracket class is incomplete. That
  // malformed regex may return a runtime error without ending the command.
  // Only recover the established terminal boundary, not arbitrary class data.
  if (frame.regexClass && frame.regexGroups === 1 && char === ')' &&
      ['bash', 'sh', 'zsh'].includes(dialect)) {
    const terminator = /^[ \t]+\]\]/.exec(content.slice(index + 1));
    if (terminator && shellWordBoundary(content[index + 1 + terminator[0].length])) {
      frame.regexGroups = 0;
      frame.regexClass = undefined;
      frame.regexClassSpecial = undefined;
      return 1;
    }
  }
  if (frame.regexClass) return advanceShellRegexClass(content, index, frame);
  if (char === '[') frame.regexClass = 'first';
  else if (char === '(') frame.regexGroups += 1;
  else if (char === ')') frame.regexGroups -= 1;
  return 1;
}

function advanceShellConditional(content, index, state, regexHashes) {
  const frame = shellCurrentCommandFrame(state);
  if (state.quote || (!frame?.conditional && !(frame && beginsShellConditional(frame, state)))) return undefined;
  if (frame.conditional !== 'regex' && shellWordBoundary(content[index])) finishShellWord(state);
  if (frame.conditional === 'regex') {
    const width = advanceShellRegexOperand(content, index, frame, state.dialect, regexHashes);
    if (width !== undefined || frame.conditional === 'regex') return width;
  }
  return frame.conditional ? shellConditionalOperatorWidth(content, index, frame) : undefined;
}

function finishShellLine(state, lineContinues) {
  if (state.quote || lineContinues) return;
  const frame = shellCurrentCommandFrame(state);
  if (frame?.conditional === 'regex' && frame.regexStarted) {
    if (shellRegexContinues(frame, state.dialect)) return;
    finishShellRegexOperand(frame);
  }
  finishShellWord(state);
  if (frame && !frame.conditional) resetShellCommandStart(frame);
}

function isShellCommentStart(content, index, state, expansionClosers, literalHashIndices) {
  if (state.quote || content[index] !== '#') return false;
  if (state.frames.at(-1)?.kind === 'parameter') {
    literalHashIndices.add(index);
    return false;
  }
  return isShellHashBoundary(content, index, expansionClosers);
}

function inExpandingHereDocument(state) {
  return state.frames.some((entry) => entry.returnQuote === 'heredoc');
}

function unsupportedHereGroup(content, index, state) {
  const char = content[index];
  if ((char === '<' || char === '>') && content[index + 1] === '(') return inExpandingHereDocument(state);
  if (char !== '(') return false;
  const frame = shellCurrentCommandFrame(state);
  return frame && shellInCasePattern(frame) && /[?*+@!]/.test(content[index - 1] ?? '') &&
    inExpandingHereDocument(state);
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
  if (unsupportedHereGroup(content, index, state)) state.unresolvedHereDocument = true;
  if (!state.quote && content.startsWith('((', index) && state.frames.at(-1)?.kind !== 'parameter') {
    enterShellExpansion(state, 'arithmetic-command');
    return 2;
  }
  return shellBracketWidth(content, index, state) ?? shellExpansionWidth(content, index, state) ??
    advanceShellFrame(content, index, state, expansionClosers);
}

function takeShellHereDocuments(state, lineContinues) {
  if (lineContinues || state.quote) return [];
  // An inner newline can start only that frame's own here-documents.
  const owner = state.frames.at(-1) ?? state;
  const pending = [];
  for (let next = owner.pendingHereDocuments; next; next = next.previous) {
    pending.push(next.document);
  }
  delete owner.pendingHereDocuments;
  return pending.reverse();
}

function shellHereDocumentAudit(state) {
  return {
    start: state.quote === 'heredoc' ? 0 : undefined,
    ranges: [],
    executable: state.frames.some((frame) => frame.kind === 'command'),
  };
}

function advanceShellAuditSyntax(content, index, state, expansionClosers, inert) {
  const next = index + advanceShellSyntax(content, index, state, expansionClosers);
  if (!inert) return next;
  inert.executable ||= state.frames.at(-1)?.kind === 'command';
  if (state.quote === 'heredoc') {
    inert.start ??= next;
  } else if (inert.start !== undefined) {
    inert.ranges.push([inert.start, index]);
    inert.start = undefined;
  }
  return next;
}

function maskShellHereDocumentData(content, inert) {
  if (!inert?.executable) return undefined;
  if (inert.start !== undefined) inert.ranges.push([inert.start, content.length]);
  let cursor = 0;
  const parts = [];
  for (const [start, end] of inert.ranges) {
    parts.push(content.slice(cursor, start), ' '.repeat(end - start));
    cursor = end;
  }
  return parts.join('') + content.slice(cursor);
}

function createShellLineState(content, file, initialState, recognizeHereDocuments) {
  const dialect = initialState.dialect ?? shellDialect(file, content);
  const state = {
    dialect,
    allowTimeOption: dialect === 'bash' || dialect === 'sh',
    quote: initialState.quote,
    frames: (initialState.frames ?? []).map((frame) => ({ ...frame })),
    pendingHereDocuments: initialState.pendingHereDocuments,
    continuesIdentifier: initialState.continuesIdentifier,
    recognizeHereDocuments,
  };
  if (state.frames.length === 0 && !state.quote) enterShellExpansion(state, 'root');
  return state;
}

function scanShellLine(content, file, initialState = {}, recognizeHereDocuments = true, captureHereDocument = false,
  continuesInputOperator = false) {
  const state = createShellLineState(content, file, initialState, recognizeHereDocuments);
  const inert = captureHereDocument ? shellHereDocumentAudit(state) : undefined;
  let firstHereDocument;
  const expansionClosers = new Set();
  const literalHashIndices = new Set();
  const regexHashes = new Set();
  let commentIndex = -1;
  let lineContinues = false;
  let index = 0;
  while (index < content.length) {
    const quotedNext = nextShellQuotedIndex(content, index, state);
    if (quotedNext !== undefined) {
      index = quotedNext;
      continue;
    }
    const conditionalWidth = advanceShellConditional(content, index, state, regexHashes);
    if (conditionalWidth !== undefined) {
      index += conditionalWidth;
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
    const hereDocument = recognizeHereDocuments && readShellHereDocument(content, index, state, continuesInputOperator);
    if (hereDocument) {
      finishShellWord(state);
      const owner = state.frames.at(-1) ?? state;
      owner.pendingHereDocuments = { document: hereDocument, previous: owner.pendingHereDocuments };
      firstHereDocument ??= hereDocument;
      index = hereDocument.end;
      continue;
    }
    index = advanceShellAuditSyntax(content, index, state, expansionClosers, inert);
  }
  finishShellLine(state, lineContinues);
  state.lineContinues = lineContinues;
  state.continuesIdentifier = shellContinuesIdentifier(content, lineContinues, initialState.continuesIdentifier);
  const hereDocuments = takeShellHereDocuments(state, lineContinues);
  const continuedHereDocument = Boolean(initialState.lineContinues) ||
    (hereDocuments.length > 0 && hereDocuments[0] !== firstHereDocument);
  const auditLine = maskShellHereDocumentData(content, inert);
  return { state, expansionClosers, commentIndex, literalHashIndices, regexHashes, hereDocuments, continuedHereDocument, auditLine };
}

function isCommentBoundary(content, index, file, prefix, shellScan) {
  if (prefix === '#' && (shellScan?.literalHashIndices?.has(index) || shellScan?.regexHashes?.has(index))) return false;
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
// Rust and C/C++ have no multi-character single-quoted strings: a leading
// "'" there is either a self-contained char literal ('x' or '\x'), a Rust
// lifetime ('static, 'a) that never closes, or a C++14 digit separator
// (1'000'000) that never closes either. Treating every "'" as a string
// delimiter would let one of these swallow the rest of the line, hiding a
// real suppression comment that follows it -- for example, a lifetime
// preceding a coverage-ignore marker, or a digit separator preceding a
// lint-suppression marker; for these languages, only the narrow
// char-literal shape opens (and immediately closes) a quoted region.
const NARROW_SINGLE_QUOTE_EXTENSIONS = new Set(['rs', 'c', 'cc', 'cpp', 'cxx', 'h', 'hh', 'hpp']);

function advanceQuotedCursor(content, cursor, quote, shellLanguage) {
  if (content[cursor] === '\\' && !(quote === "'" && shellLanguage)) {
    return { cursor: cursor + 2, quote };
  }
  const closesQuote = content[cursor] === quote || (quote === 'ansi' && content[cursor] === "'");
  return { cursor: cursor + 1, quote: closesQuote ? undefined : quote };
}

function isShellAnsiQuoteStart(content, index) {
  return content[index] === '$' && content[index + 1] === "'" && !shellCharacterIsEscaped(content, index);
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

const QUOTE_DELIMITERS = new Set(['"', "'", '`']);

function advanceSpecialQuoteCursor(content, cursor, shellLanguage, narrowSingleQuoteLanguage) {
  if (shellLanguage && isShellAnsiQuoteStart(content, cursor)) {
    return { cursor: cursor + 2, quote: 'ansi' };
  }
  if (narrowSingleQuoteLanguage && content[cursor] === "'") {
    return { cursor: cursor + narrowQuoteWidth(content, cursor), quote: undefined };
  }
  return undefined;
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
  const extension = typeof file === 'string' ? fileExtension(file) : '';
  const narrowSingleQuoteLanguage = NARROW_SINGLE_QUOTE_EXTENSIONS.has(extension);
  const shellLanguage = SHELL_EXTENSIONS.has(extension);
  let quote = initialQuote;
  let pastCommentStart = false;
  let cursor = 0;
  while (cursor < index) {
    if (quote !== undefined) {
      ({ cursor, quote } = advanceQuotedCursor(content, cursor, quote, shellLanguage));
      continue;
    }
    const specialQuote = advanceSpecialQuoteCursor(content, cursor, shellLanguage, narrowSingleQuoteLanguage);
    if (specialQuote !== undefined) {
      ({ cursor, quote } = specialQuote);
      continue;
    }
    if (isLineCommentStart(content, cursor, file, shellScan)) pastCommentStart = true;
    if (QUOTE_DELIMITERS.has(content[cursor])) quote = content[cursor];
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

function sonarMarkerIndex(comment) {
  // Sonar recognizes a whole marker word anywhere in a comment.
  return comment.search(/\bNOSONAR\b/i);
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
const JS_LINE_TERMINATOR = /[\r\n\u2028\u2029]/u;
const C_FAMILY_EXTENSIONS = new Set(['c', 'cc', 'cpp', 'cxx', 'h', 'hh', 'hpp']);
const CPP_RAW_EXTENSIONS = new Set(['cc', 'cpp', 'cxx', 'h', 'hh', 'hpp']);
const REGEX_PREFIX_WORDS = new Set(['case', 'delete', 'in', 'instanceof', 'new', 'return', 'throw', 'typeof', 'void']);
const JAVASCRIPT_CONTROL_WORDS = new Set(['catch', 'for', 'if', 'switch', 'while', 'with']);
const JAVASCRIPT_BLOCK_WORDS = new Set(['do', 'else', 'finally', 'try']);
const JAVASCRIPT_DECLARATION_PREFIXES = new Set(['async', 'default', 'export']);
const CPP_RAW_START = /(?:u8|u|U|L)?R"([^\s()\\]{0,16})\(/y;
const RUST_RAW_START = /(?:br|cr|r)(#{0,255})"/y;
const SOURCE_IDENTIFIER = /[$_\p{ID_Start}][$\p{Join_Control}\p{ID_Continue}]*/uy;
const RUBY_HEREDOC_START = /<<[-~]?(?:[\p{ID_Start}_'"`])/uy;
const RUBY_PERCENT_PAIRS = new Map([['(', ')'], ['[', ']'], ['{', '}'], ['<', '>']]);

function clangTidyMarkerIndex(content, file) {
  if (!C_FAMILY_EXTENSIONS.has(fileExtension(file))) return -1;
  // Clang-tidy matches the uppercase token and consumes its alphabetic suffix.
  return content.search(/NOLINT(?:NEXTLINE|BEGIN|END)?(?![A-Za-z])/);
}

function usesLexicalCommentScan(file) {
  if (typeof file !== 'string') return false;
  const extension = fileExtension(file);
  return C_FAMILY_EXTENSIONS.has(extension) || JAVASCRIPT_EXTENSIONS.has(extension) || ['go', 'rb', 'rs'].includes(extension);
}

function matchAt(pattern, content, index) {
  pattern.lastIndex = index;
  return pattern.exec(content);
}

function sourceTokenBoundary(content, index) {
  return index === 0 || !/[$_\p{ID_Continue}]/u.test(content[index - 1]);
}

function nextPhysicalLineStart(content, index) {
  const newline = content.indexOf('\n', index);
  return newline < 0 ? content.length : newline + 1;
}

function headerRequiresRawString(content, start, rawEnd) {
  // A shared header can use R as a C macro before ordinary string literals.
  // Only mask the span when ordinary C would leave a string unterminated.
  let cursor = start;
  while (cursor < rawEnd) {
    if (content.startsWith('/*', cursor)) {
      cursor = blockCommentEnd(content, cursor, false) ?? content.length;
    } else if (content.startsWith('//', cursor)) {
      cursor = nextPhysicalLineStart(content, cursor + 2);
    } else if (content[cursor] === '"') {
      const end = escapedLiteralEnd(content, cursor, false, true);
      if (end === undefined) {
        const physicalLines = content.slice(start, nextPhysicalLineStart(content, cursor));
        // Trigraph conversion and escaped newlines can change C token boundaries.
        return !/\?\?\/|\\[ \t\v\f]*\r?\n/.test(physicalLines);
      }
      cursor = end;
    } else if (content[cursor] === "'") {
      // A character literal or digit separator needs more C lexical context.
      return false;
    } else {
      cursor += 1;
    }
  }
  return false;
}

function rawLiteralEnd(content, index, extension) {
  if (extension === 'go' && content[index] === '`') {
    return delimiterEnd(content, index + 1, '`');
  }
  if (!sourceTokenBoundary(content, index)) return undefined;
  const cpp = CPP_RAW_EXTENSIONS.has(extension) ? matchAt(CPP_RAW_START, content, index) : null;
  if (cpp) {
    const end = delimiterEnd(content, index + cpp[0].length, `)${cpp[1]}"`);
    if (end !== undefined && extension === 'h' && !headerRequiresRawString(content, index, end)) return undefined;
    return end;
  }
  const rust = extension === 'rs' ? matchAt(RUST_RAW_START, content, index) : null;
  if (rust) return delimiterEnd(content, index + rust[0].length, `"${rust[1]}`);
  return undefined;
}

function delimiterEnd(content, start, delimiter) {
  const closing = content.indexOf(delimiter, start);
  return closing < 0 ? undefined : closing + delimiter.length;
}

function rubyPercentFrame(content, index) {
  if (content[index] !== '%') return undefined;
  const form = content[index + 1];
  const explicitForm = /[qQwWiIrs]/.test(form ?? '');
  const confirmed = rubyValueContext(content, index);
  if (!explicitForm && (!confirmed || !RUBY_PERCENT_PAIRS.has(form))) return undefined;
  const delimiter = content[index + (explicitForm ? 2 : 1)];
  if (delimiter === undefined || /[\p{L}\p{N}\s]/u.test(delimiter)) return undefined;
  return {
    delimiter, end: RUBY_PERCENT_PAIRS.get(delimiter) ?? delimiter, depth: 1,
    confirmed, interpolates: !explicitForm || /[QWIr]/.test(form), width: explicitForm ? 3 : 2,
  };
}

function rubyValueContext(content, index) {
  let prior = index - 1;
  while (content[prior] === ' ' || content[prior] === '\t') prior -= 1;
  // A paired delimiter can also follow the modulo operator. Use this form
  // where the preceding token expects another value.
  return prior < 0 || '\n=([{:;,!'.includes(content[prior]);
}

function advanceRubyPercent(content, index, frame, frames, onData) {
  const char = content[index];
  if (char === '\\') return Math.min(index + 2, content.length);
  if (frame.interpolates && content.startsWith('#{', index)) {
    frame.data.push([frame.start, index]);
    frames.push({ expressionDepth: 1 });
    return index + 2;
  }
  if (char === frame.end) {
    frame.depth -= 1;
    if (frame.depth === 0) {
      if (frame.confirmed) publishLiteralData(frame, index + 1, onData);
      frames.pop();
    }
  } else if (char === frame.delimiter) {
    frame.depth += 1;
  }
  return index + 1;
}

function escapedLiteralEnd(content, index, multiline, requireClose = false) {
  const quote = content[index];
  for (let cursor = index + 1; cursor < content.length; cursor += 1) {
    const char = content[cursor];
    if (char === quote) return cursor + 1;
    if (char === '\n' && !multiline) return requireClose ? undefined : cursor;
    if (char === '\\') cursor += 1;
  }
  return requireClose ? undefined : content.length;
}

function rubyContinuesMethodNames(content, lineStart) {
  const start = Math.max(0, lineStart - 512);
  const lines = content.slice(start, lineStart).split('\n');
  const prior = lines.findLastIndex((line) => !/^[ \t\r]*(?:#.*)?$/.test(line));
  if (prior < 0) return start === 0 ? false : undefined;
  if (prior === 0 && start !== 0 && content[start - 1] !== '\n') return undefined;
  return /(?:^|;)[ \t]*(?:alias|undef)[ \t]*(?:\\[ \t]*|#.*)?\r?$/.test(lines[prior]);
}

function rubyBacktickEnd(content, { index, startOfLine }) {
  const prefixChar = content[index - 1];
  if (prefixChar === '$' || (prefixChar === '?' && rubyValueContext(content, index - 1))) return index + 1;
  const start = Math.max(startOfLine, index - 128);
  const prefix = content.slice(start, index);
  const separator = prefix.lastIndexOf(';');
  if (start !== startOfLine && separator < 0) return undefined;
  const assignment = /^[ \t]*[a-z_]\w*([ \t]*)=[ \t]*$/.exec(prefix.slice(separator + 1));
  if (assignment === null) return undefined;
  // "name=" can be the first operand of an alias continued from an earlier line.
  if (assignment[1] === '' && separator < 0) {
    const methodName = rubyContinuesMethodNames(content, startOfLine);
    if (methodName === undefined) return undefined;
    if (methodName) return index + 1;
  }
  const end = escapedLiteralEnd(content, index, true, true);
  // This pass only restores the ordinary opaque span. Interpolation may contain Ruby code.
  return end !== undefined && !content.slice(index + 1, end).includes('#{') ? end : undefined;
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
  return undefined;
}

function sourceCommentPrefix(content, index, extension) {
  if (extension === 'rb') return content[index] === '#' ? '#' : undefined;
  if (content.startsWith('//', index)) return '//';
  return content.startsWith('/*', index) ? '/*' : undefined;
}

function javaScriptCodeFrame(expressionDepth = 0) {
  return { expressionDepth, regexAllowed: true, expectsOperand: false,
    statementAllowed: expressionDepth === 0, control: false, parentheses: [], braces: [] };
}

function advanceJavaScriptBrace(char, frame, frames, classDeclaration) {
  if (char === '{') {
    frame.braces.push(frame.statementAllowed || classDeclaration);
    frame.statementAllowed = true;
    frame.regexAllowed = true;
    return;
  }
  if (frame.braces.length === 0 && frame.expressionDepth > 0) {
    frames.pop();
    return;
  }
  frame.statementAllowed = frame.braces.pop() === true;
  frame.regexAllowed = frame.statementAllowed;
}

function javaScriptClassHeader(identifier, previous, canDeclare) {
  if (identifier === 'class') return canDeclare ? 'name' : undefined;
  if (identifier === 'extends' && (previous === 'name' || previous === 'body')) return 'heritage-name';
  if (previous === 'name') return 'body';
  return previous === 'heritage-name' ? 'heritage' : undefined;
}

function advanceJavaScriptIdentifier(identifier, frame) {
  const keyword = frame.memberAccess ? undefined : identifier;
  frame.expectsOperand = REGEX_PREFIX_WORDS.has(keyword);
  frame.memberAccess = false;
  const canDeclare = frame.statementAllowed || frame.declarationPrefix;
  frame.declarationPrefix = canDeclare && JAVASCRIPT_DECLARATION_PREFIXES.has(keyword);
  frame.classHead = javaScriptClassHeader(keyword, frame.classHead, canDeclare);
  if (keyword === 'function' && canDeclare) {
    frame.functionHead = 'name';
  } else {
    frame.functionHead = frame.functionHead === 'name' ? 'parameters' : undefined;
  }
  frame.statementAllowed = JAVASCRIPT_BLOCK_WORDS.has(keyword);
  frame.regexAllowed = frame.statementAllowed || frame.expectsOperand;
  frame.control = JAVASCRIPT_CONTROL_WORDS.has(keyword);
}

function updateJavaScriptMemberAccess(content, index, frame) {
  if (content.startsWith('...', index)) {
    frame.memberAccess = false;
    return 3;
  }
  // A private-name prefix may follow a member dot. It does not turn the
  // matching identifier into a keyword.
  if (content[index] !== '#') frame.memberAccess = content[index] === '.';
  return 1;
}

function advanceJavaScriptToken(content, index, frame, frames) {
  const char = content[index];
  if (isWhitespace(char)) return index + 1;
  frame.expectsOperand = '([,='.includes(char);
  const identifier = matchAt(SOURCE_IDENTIFIER, content, index)?.[0];
  if (identifier !== undefined) {
    advanceJavaScriptIdentifier(identifier, frame);
    return index + identifier.length;
  }
  const width = updateJavaScriptMemberAccess(content, index, frame);
  const functionDeclaration = frame.functionHead !== undefined;
  frame.declarationPrefix = false;
  if (char !== '*' || frame.functionHead !== 'name') frame.functionHead = undefined;
  const classDeclaration = frame.classHead !== undefined && frame.classHead !== 'heritage-name';
  frame.classHead = char === '.' && frame.classHead === 'heritage' ? 'heritage-name' : undefined;
  if (char === '{' || char === '}') {
    advanceJavaScriptBrace(char, frame, frames, classDeclaration);
    return index + 1;
  }
  if (char === '(') {
    frame.parentheses.push(frame.control || functionDeclaration);
  } else if (char === ')') {
    frame.statementAllowed = frame.parentheses.pop() === true;
    frame.regexAllowed = frame.statementAllowed;
    return index + 1;
  }
  frame.control = false;
  frame.statementAllowed = char === ';';
  if ((char === '+' || char === '-') && content[index + 1] === char) return index + 2;
  if (char === '/') frame.unclassifiedSlash = index;
  frame.regexAllowed = '=([{;,!~?:&|^%*+-<>/'.includes(char);
  return index + width;
}

function publishLiteralData(frame, end, onData) {
  for (const [start, finish] of frame.data) onData(start, finish);
  onData(frame.start, end);
}

function advanceJavaScriptTemplate(content, index, frame, frames, onData) {
  if (content[index] === '\\') return Math.min(index + 2, content.length);
  if (content[index] === '`') {
    publishLiteralData(frame, index + 1, onData);
    frames.pop();
  }
  if (content.startsWith('${', index)) {
    frame.data.push([frame.start, index]);
    frames.push(javaScriptCodeFrame(1));
    return index + 2;
  }
  return index + 1;
}

function regexCrossesSourceBoundary(content, position, extension, frame, end) {
  if (end === undefined) return false;
  const interior = content.slice(position.index + 1, end);
  // A known statement start can contain a regex with literal quote characters.
  // In an uncertain expression, the same quote can introduce a source literal.
  const quote = !frame.statementAllowed && /["'`]/.test(interior);
  const inside = !frame.expectsOperand && (quote || /\/[/*]/.test(interior));
  const atEnd = sourceCommentPrefix(content, end - 1, extension) !== undefined;
  return (inside || atEnd) && !hasSimpleJavaScriptAssignment(content, position);
}

function sourceLiteralEnd(content, position, extension, jsFrame) {
  const { index } = position;
  const char = content[index];
  if (jsFrame?.regexAllowed && char === '/') {
    const end = regexLiteralEnd(content, index);
    if (regexCrossesSourceBoundary(content, position, extension, jsFrame, end)) return null;
    return end;
  }
  if (extension === 'rb' && char === '`') return rubyBacktickEnd(content, position) ?? null;
  if (char !== '"' && char !== "'") return undefined;
  if (char === "'" && NARROW_SINGLE_QUOTE_EXTENSIONS.has(extension)) return index + narrowQuoteWidth(content, index);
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

function advanceRubyCode(content, index, frame, frames) {
  const percent = rubyPercentFrame(content, index);
  if (percent !== undefined) {
    frames.push({ ...percent, start: index, data: [] });
    return index + percent.width;
  }
  if (frame === undefined) return undefined;
  if (content[index] === '{') frame.expressionDepth += 1;
  if (content[index] === '}') {
    frame.expressionDepth -= 1;
    if (frame.expressionDepth === 0) frames.pop();
  }
  return undefined;
}

function isConfirmedBlockComment(content, position, frame, blockEnd) {
  const slash = frame?.unclassifiedSlash;
  if (slash === undefined || slash < position.startOfLine) return true;
  const regexEnd = regexLiteralEnd(content, slash);
  // A possible earlier regex can include the apparent block opener. Do
  // not use that span to erase evidence when the lexical goal is uncertain.
  return regexEnd === undefined || regexEnd <= position.index + 2 || regexEnd >= blockEnd;
}

function deliverLexicalComment(content, extension, position, frame, prefix, onComment, onData) {
  const { index, line, startOfLine } = position;
  const newline = content.indexOf('\n', index);
  const lineEnd = newline < 0 ? content.length : newline;
  const blockEnd = prefix === '/*' ? blockCommentEnd(content, index, extension === 'rs') : undefined;
  if (blockEnd !== undefined && isConfirmedBlockComment(content, position, frame, blockEnd)) {
    onData(index + 2, blockEnd);
    if (JAVASCRIPT_EXTENSIONS.has(extension)) recordJavaScriptHTMLCommentEnd(content, position, blockEnd);
  }
  if (frame?.unclassifiedSlash !== undefined) frame.unclassifiedSlash = undefined;
  const end = prefix === '/*' ? (blockEnd ?? content.length) : lineEnd;
  onComment({ index, end, line, column: index - startOfLine, prefix, inExpression: (frame?.expressionDepth ?? 0) > 0 });
  return end;
}

function hasSimpleJavaScriptAssignment(content, { index, startOfLine }) {
  // A simple assignment establishes the expression goal without guessing
  // at contextual keywords, declarations, or an earlier slash.
  return /^[ \t]*(?:let|const|var)[ \t]+[$\w]+[ \t]*=[ \t]*$/.test(content.slice(startOfLine, index));
}

function finishJavaScriptLiteral(content, position, frame, end, onData) {
  if (content[position.index] === '/' && hasSimpleJavaScriptAssignment(content, position)) onData(position.index, end);
  frame.regexAllowed = false;
  frame.statementAllowed = false;
}

function nextLexicalSourcePosition(content, extension, js, position, frames, onComment, onData) {
  const { index } = position;
  const frame = frames.at(-1);
  if (frame?.template) return advanceJavaScriptTemplate(content, index, frame, frames, onData);
  if (frame?.delimiter !== undefined) return advanceRubyPercent(content, index, frame, frames, onData);
  const prefix = sourceCommentPrefix(content, index, extension);
  if (prefix !== undefined) return deliverLexicalComment(content, extension, position, frame, prefix, onComment, onData);
  if (unclassifiedLexicalBoundary(content, position, extension, js)) return undefined;
  if (js && content[index] === '`') {
    frame.regexAllowed = false;
    frame.statementAllowed = false;
    frames.push({ template: true, start: index, data: [] });
    return index + 1;
  }
  const rubyNext = extension === 'rb' ? advanceRubyCode(content, index, frame, frames) : undefined;
  if (rubyNext !== undefined) return rubyNext;
  const rawEnd = rawLiteralEnd(content, index, extension);
  if (rawEnd !== undefined) {
    onData(index, rawEnd);
    return rawEnd;
  }
  const literalEnd = sourceLiteralEnd(content, position, extension, frame);
  // Keep prior evidence for the rest of the file when a literal is ambiguous.
  if (literalEnd === null) return undefined;
  if (literalEnd !== undefined) {
    if (js) finishJavaScriptLiteral(content, position, frame, literalEnd, onData);
    return literalEnd;
  }
  return js ? advanceJavaScriptToken(content, index, frame, frames) : index + 1;
}

function rubyHeredocBoundary(content, index) {
  if (!matchAt(RUBY_HEREDOC_START, content, index)) return false;
  const adjacent = content[index - 1] ?? '';
  if (/[\p{ID_Continue})\]}]/u.test(adjacent)) return false;
  const prior = content.slice(content.lastIndexOf('\n', index - 1) + 1, index);
  // Literals, closed expressions, and variables with a sigil can end the
  // left operand. A bare identifier may instead be a method taking a heredoc.
  return !/(?:\b\d+|[)\]}]|(?:@@?|\$)[\p{ID_Start}_]\p{ID_Continue}*)[ \t]*$/u.test(prior);
}

function javaScriptHTMLTriviaOnly(content, { index, startOfLine, htmlCloseTriviaEnd = 0 }) {
  const boundary = Math.max(startOfLine, htmlCloseTriviaEnd);
  for (let cursor = index - 1; cursor >= boundary; cursor -= 1) {
    const char = content[cursor];
    if (JS_LINE_TERMINATOR.test(char)) return true;
    if (!/\s/u.test(char)) return false;
  }
  return true;
}

function recordJavaScriptHTMLCommentEnd(content, position, end) {
  // Annex B permits adjacent block comments at the start of this form,
  // including a block comment that supplies its own line terminator.
  const block = content.slice(position.index, end);
  if (JS_LINE_TERMINATOR.test(block) || javaScriptHTMLTriviaOnly(content, position)) {
    position.htmlCloseTriviaEnd = end;
  }
}

function javaScriptHTMLBoundary(content, position) {
  const { index } = position;
  return content.startsWith('<!--', index) ||
    (content.startsWith('-->', index) && javaScriptHTMLTriviaOnly(content, position));
}

function unclassifiedLexicalBoundary(content, position, extension, js) {
  // Keep the protected scan for the remainder when this pass encounters
  // syntax that needs a different lexer, such as Ruby heredoc declarations or JSX.
  const { index } = position;
  return (js && javaScriptHTMLBoundary(content, position)) ||
    ((extension === 'jsx' || extension === 'tsx') && content[index] === '<' &&
      /[A-Za-z>]/.test(content[index + 1] ?? '')) ||
    (extension === 'rb' && rubyHeredocBoundary(content, index));
}

function scanLexicalSourceComments(content, file, onComment, onData = () => {}) {
  const extension = fileExtension(file);
  const js = JAVASCRIPT_EXTENSIONS.has(extension);
  const frames = js ? [javaScriptCodeFrame()] : [];
  const position = { index: 0, line: 1, startOfLine: 0 };
  if (js && content.startsWith('#!')) {
    const end = content.search(JS_LINE_TERMINATOR);
    position.index = end < 0 ? content.length : end;
  }
  while (position.index < content.length) {
    const count = frames.length;
    const end = nextLexicalSourcePosition(content, extension, js, position, frames, onComment, onData);
    if (end === undefined) break;
    if (frames.length < count && (frames.at(-1)?.template || frames.at(-1)?.delimiter !== undefined)) {
      frames.at(-1).start = end;
    }
    advanceSourcePosition(content, position, end);
  }
  return position.index;
}

function lexicalMarkerIndexes(lines, file) {
  if (!usesLexicalCommentScan(file)) return undefined;
  const indexes = new Map();
  const data = [];
  const source = lines.join('\n');
  const coveredThrough = scanLexicalSourceComments(source, file, ({ line, column, prefix, end, index }) => {
    const content = lines[line - 1];
    if (fileExtension(file) !== 'go' && !isCommentBoundary(content, column, file, prefix)) return;
    if (prefix === '/*') {
      recordLexicalBlockMarkers(indexes, source.slice(index, end), line, column, file);
      return;
    }
    if (indexes.has(line)) return;
    const comment = content.slice(column, column + end - index);
    const marker = markerIndexInLexicalComment(comment, prefix, file);
    if (marker !== -1) indexes.set(line, column + marker);
  }, (start, end) => data.push([start, end]));
  data.sort(([a], [b]) => a - b);
  return { indexes, data, unclassifiedSource: source.slice(coveredThrough) };
}

function recordLexicalBlockMarkers(indexes, comment, line, column, file) {
  const rows = comment.split('\n');
  const direct = markerIndexInLexicalComment(rows[0], '/*', file);
  for (const [offset, row] of rows.entries()) {
    const sonar = sonarMarkerIndex(row);
    const clangTidy = clangTidyMarkerIndex(row, file);
    const marker = sonar === -1 || (clangTidy !== -1 && clangTidy < sonar) ? clangTidy : sonar;
    const markerLine = line + offset;
    if (indexes.has(markerLine)) continue;
    if (offset === 0 && direct !== -1) indexes.set(markerLine, column + direct);
    else if (marker !== -1) indexes.set(markerLine, (offset === 0 ? column : 0) + marker);
  }
}

function markerIndexInLexicalComment(comment, prefix, file) {
  if (hasMarkerAfterCommentPrefix(comment, markerStartAfterPrefix(comment, 0, prefix))) return 0;
  if (prefix === '/*') return -1;
  // Preserve existing matching within line comments. Block comment prose is
  // handled above as a single lexical region.
  return commentPrefixIndexForMarker(comment, file, undefined, scanGoLine(comment, file));
}

function commentPrefixIndexForMarker(content, file, initialQuote, goScan, shellScan) {
  const prefixes = commentPrefixesFor(file);
  const activeShellScan = typeof file === 'string' && SHELL_EXTENSIONS.has(fileExtension(file)) ? (shellScan ?? scanShellLine(content, file)) : undefined;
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
      return goScan.markerIndex === -1 || index < goScan.markerIndex ? index : goScan.markerIndex;
    }
  }
  return goScan.markerIndex;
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
  const nested = { file: layout.file, dialect: layout.dialect, payload: new Map(), comments: new Map(), executable: new Map(), incomplete: false };
  rows.forEach((_, index) => nested.payload.set(index, bodyKind));
  scanHereDocumentRange(rows.map(({ text }) => text), 0, rows.length, nested, depth);
  layout.incomplete ||= nested.incomplete;
  for (const [index, { parts }] of rows.entries()) {
    const kind = nested.payload.get(index);
    const auditLine = nested.executable.get(index);
    for (const [partIndex, part] of parts.entries()) {
      layout.payload.set(part.index, kind);
      if (auditLine === undefined) continue;
      const next = parts[partIndex + 1];
      // Restore the physical continuation at the same column after projecting
      // inert data out of the logical row.
      const retained = auditLine.slice(part.offset, next?.offset);
      layout.executable.set(part.index, next ? retained + '\\' : retained);
    }
    const comment = nested.comments.get(index);
    if (comment === undefined) continue;
    const origin = parts.findLastIndex(({ offset }) => offset <= comment);
    for (const { index: physicalIndex, offset } of parts.slice(origin)) {
      const column = Math.max(0, comment - offset);
      layout.comments.set(physicalIndex, column);
      layout.observe?.(physicalIndex, lines[physicalIndex], { commentIndex: column }, kind);
    }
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

function declaresTopLevelCat(line, state, depth) {
  if (depth !== 0 || state.quote || !shellAtRoot(state.frames) || state.lineContinues) return false;
  return /^[ \t]*cat[ \t]*\([ \t]*\)/.test(line) ||
    /^[ \t]*function[ \t]+cat(?:[ \t]*(?:[({]|$)|[ \t]+#)/.test(line);
}

function hasSplitHereOperator(lines, index, limit) {
  if (!lines[index].endsWith('<\\')) return false;
  do { index += 1; } while (index < limit && lines[index] === '\\');
  return index < limit && lines[index].startsWith('<');
}

function scanShellSourceRange(lines, start, limit, initialState, layout, depth = 0) {
  let state = { ...initialState, dialect: layout.dialect };
  let cursor = start;
  while (cursor < limit) {
    const index = cursor;
    cursor += 1;
    const line = lines[index];
    const kind = layout.payload.get(index);
    layout.localCat ||= declaresTopLevelCat(line, state, depth);
    const scan = scanShellLine(line, layout.file, state, true, kind === 'trusted', hasSplitHereOperator(lines, index, limit));
    state = scan.state;
    layout.incomplete ||= Boolean(state.unresolvedHereDocument);
    if (scan.auditLine !== undefined) {
      layout.payload.set(index, 'executable');
      layout.executable.set(index, scan.auditLine);
    }
    if (kind && scan.commentIndex >= 0) layout.comments.set(index, scan.commentIndex);
    layout.observe?.(index, line, scan, kind);
    if (layout.incomplete || scan.hereDocuments.length === 0) continue;
    const bounds = shellHereDocumentBounds(lines, index + 1, limit, scan.hereDocuments);
    if (!bounds || depth >= 32) {
      layout.incomplete = true;
      continue;
    }
    const trustedData = depth === 0 && !layout.localCat && !scan.continuedHereDocument &&
      directCatHereDocuments(line, bounds, scan.commentIndex);
    for (const document of bounds) {
      scanHereDocumentBody(lines, document, layout, trustedData, depth);
    }
    cursor = bounds.at(-1).close.last + 1;
  }
  if (state.pendingHereDocuments || state.frames?.some((frame) => frame.pendingHereDocuments)) {
    layout.incomplete = true;
  }
  return state;
}

function scanShellHereDocuments(lines, observe, file) {
  const layout = {
    payload: new Map(), comments: new Map(), executable: new Map(), incomplete: false,
    observe, file, dialect: shellDialect(file, lines[0]),
  };
  scanShellSourceRange(lines, 0, lines.length, {}, layout);
  return layout;
}

function shellMarkerIndexes(lines, file) {
  let quoteState;
  const indexes = new Map();
  const observe = (index, line, scan, kind) => {
    if (kind) {
      const column = scan.commentIndex;
      if (column >= 0) {
        const comment = line.slice(column);
        const marker = commentPrefixIndexForMarker(comment, file, undefined, scanGoLine(comment, file));
        if (marker !== -1) indexes.set(index + 1, column + marker);
      }
      return;
    }
    const marker = commentPrefixIndexForMarker(line, file, quoteState, scanGoLine(line, file), scan);
    if (marker !== -1) indexes.set(index + 1, marker);
    quoteState = carryQuoteState(line, file, quoteState, scan);
  };
  if (scanShellHereDocuments(lines, observe, file).incomplete) return legacyMarkerIndexes(lines, file, true);
  return indexes;
}

function legacyMarkerIndexes(lines, file, disableHereDocuments = false) {
  let state = {};
  const indexes = new Map();
  for (const [index, line] of lines.entries()) {
    const shellScan = typeof file === 'string' && SHELL_EXTENSIONS.has(fileExtension(file)) ? scanShellLine(line, file, state.shellState, !disableHereDocuments) : undefined;
    const goScan = scanGoLine(line, file, state.goState);
    const marker = commentPrefixIndexForMarker(line, file, state.quoteState, goScan, shellScan);
    if (marker !== -1) {
      indexes.set(index + 1, marker);
    }
    state = {
      goState: goScan.state,
      quoteState: goScan.hasColonLineComment ? undefined : carryQuoteState(line, file, state.quoteState, shellScan),
      shellState: shellScan?.state ?? state.shellState,
    };
  }
  return indexes;
}

function markerIndexesInFile(lines, file, lexical = lexicalMarkerIndexes(lines, file)) {
  if (typeof file === 'string' && SHELL_EXTENSIONS.has(fileExtension(file))) return shellMarkerIndexes(lines, file);
  const legacyIndexes = legacyMarkerIndexes(lines, file);
  if (lexical === undefined) return legacyIndexes;
  let offset = 0;
  let span = 0;
  for (const [index, content] of lines.entries()) {
    const line = index + 1;
    const prior = legacyIndexes.get(line);
    const current = lexical.indexes.get(line);
    if (prior !== undefined) {
      const position = offset + prior;
      while (lexical.data[span]?.[1] <= position) span += 1;
      if (lexical.data[span]?.[0] <= position) legacyIndexes.delete(line);
    }
    if (current !== undefined && current < (legacyIndexes.get(line) ?? Infinity)) legacyIndexes.set(line, current);
    offset += content.length + 1;
  }
  return new Map([...legacyIndexes].sort(([a], [b]) => a - b));
}

function scanFullFileMarkers(content, file) {
  return [...markerIndexesInFile(splitPhysicalLines(content).map(stripTrailingCR), file).keys()];
}

function scanFullFileMarkerEvidence(content, file) {
  const lines = content.split('\n').map(stripTrailingCR);
  const lexical = lexicalMarkerIndexes(lines, file);
  if (lexical === undefined) return undefined;
  return {
    markers: [...markerIndexesInFile(lines, file, lexical).keys()],
    unclassifiedSource: lexical.unclassifiedSource,
  };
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
  clangTidyMarkerIndex,
  commentPrefixesFor,
  escapeFence,
  fingerprintFor,
  hasInlineSuppressionMarker,
  isSourceFile,
  isTrustedTrackingIssue,
  metadataValue,
  parseHunkStart,
  legacyMarkerIndexes,
  recomputeSuppressionRecords,
  scanFullFileMarkerEvidence,
  scanFullFileMarkers,
  scanShellHereDocuments,
  splitPhysicalLines,
  scanLexicalSourceComments,
  scanPatch,
  sonarMarkerIndex,
  trackingBody,
  usesLexicalCommentScan,
  validateFile,
};
