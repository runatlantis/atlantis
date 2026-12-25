#!/usr/bin/env node
// Generates or verifies the table of contents of a markdown file.
//
// The TOC lives between `<!-- toc -->` and `<!-- tocstop -->`. Every heading
// after the closing marker is listed, indented relative to the shallowest one,
// and linked with the anchor GitHub generates for it. This replaces the
// unmaintained `markdown-toc` package with no dependencies.
//
// Rules: skip fenced code blocks; strip an ATX closing sequence (`## Foo ##`)
// but keep a `#` that is part of the title (`# C#`); number duplicate anchors
// the way GitHub does (`foo`, `foo-1`, `foo-2`); preserve the file's line
// endings.
//
// Usage:
//   node scripts/check-toc.mjs <file.md>           exit 1 if the TOC is stale
//   node scripts/check-toc.mjs --write <file.md>   rewrite the TOC in place

import { readFileSync, writeFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

export const START = '<!-- toc -->';
export const STOP = '<!-- tocstop -->';

const FENCE_RE = /^\s{0,3}(`{3,}|~{3,})/;
const HEADING_RE = /^ {0,3}(#{1,6})[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$/;

// GitHub anchor: lowercase, drop everything except letters, numbers, `_`, `-`
// and spaces, then turn each space into `-`.
const slugify = (text) =>
  text
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\p{M}_\- ]/gu, '')
    .replace(/ /g, '-');

// A TOC entry is itself a link, so unwrap links in the heading text.
const unwrapLinks = (text) => text.replace(/\[([^\]]*)\]\([^)]*\)/g, '$1');

// Text GitHub derives the anchor from: no links, code or emphasis markers.
const plainText = (text) => unwrapLinks(text).replace(/[`*]/g, '').trim();

/**
 * Returns the markdown with its TOC regenerated.
 * Throws if the TOC markers are missing or out of order.
 */
export function generateToc(markdown) {
  const eol = markdown.includes('\r\n') ? '\r\n' : '\n';
  const lines = markdown.split(/\r?\n/);
  const start = lines.findIndex((l) => l.trim() === START);
  const stop = lines.findIndex((l) => l.trim() === STOP);
  if (start === -1 || stop === -1 || stop < start) {
    throw new Error(`missing or misordered ${START} and ${STOP} markers`);
  }

  const seen = new Map();
  const headings = [];
  let fence = null;
  lines.forEach((line, i) => {
    const f = line.match(FENCE_RE);
    if (f) {
      if (!fence) fence = f[1];
      else if (f[1][0] === fence[0] && f[1].length >= fence.length) fence = null;
      return;
    }
    if (fence) return;
    const m = line.match(HEADING_RE);
    if (!m || !m[2]) return;
    const base = slugify(plainText(m[2]));
    const n = seen.get(base) ?? 0;
    seen.set(base, n + 1);
    if (i > stop) {
      headings.push({
        level: m[1].length,
        text: unwrapLinks(m[2]),
        anchor: n === 0 ? base : `${base}-${n}`,
      });
    }
  });

  const indentBase = Math.min(...headings.map((h) => h.level));
  const toc = headings.map((h) => `${'  '.repeat(h.level - indentBase)}- [${h.text}](#${h.anchor})`);
  const body = toc.length ? ['', ...toc, ''] : [''];
  return [...lines.slice(0, start + 1), ...body, ...lines.slice(stop)].join(eol);
}

function main(argv) {
  const write = argv.includes('--write');
  const file = argv.find((a) => !a.startsWith('--'));
  if (!file) {
    console.error('usage: check-toc.mjs [--write] <file.md>');
    return 2;
  }
  const original = readFileSync(file, 'utf8');
  let updated;
  try {
    updated = generateToc(original);
  } catch (err) {
    console.error(`${file}: ${err.message}`);
    return 2;
  }
  if (updated === original) return 0;
  if (write) {
    writeFileSync(file, updated);
    console.log(`${file}: table of contents updated`);
    return 0;
  }
  console.error(`${file}: table of contents is out of date`);
  console.error(`run: node scripts/check-toc.mjs --write ${file}`);
  return 1;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  process.exitCode = main(process.argv.slice(2));
}
