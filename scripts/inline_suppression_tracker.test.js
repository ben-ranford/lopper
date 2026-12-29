'use strict';

const assert = require('node:assert/strict');
const { Readable } = require('node:stream');
const { readFileSync } = require('node:fs');
const { execFileSync, spawnSync } = require('node:child_process');
const test = require('node:test');
const shellDialectBoundaryCases = require('./testdata/shell_dialect_boundaries.json');
const shellArrayBoundaryCases = require('./testdata/shell_array_boundaries.json');

const trackInlineSuppressions = require('./inline_suppression_tracker.js');
const { testables } = trackInlineSuppressions;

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
    ["value=$(choose() case choice in\n", "choice)#", "printf selected;; esac; choose)\n", true],
    ["value=$(choose \t( ) case choice in\n", "choice)#", "printf selected;; esac; choose)\n", true],
    ["value=$(choose ()\ncase choice in\n", "choice)#", "printf selected;; esac; choose)\n", true],
    ["", "value=$(choose() case choice in choice) printf selected;; esac; choose)#", "", false],
    ["value=$(case x in first) case y in inside) :;; esac;;\n", "x)#", "printf selected;; esac)\n", true],
    ["value=$(case x in (first) case y in (inside) :;; esac;;\n", "(x)#", "printf selected;; esac)\n", true],
    ["value=$(case x in first) case y in middle) case z in inner) :;; esac;; esac;;\n", "x)#", "printf selected;; esac)\n", true],
    ["value=$(case x in first) (case y in inner) :;; esac);;\n", "x)#", "printf selected;; esac)\n", true],
    ["value=$(case x in x) case y in\n", "y)#", "printf selected;; esac;; esac)\n", true],
    ["", "value=$(case x in x) case y in y) printf selected;; esac;; other) :;; esac)#", "", false],
    ["value=$(time case choice in\n", "choice)#", "printf selected;; esac)\n", true, "build.zsh"],
    ["value=$( ( time case choice in\n", "(choice)#", "printf selected;; esac ) )\n", true, "build.ksh"],
    ["value=$(:; time -p case choice in\n", "(choice)#", "printf selected;; esac)\n", true, "build.bash"],
    ["value=$(time \\\n -p case choice in\n", "(choice)#", "printf selected;; esac)\n", true, "build.sh"],
    ["", "value=$(time -p case x in literal)#", "", false, "build.zsh"],
    ["", "value=$(command time printf %s case)#", "", false, "build.bash"],
    ["", "value=$(\"time\" printf %s case)#", "", false, "build.sh"],
    ["", "value=$(time case x in x) :;; esac)#", "", false, "build.zsh"],
    ["", "value=$(printf %s \"time\" \"-p\" case)#", "", false, "build.bash"],
    ...[...shellDialectBoundaryCases, ...shellArrayBoundaryCases].map(({ prefix, target, suffix, wantComment, file }) =>
      [prefix, target, suffix, wantComment, file]),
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
  for (const [prefix, target, suffix, wantComment, file = 'build.sh'] of cases) {
    const line = target + marker;
    const lineNumber = prefix.split('\n').length;
    const harness = makeHarness({
      files: [{ filename: file, status: 'modified', patch: `@@ -${lineNumber} +${lineNumber} @@\n-old\n+${line}\n` }],
      fullFileContents: { [file]: `${prefix}${line}\n${suffix}` },
    });
    await trackInlineSuppressions(harness.args);
    assert.equal(harness.calls.created.length, Number(wantComment), `${prefix}${line}`);
    if (wantComment) {
      const body = harness.calls.created[0].body;
      assert.ok(body.includes(`Location: \`${file}:${lineNumber}\``));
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

const nestedCaseMarker = '#no' + 'lint';
const nestedCaseSubstitution = '$(\ncase b in\na)\ncase b in\nb) :;;\nesac\n;;\n' +
  'b) printf hello; ' + nestedCaseMarker + '\n;;\nesac\n)\n';

test('here-document classification follows ordinary Bash data and command substitution', () => {
  const marker = '#no' + 'lint';
  // Paired case arms also parse inside command substitutions in macOS Bash 3.2.
  const pairedCase = nestedCaseSubstitution.replace(/^(?=[ab]\))/gm, '(');
  const cases = [
    [`cat <<END\n${pairedCase}END\n`, 'hello\n', [9]],
    [`cat <<END\n$(\nchoose() { case b in\n(a) :;;\n(b) printf hello; ${marker}\n;;\nesac; }\nchoose\n)\nEND\n`, 'hello\n', [5]],
    [`cat <<'END'\n${pairedCase}END\n`, pairedCase, []],
    [`cat <<'DOC'\ntext;${marker}\nraw ' "\nDOC\n:${' '}${marker}\n`, `text;${marker}\nraw ' "\n`, [5]],
    [`cat <<DOC\ntext;${marker}\n$(\nprintf sub; ${marker}\n)\nDOC\n`, `text;${marker}\nsub\n`, [4]],
    [`cat <<DOC\n$(\nprintf sub; # explanation ${marker}\n)\nDOC\n`, "sub\n", [3]],
    [`cat <<OUTER\n$(\ncat <<'INNER'\nnested;${marker}\nINNER\nprintf done; ${marker}\n)\nOUTER\n`, `nested;${marker}\ndone\n`, [6]],
    [`cat <<D'O'C <<-END\nignored;${marker}\nDOC\n\tkept;${marker}\n\tEND\n`, `kept;${marker}\n`, []],
    [`value="$(\ncat <<"END TEXT"\nquoted;${marker}\nEND TEXT\n)"\nprintf '%s\\n' "$value"\n`, `quoted;${marker}\n`, []],
    [`cat <<END\nliteral;${marker}\nE\\\nND\nprintf '%s\\n' after\n`, `literal;${marker}\nafter\n`, []],
    [`cat <<''\nliteral;${marker}\n\nprintf '%s\\n' after\n`, `literal;${marker}\nafter\n`, []],
    [`(\ncat <<END\nsubshell;${marker}\nEND\n)\n(((2 << 1)))${marker}\n: ${marker}\n`, `subshell;${marker}\n`, [6, 7]],
    [`cat <<< 'literal;${marker}'\nprintf '%s\\n' "$((2 << 1))"\n: ${marker}\n`, `literal;${marker}\n4\n`, [3]],
  ];
  for (const [source, stdout, locations] of cases) {
    assert.equal(execFileSync('bash', ['--noprofile', '--norc'], {
      input: source, encoding: 'utf8', env: { ...process.env, BASH_ENV: '', ENV: '' },
    }), stdout, source);
    assert.deepEqual(testables.scanFullFileMarkers(source, 'build.sh'), locations, source);
  }
});

test('split here operators keep source rows without changing a continued input redirect', () => {
  const run = (source) => execFileSync('bash', ['--noprofile', '--norc'], {
    input: source, encoding: 'utf8', env: { ...process.env, BASH_ENV: '', ENV: '' },
  });
  const marker = '#no' + 'lint';
  const continued = '\\';
  const source = ['cat <' + continued, '<OUT', "cat <<':'", 'OUT',
    'printf ready; # ordinary comment', ':', ''].join('\n');
  const extraContinuation = source.replace('<OUT', continued + '\n<OUT');
  assert.equal(run(source), "cat <<':'\nready");
  assert.equal(run(extraContinuation), "cat <<':'\nready");
  assert.deepEqual(testables.scanFullFileMarkers(source.replace('# ordinary comment', marker), 'build.sh'), [5]);
  assert.deepEqual(testables.scanFullFileMarkers(extraContinuation.replace('# ordinary comment', marker), 'build.sh'), [6]);

  const ordinary = ['cat <' + continued, '/dev/null', "cat <<'DATA'", 'literal; # ordinary comment',
    'DATA', ': # final comment', ''].join('\n');
  assert.equal(run(ordinary), 'literal; # ordinary comment\n');
  const ordinaryMarkers = ordinary.replace('# ordinary comment', marker).replace('# final comment', marker);
  assert.deepEqual(testables.scanFullFileMarkers(ordinaryMarkers, 'build.sh'), [6]);
});

test('keyword function heredocs keep evidence and ordinary data controls', () => {
  const run = (source) => execFileSync('bash', ['--noprofile', '--norc'], {
    input: source, encoding: 'utf8', env: { ...process.env, BASH_ENV: '', ENV: '' },
  });
  const marker = '#no' + 'lint';
  const render = '$(\nfunction render { case b in\n(a) :;;\n(b) printf ready; # ordinary comment\n;;\nesac; }; render\n)\n';
  const literal = 'function render { :; } # ordinary comment\n';
  for (const [source, stdout, rows] of [
    ['cat <<END\n' + render + 'END\n', 'ready\n', [5]],
    ["cat <<'END'\n" + render + 'END\n', render, []],
    ['cat <<END\n' + literal + 'END\n', literal, []],
    ["cat <<END\n$(printf '%s' function)\n" + literal + 'END\n', 'function\n' + literal, []],
    ['cat <<END\n' + render.replace('function render', 'render()') + 'END\n', 'ready\n', [5]],
  ]) {
    assert.equal(run(source), stdout);
    assert.deepEqual(testables.scanFullFileMarkers(source.replace('# ordinary comment', marker), 'build.sh'), rows);
  }
});

test('coprocess commands in expanding here-documents keep prior evidence', () => {
  const expanding = (text) => ['cat <<END', text, 'END'].join('\n');
  const quoted = (text) => ["cat <<'END'", text, 'END'].join('\n');
  for (const command of [
    'coproc REPORT { printf ready; }; wait',
    'coproc printf ready; wait',
    'time -p coproc printf ready; wait',
  ]) {
    const expansion = '$(' + command + ')';
    const expected = [
      [expanding(expansion), true],
      [quoted(expansion), false],
      [command + '\n' + expanding('ordinary data'), false],
    ];
    for (const [source, incomplete] of expected) {
      assert.equal(testables.scanShellHereDocuments(source.split('\n')).incomplete, incomplete, source);
    }
  }
  for (const word of ['$(printf "%s" coproc)', 'coproc is an ordinary word']) {
    assert.equal(testables.scanShellHereDocuments(expanding(word).split('\n')).incomplete, false, word);
  }
});

test('recognizes here-documents after an escaped less-than sign', () => {
  const reader = String.raw`render() { IFS= read -r value; printf '%s:%s\n' "$1" "$value"; }`;
  for (const [backslashes, body, output] of [
    [1, ['ready', 'END'], '<:ready\n'],
    [2, [], '\\:END\n'],
    [3, ['ready', 'END'], '\\<:ready\n'],
  ]) {
    const lines = [reader, `render ${'\\'.repeat(backslashes)}<<<END`, ...body, ''];
    const source = lines.join('\n');
    assert.equal(execFileSync('bash', ['--noprofile', '--norc'], {
      input: source, encoding: 'utf8', env: { ...process.env, BASH_ENV: '', ENV: '' },
    }), output, source);
    const layout = testables.scanShellHereDocuments(lines);
    assert.equal(layout.incomplete, false, source);
    assert.deepEqual([...layout.payload], body.length ? [[2, 'ambiguous'], [3, 'delimiter']] : [], source);
  }
});

test('assignments with array-index shifts leave here-document layout unverified', () => {
  for (const assignment of [
    'values[1 << true ]=ready',
    'values[1\n << true ]+=ready',
    'values' + '\\' + '\n[1 << true ]=ready',
  ]) {
    const source = "true=2\n" + assignment + "\nprintf '%s\\n' \"${values[4]}\"\ntrue\n";
    assert.equal(execFileSync('bash', ['--noprofile', '--norc'], {
      input: source, encoding: 'utf8', env: { ...process.env, BASH_ENV: '', ENV: '' },
    }), 'ready\n', assignment);
    const layout = testables.scanShellHereDocuments(source.split('\n'));
    assert.equal(layout.incomplete, true, assignment);
    assert.equal(layout.payload.size, 0, assignment);
  }

  const control = 'values[4]=ready\ncat sample[0-9] <<END\ncaption\nEND\n';
  const layout = testables.scanShellHereDocuments(control.split('\n'));
  assert.equal(layout.incomplete, false);
  assert.deepEqual([...layout.payload], [[2, 'ambiguous'], [3, 'delimiter']]);
});

test('legacy Bash shifts keep comments and allow real following heredocs', () => {
  const run = (source) => execFileSync('bash', ['--noprofile', '--norc'], {
    input: source, encoding: 'utf8', env: { ...process.env, BASH_ENV: '', ENV: '' },
  });
  const marker = '#no' + 'lint';
  const shell = "printf '%s\\n' $[3 << true ]\nprintf ready; # ordinary comment\ntrue\n";
  assert.equal(run(shell), '3\nready');
  assert.deepEqual(testables.scanFullFileMarkers(shell.replace('# ordinary comment', marker), 'build.sh'), [2]);

  const controls = "numbers=(2); cat <<END\n$[numbers[0] << 1]\ndata; # ordinary comment\nEND\n: # final comment\n";
  assert.equal(run(controls), '4\ndata; # ordinary comment\n');
  const withMarkers = controls.replace('# ordinary comment', marker).replace('# final comment', marker);
  assert.deepEqual(testables.scanFullFileMarkers(withMarkers, 'build.sh'), [5]);
});

test('continued here-document bodies retain potential comments at their physical locations', () => {
  const marker = '#no' + 'lint';
  const executable = 'cat <<END\n$\\\n(\nprintf hello; ' + marker + '\n)\nEND\n: ' + marker + '\n';
  const quoted = "cat <<'END'\n$\\\ntext; " + marker + '\nEND\n';
  const paired = 'cat <<END\nword\\\\\ntext; ' + marker + '\nEND\n';
  const delimiter = 'cat <<END\ntext; ' + marker + '\nE\\\nND\n';
  const literal = 'cat <<END\nhello\\\nworld; ' + marker + '\nEND\n';
  const nested = 'cat <<OUTER\n$\\\n(\ncat <<\'INNER\'\nleft\\\nright; ' + marker +
    '\nINNER\nprintf hel\\\nlo; ' + marker + '\n)\nOUTER\n';
  for (const [source, stdout, locations] of [
    [executable, 'hello\n', [4, 7]],
    [quoted, '$\\\ntext; ' + marker + '\n', []],
    [paired, 'word\\\ntext; ' + marker + '\n', []],
    [delimiter, 'text; ' + marker + '\n', []],
    [literal, 'helloworld; ' + marker + '\n', []],
    [nested, 'leftright; ' + marker + '\nhello\n', [9]],
  ]) {
    assert.equal(execFileSync('bash', ['--noprofile', '--norc'], {
      input: source, encoding: 'utf8', env: { ...process.env, BASH_ENV: '', ENV: '' },
    }), stdout, source);
    assert.deepEqual(testables.scanFullFileMarkers(source, 'build.sh'), locations, source);
  }
});

test('here-document tracker keeps original metadata and exact hunk line', async () => {
  const bodyLine = 'raw;#no' + 'lint';
  const comment = 'printf sub;#no' + 'lint rationale=temporary parser mismatch; owner=@security; remove-when=parser fixed';
  const source = `cat <<END\nunchanged\n${bodyLine}\n$(\n${comment}\n)\nEND\n`;
  const patch = `@@ -3 +3 @@\n-old-data\n+${bodyLine}\n@@ -5 +5 @@\n-old-command\n+${comment}\n`;
  const harness = makeHarness({
    files: [{ filename: 'build.sh', status: 'modified', patch }],
    fullFileContents: { 'build.sh': source },
  });
  await trackInlineSuppressions(harness.args);
  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Location: `build.sh:5`/);
  assert.ok(harness.calls.created[0].body.includes(comment));
  assert.match(harness.calls.created[0].body, /Owner: @security/);
});

test('here-document tracker records the later outer case arm from a changed patch', async () => {
  const literal = 'b) printf hello; ' + nestedCaseMarker;
  const comment = literal + ' rationale=temporary parser mismatch; owner=@security; remove-when=parser fixed';
  const source = `cat <<END\n${nestedCaseSubstitution.replace(literal, comment)}END\n` +
    `cat <<'TEXT'\n${nestedCaseSubstitution}TEXT\n`;
  const patch = `@@ -9 +9 @@\n-old command\n+${comment}\n@@ -22 +22 @@\n-old data\n+${literal}\n`;
  const harness = makeHarness({
    files: [{ filename: 'build.sh', status: 'modified', patch }],
    fullFileContents: { 'build.sh': source },
  });
  await trackInlineSuppressions(harness.args);
  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Location: `build.sh:9`/);
  assert.ok(harness.calls.created[0].body.includes(comment));
});

test('here-document bodies begin at the newline of their owning command', () => {
  const marker = '#no' + 'lint';
  const reviewSource = 'cat <<END "$(\nprintf /dev/null; ' + marker + '\n)"\ndata\nEND\n';
  const markedBody = reviewSource.replace('data\n', 'data; ' + marker + '\n');
  const nested = `cat <<OUTER "$(cat <<'INNER' >/dev/null\ninner; ` + marker +
    '\nINNER\nprintf /dev/null; ' + marker + '\n)"\nouter; ' + marker + '\nOUTER\n';
  for (const [source, locations] of [[reviewSource, [2]], [markedBody, [2]], [nested, [4]]]) {
    assert.equal(execFileSync('bash', ['--noprofile', '--norc'], {
      input: source, encoding: 'utf8', env: { ...process.env, BASH_ENV: '', ENV: '' },
    }), '', source);
    assert.deepEqual(testables.scanFullFileMarkers(source, 'build.sh'), locations, source);
  }
});

test('case terminators and extended patterns retain physical comments in a here-document', () => {
  const marker = '#no' + 'lint';
  const laterArm = `(b) printf hello; ${marker}\n;;\nesac\n)\nEND\n`;
  const env = { ...process.env, BASH_ENV: '', ENV: '', LC_ALL: 'C' };
  const bashMajor = Number(execFileSync('bash', ['--noprofile', '--norc', '-c', 'echo "${BASH_VERSINFO[0]}"'], { env }));
  const examples = [
    [`cat <<END\n$(\ncase a in\n(a) : ;&\n${laterArm}`, 5, false, true],
    [`cat <<END\n$(\ncase b in\n(b) : ;;&\n${laterArm}`, 5, false, true],
    [`shopt -s extglob\ncat <<END\n$(\ncase b in\n(@(a|c)) :;;\n${laterArm}`, 6, true],
    [`cat <<END\n$(\ntime case b in\n(a) :;;\n${laterArm}`, 5, true],
    [`cat <<END\n$(\ntime -p case b in\n(a) :;;\n${laterArm}`, 5, true],
    ['cat <<END\n$(\ntime ' + '\\' + `\n -p case b in\n(a) :;;\n${laterArm}`, 6, true],
    [`cat <<END\n$(\ntime printf hello; ${marker}\n)\nEND\n`, 3, false],
  ];
  for (const [source, line, incomplete, needsFallthrough] of examples) {
    const native = spawnSync('bash', ['--noprofile', '--norc'], { input: source, encoding: 'utf8', env });
    assert.equal(native.status, 0, native.stderr);
    if (needsFallthrough && bashMajor < 4) {
      assert.match(native.stderr, /syntax error near unexpected token .&/);
      assert.equal(native.stdout, '\n');
    } else {
      assert.equal(native.stdout, 'hello\n', native.stderr);
    }
    assert.deepEqual(testables.scanFullFileMarkers(source, 'build.sh'), [line]);
    assert.equal(testables.scanShellHereDocuments(testables.splitPhysicalLines(source)).incomplete, incomplete);
    assert.deepEqual(testables.scanFullFileMarkers(source.replace('cat <<END', "cat <<'END'"), 'build.sh'), []);
  }
});

test('process substitutions cannot authorize heredoc masking, unlike known subshell groups', () => {
  const marker = '#no' + 'lint';
  const start = 'cat <<END\n$(\n';
  const pattern = 'case b in\n(a) :;;\n';
  const close = '\n;;\nesac\n)\n';
  const cases = [
    [start + 'cat <(\n' + pattern + `(b) printf hello; ${marker}` + close + ')\nEND\n', true],
    [start + 'printf hello > >(\n' + pattern + `(b) cat; ${marker}` + close + 'wait\n)\nEND\n', true],
    [start + '(\n' + pattern + `(b) printf hello; ${marker}` + close + ')\nEND\n', false],
  ];
  for (const [source, incomplete] of cases) {
    assert.equal(execFileSync('bash', ['--noprofile', '--norc'], {
      input: source, encoding: 'utf8', env: { ...process.env, BASH_ENV: '', ENV: '' },
    }), 'hello\n');
    assert.deepEqual(testables.scanFullFileMarkers(source, 'build.sh'), [6]);
    assert.equal(testables.scanShellHereDocuments(testables.splitPhysicalLines(source)).incomplete, incomplete);
  }
  const literal = 'cat <<END\nordinary <(data); ' + marker + '\nEND\n';
  assert.deepEqual(testables.scanFullFileMarkers(literal, 'build.sh'), []);
});

test('here-document tracker distinguishes the argument comment from the moved body', async () => {
  const marker = '#no' + 'lint';
  const comment = 'printf /dev/null; ' + marker + ' rationale=temporary parser mismatch; owner=@security; remove-when=parser fixed';
  const literal = 'data; ' + marker;
  const source = `cat <<END "$(\n${comment}\n)"\n${literal}\nEND\n`;
  const patch = `@@ -2 +2 @@\n-old command\n+${comment}\n@@ -4 +4 @@\n-old data\n+${literal}\n`;
  const harness = makeHarness({
    files: [{ filename: 'build.sh', status: 'modified', patch }],
    fullFileContents: { 'build.sh': source },
  });
  await trackInlineSuppressions(harness.args);
  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Location: `build.sh:2`/);
  assert.ok(harness.calls.created[0].body.includes(comment));
});

test('joined executable comments retain each physical here-document fragment', () => {
  const marker = '#no' + 'lint';
  const source = ['cat <<END', '$(', 'printf hello; # explanation ' + '\\', marker, ')', 'END', ''].join('\n');
  assert.deepEqual(testables.scanFullFileMarkers(source, 'build.sh'), [4]);
});

test('an unsupported here-document delimiter cannot authorize later data masking', () => {
  const marker = '#no' + 'lint';
  const source = "cat <<$'OUT'\ncat <<':'\nOUT\nprintf hello; " + marker + '\n:\n';
  assert.deepEqual(testables.scanFullFileMarkers(source, 'build.sh'), [4]);
  assert.equal(testables.scanShellHereDocuments(testables.splitPhysicalLines(source)).incomplete, true);
});

test('incomplete heredocs never make unverified suffix input inert', () => {
  const marker = ':;#no' + 'lint';
  for (const opener of ["cat <<'END'", "cat <<''"]) {
    const source = `${opener}\n${marker}\n`;
    assert.deepEqual(testables.scanFullFileMarkers(source, 'build.sh'), [2]);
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

test('keeps a Ruby command literal opaque when its opener is outside the diff', async () => {
  const marker = '# ' + 'no' + 'qa rationale=verify fixture classification; owner=@test-fixture; remove-when=fixture ends';
  const fullFile = [
    'run = false', 'if run', '  payload = `ordinary text', '  more text',
    '  more text', '  more text', '  more text', '  ' + marker, '  literal end`',
    'end', marker, '',
  ].join('\n');
  const patch = [
    '@@ -8,4 +8,4 @@',
    '-  replace text', '+  ' + marker, '   literal end`', ' end',
    '-# replace outside', '+' + marker, '',
  ].join('\n');
  const harness = makeHarness({
    files: [{ filename: 'command.rb', status: 'modified', patch }],
    fullFileContents: { 'command.rb': fullFile },
  });

  await trackInlineSuppressions(harness.args);

  assert.equal(harness.calls.created.length, 1);
  assert.match(harness.calls.created[0].body, /Location: `command\.rb:11`/);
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

test('generated native detector fits the unchanged complete patchless evidence boundary', async () => {
  const filename = 'scripts/inline_suppression_tracker.js';
  const bytes = readFileSync(require.resolve('./inline_suppression_tracker.js'));
  assert.ok(bytes.length <= 512 * 1024);
  const harness = makeVerifiedPatchlessHarness({ bytes,
    files: [{ filename, status: 'modified', sha: patchlessBlobSHA }],
    contents: { path: filename },
  });
  await trackInlineSuppressions(harness.args);
  assert.deepEqual(harness.reads, [{ path: filename, ref: patchlessHeadSHA }, { sha: patchlessBlobSHA }]);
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

test('TypeScript function names and ordinary arithmetic preserve the following comment span', () => {
  const lines = [
    'function await() { return 24; }',
    'Object.defineProperty(await, "valueOf", { value: await });',
    'const perItem: number = +await / 3; // units per item',
    'const label = "five / six"; // keep the label as written',
  ];
  const content = lines.join('\n');
  const comments = [];
  testables.scanLexicalSourceComments(content, 'fixture.ts', ({ index, end, line, column }) => {
    comments.push({ line, column, text: content.slice(index, end) });
  });
  assert.deepEqual(comments, [
    { line: 3, column: lines[2].indexOf('//'), text: '// units per item' },
    { line: 4, column: lines[3].indexOf('//'), text: '// keep the label as written' },
  ]);
});

test('Ruby command percent argument retains only its native trailing comment', async () => {
  const filename = 'ruby-command-percent-with-text.rb';
  const marker = '# ' + 'no' + 'qa rationale=verify fixture classification; owner=@fixture; remove-when=fixture ends';
  const rows = ['def accept(text); text; end', 'payload = accept %q!ordinary opening words',
    marker, 'ordinary closing words', '!; ' + marker];
  const source = rows.join('\n') + '\n';
  const patch = [`@@ -0,0 +1,${rows.length} @@`, ...rows.map(row => `+${row}`)].join('\n') + '\n';
  const records = new Map();
  const data = { type: 'file', encoding: 'base64', content: Buffer.from(source).toString('base64') };
  const github = { rest: { repos: { getContent: async () => ({ data }) } } };
  await testables.scanPatch(records, { github, file: filename, patch, context: { repo: { owner: 'octo', repo: 'lopper' } }, headSHA: 'a'.repeat(40) });
  assert.deepEqual([...records.values()].map(({ line, owner }) => [line, owner]), [[5, '@fixture']]);
  assert.deepEqual(testables.scanFullFileMarkers(source, filename), [5]);
  const output = [];
  await trackInlineSuppressions.scanLocalDiffBundle(Readable.from([`\u0001${filename}\n${source}`]), `+++ b/${filename}\n${patch}`, {
    write: record => output.push(record.split('\0')),
  });
  assert.deepEqual(output, [[filename, '5', rows[4], marker, '']]);
  const queue = require('./queue_me_suppressions.js').testables;
  assert.deepEqual(queue.scanFile({ path: filename, mode: '100644', body: Buffer.from(source) }).map(({ line }) => line), [5]);
});

test('Ruby supplemental command percent proof requires classified lexical context', () => {
  const literal = ['%q!plain text', 'second row', '!'].join('\n');
  const command = `text = identity ${literal};`;
  const cases = [
    [command, [literal]],
    [`command = %x(plain words)\n${command}`, []],
    [`identity %(plain words)\n${command}`, []],
    [`quotient = 8 % 3\nother = 8%3\n${command}`, [literal]],
    [`command = %x(plain words)\ntext = ${literal};`, [literal]],
    [`quotient = 8 / 2\n${command}`, []],
    [`note = "ordinary text / ordinary text"\n${command}`, [literal]],
    [`consume \`printf text\`\n${command}`, []],
    [`note = \`printf text\`\n${command}`, [literal]],
    [`consume \`printf text\`\ntext = ${literal};`, []],
    [`quotient = 8 / 2\ntext = ${literal};`, [literal]],
  ];
  for (const [source, expected] of cases) {
    const data = [];
    testables.scanLexicalSourceComments(source, 'fixture.rb', () => {}, (start, end) => {
      data.push(source.slice(start, end));
    });
    assert.deepEqual(data, expected, source);
  }
});

test('C and C++ treat their respective quoted text as data', () => {
  const c = [
    '#define R',
    'const char *start = R"tag(begin"; // starts the message',
    'const char *end = "end)tag"; // ends the message',
  ].join('\n');
  const cpp = [
    'const char *message = R"tag(begin "',
    'some text // part of the message',
    'end)tag"; // ends the message',
  ].join('\n');
  for (const [path, text, expected] of [
    ['fixture.c', c, ['// starts the message', '// ends the message']],
    ['fixture.cpp', cpp, ['// ends the message']],
  ]) {
    const comments = [];
    testables.scanLexicalSourceComments(text, path, ({ index, end }) => comments.push(text.slice(index, end)));
    assert.deepEqual(comments, expected);
  }
});

test('preserves possible comments in an ambiguous TypeScript index expression', () => {
  for (const dividend of ['total!', 'total satisfies Amount<number>']) {
    for (const comment of ['// closing bracket ] / per day\n', '/* per day ] / */']) {
      const source = `const mean = ${dividend} / counts[ ${comment} day];`;
      const covered = testables.scanLexicalSourceComments(source, 'sample.ts', () => {});
      assert.equal(covered, source.indexOf('/ counts'));
    }
  }
  const assignment = 'const slashes = /[//]/g;';
  assert.equal(testables.scanLexicalSourceComments(assignment, 'sample.ts', () => {}), assignment.length);
});

test('continues scanning after regular expressions in unambiguous operand positions', () => {
  const expressions = [
    'function count() { return /[//]/g; }',
    'function fail() { throw /[//]/g; }',
    'file.match(/[/*]/g);',
    'file.match(/[a-z]/g, /[/*]/g);',
    'const formats = [/[/*]/g];',
  ];
  for (const path of ['sample.js', 'sample.ts']) {
    for (const expression of expressions) {
      const source = expression + '\n// Count separators.';
      const comments = [];
      const covered = testables.scanLexicalSourceComments(source, path, ({ index }) => comments.push(index));
      assert.equal(covered, source.length);
      assert.deepEqual(comments, [expression.length + 1]);
    }
  }
});

test('preserves prior evidence when a tentative regex crosses quoted source', () => {
  for (const label of ['"left/right"', "'left/right'", '`left/right`']) {
    const source = `const total = 24;\nconst split = total! / 2; const label = ${label};\n// Calculated split.\n`;
    const expectedTail = source.slice(source.indexOf('/ 2'));
    assert.deepEqual(testables.scanFullFileMarkerEvidence(source, 'sample.ts'), {
      markers: [], unclassifiedSource: expectedTail,
    });
  }
  const confirmed = [
    'function quotes() { return /["\'`]/g; }',
    'if (ready) /["\'`]/g.test("example");',
  ];
  for (const expression of confirmed) {
    const source = expression + '\n// Quote characters.\n';
    assert.deepEqual(testables.scanFullFileMarkerEvidence(source, 'sample.ts'), {
      markers: [], unclassifiedSource: '',
    });
  }
});
