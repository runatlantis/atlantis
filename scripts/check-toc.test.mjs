import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

import { generateToc } from './check-toc.mjs';

const SCRIPT = fileURLToPath(new URL('./check-toc.mjs', import.meta.url));
const doc = (body, stale = '') => `# Title\n\n<!-- toc -->\n${stale}\n<!-- tocstop -->\n\n${body}\n`;
const tocOf = (md) => md.split('<!-- toc -->')[1].split('<!-- tocstop -->')[0].trim().split('\n');

test('lists headings after the markers, indented relative to the shallowest', () => {
  assert.deepEqual(tocOf(generateToc(doc('# A\n## B\n### C\n# D'))), [
    '- [A](#a)',
    '  - [B](#b)',
    '    - [C](#c)',
    '- [D](#d)',
  ]);
  assert.deepEqual(tocOf(generateToc(doc('## A\n#### B\n## C'))), [
    '- [A](#a)',
    '    - [B](#b)',
    '- [C](#c)',
  ]);
});

test('does not list the title or headings before the markers', () => {
  const out = generateToc(doc('# Only'));
  assert.deepEqual(tocOf(out), ['- [Only](#only)']);
});

test('builds GitHub-style anchors', () => {
  const toc = tocOf(
    generateToc(doc('# Hello, World!\n# What is this?\n# a/b & c\n# my_var name\n# 1. Intro\n# Café résumé\n# 日本語')),
  );
  assert.deepEqual(
    toc.map((l) => l.split('(')[1].slice(0, -1)),
    ['#hello-world', '#what-is-this', '#ab--c', '#my_var-name', '#1-intro', '#café-résumé', '#日本語'],
  );
});

test('numbers duplicate anchors, including ones before the markers', () => {
  assert.deepEqual(
    tocOf(generateToc(doc('# Foo\n# Foo\n## Foo').replace('# Title', '# Foo'))).map((l) => l.split('(')[1]),
    ['#foo-1)', '#foo-2)', '#foo-3)'],
  );
});

test('strips a closing sequence but keeps a # that belongs to the title', () => {
  assert.deepEqual(tocOf(generateToc(doc('# Closed ##\n# Learning C#\n# F# and C#'))), [
    '- [Closed](#closed)',
    '- [Learning C#](#learning-c)',
    '- [F# and C#](#f-and-c)',
  ]);
});

test('ignores headings inside fenced code blocks', () => {
  const body = '# Real\n```sh\n# comment\n```\n~~~\n# also comment\n~~~\n# After';
  assert.deepEqual(tocOf(generateToc(doc(body))), ['- [Real](#real)', '- [After](#after)']);
});

test('keeps code and emphasis in the text but not in the anchor, and unwraps links', () => {
  assert.deepEqual(tocOf(generateToc(doc('# Use `foo` here\n# **bold** x\n# [link](http://x.y) text'))), [
    '- [Use `foo` here](#use-foo-here)',
    '- [**bold** x](#bold-x)',
    '- [link text](#link-text)',
  ]);
});

test('is idempotent and replaces a stale TOC', () => {
  const once = generateToc(doc('# A\n# B', '- [Old](#old)\n'));
  assert.deepEqual(tocOf(once), ['- [A](#a)', '- [B](#b)']);
  assert.equal(generateToc(once), once);
});

test('produces an empty TOC when there are no headings', () => {
  assert.equal(generateToc(doc('just text')), doc('just text'));
});

test('preserves CRLF line endings', () => {
  const crlf = doc('# A').replace(/\n/g, '\r\n');
  const out = generateToc(crlf);
  assert.ok(!/(?<!\r)\n/.test(out), 'every newline is CRLF');
  assert.deepEqual(tocOf(out.replace(/\r/g, '')), ['- [A](#a)']);
});

test('throws when markers are missing or reversed', () => {
  assert.throws(() => generateToc('# A\n'), /markers/);
  assert.throws(() => generateToc('<!-- tocstop -->\n<!-- toc -->\n'), /markers/);
});

test('cli exits 0 when current, 1 when stale, 2 on bad input, and --write fixes it', () => {
  const dir = mkdtempSync(path.join(tmpdir(), 'check-toc-'));
  try {
    const file = path.join(dir, 'doc.md');
    const run = (...args) => spawnSync(process.execPath, [SCRIPT, ...args], { encoding: 'utf8' });

    writeFileSync(file, generateToc(doc('# A')));
    assert.equal(run(file).status, 0);

    writeFileSync(file, doc('# A', '- [Old](#old)\n'));
    const stale = run(file);
    assert.equal(stale.status, 1);
    assert.match(stale.stderr, /out of date/);
    assert.equal(readFileSync(file, 'utf8'), doc('# A', '- [Old](#old)\n'), 'check mode never writes');

    assert.equal(run('--write', file).status, 0);
    assert.equal(run(file).status, 0);

    assert.equal(run().status, 2);
    writeFileSync(file, '# no markers\n');
    assert.equal(run(file).status, 2);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('the repository CONTRIBUTING.md table of contents is current', () => {
  const file = fileURLToPath(new URL('../CONTRIBUTING.md', import.meta.url));
  const current = readFileSync(file, 'utf8');
  assert.equal(generateToc(current), current);
  execFileSync(process.execPath, [SCRIPT, file]);
});
