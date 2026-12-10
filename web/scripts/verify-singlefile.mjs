import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

const target = resolve(process.cwd(), 'dist/index.html');
const html = readFileSync(target, 'utf8');

const violations = [];

if (/<script\b[^>]*\bsrc\s*=/i.test(html)) {
  violations.push('Found external <script src=...> tag');
}
if (/<link\b[^>]*\brel\s*=\s*["']?(?:stylesheet|modulepreload|preload|prefetch)["']?[^>]*\bhref\s*=/i.test(html)) {
  violations.push('Found external <link> stylesheet/preload reference');
}
if (/@import\s+(?:url\()?["']?https?:\/\//i.test(html)) {
  violations.push('Found external CSS @import URL');
}
if (/url\(\s*["']?https?:\/\//i.test(html)) {
  violations.push('Found external CSS url(http...) reference');
}
if (!/<script\b[^>]*type=["']module["'][^>]*>/i.test(html) && !/<script\b[^>]*>/.test(html)) {
  violations.push('Missing inlined application script');
}
if (!/<style\b[^>]*>/i.test(html)) {
  violations.push('Missing inlined stylesheet');
}

const bytes = Buffer.byteLength(html, 'utf8');
if (violations.length > 0) {
  console.error('Single-file verification FAILED:\n - ' + violations.join('\n - '));
  process.exit(1);
}

console.log(`Single-file verification PASSED: ${target} (${(bytes / 1024).toFixed(1)} KB, zero external runtime dependencies)`);
