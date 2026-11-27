import sharp from 'sharp';
import fs from 'node:fs';
import path from 'node:path';

import { fileURLToPath } from 'node:url';
import { renderBrand } from './brand.mjs';

const out = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', 'docs', 'assets');
fs.mkdirSync(out, { recursive: true });
const bg = '#0b1118', panel = '#111c27', edge = '#263747', text = '#e4edf3', muted = '#91a6b8', mint = '#69e5bd', blue = '#6bb5ff', orange = '#ffbd72';
const font = (size, color = text, weight = '400', mono = false) => `font-family="${mono ? 'Menlo, monospace' : 'Arial, sans-serif'}" font-size="${size}" fill="${color}" font-weight="${weight}"`;
const esc = s => s.replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;');
function terminal(lines, { title = 'tokendefrag — offline estimate', subtitle = '', footer = '' } = {}) {
  const width = 1600, height = 155 + lines.length * 34 + (footer ? 55 : 0);
  const body = lines.map((line, i) => {
    const y = 132 + i * 34;
    if (typeof line === 'string') return `<text xml:space="preserve" x="52" y="${y}" ${font(20, line.startsWith('$') ? mint : text, '400', true)}>${esc(line)}</text>`;
    return `<text xml:space="preserve" x="52" y="${y}" ${font(20, line.color || text, line.bold ? '600' : '400', true)}>${esc(line.text)}</text>`;
  }).join('');
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}">
    <rect width="1600" height="${height}" rx="24" fill="${bg}"/>
    <rect x="1" y="1" width="1598" height="${height-2}" rx="23" fill="none" stroke="${edge}" stroke-width="2"/>
    <path d="M0 72H1600" stroke="${edge}"/>
    <circle cx="36" cy="36" r="7" fill="#ff7d72"/><circle cx="60" cy="36" r="7" fill="#ffbd72"/><circle cx="84" cy="36" r="7" fill="#69e5bd"/>
    <text x="124" y="43" ${font(18, muted)}>${esc(title)}</text>
    ${subtitle ? `<text x="1548" y="43" text-anchor="end" ${font(16, muted)}>${esc(subtitle)}</text>` : ''}
    ${body}
    ${footer ? `<text x="52" y="${height-25}" ${font(16, muted)}>${esc(footer)}</text>` : ''}
  </svg>`;
  return sharp(Buffer.from(svg)).png().toBuffer();
}

// The terminal image renders real CLI output, captured by `make screenshots`
// from the synthetic benchmark corpus. It never shows private sessions.
const captured = fs.readFileSync(path.join(out, 'estimate.txt'), 'utf8').trimEnd().split('\n');
const highlight = /^(TokenDefrag ·|With TokenDefrag|  Estimated saving)/;
const heading = /^(Where the|Saving grows|Largest sessions)/;
const estimateLines = ['$ tokendefrag estimate', '', ...captured.map(line => highlight.test(line)
  ? { text: line, color: mint, bold: true }
  : heading.test(line) ? { text: line, color: blue, bold: true } : line)];
fs.writeFileSync(path.join(out,'estimate.png'), await terminal(estimateLines, { subtitle: 'SYNTHETIC BENCHMARK CORPUS', footer: 'No account · no model calls · no network access · read-only transcripts' }));

// Benchmark chart from docs/assets/benchmarks.json (written by `make bench`).
const bench = JSON.parse(fs.readFileSync(path.join(out, 'benchmarks.json'), 'utf8'));
const rows = [...bench.rows, { ...bench.total, name: 'all workloads' }];
const chartWidth = 1600, rowHeight = 74, top = 150, left = 330, barMax = 1000;
const chartHeight = top + rows.length * rowHeight + 70;
const hasLightfoot = rows.some(r => r.lightfoot);
const bars = rows.map((r, i) => {
  const y = top + i * rowHeight;
  const td = Math.max(0, r.savings_percent) / 100 * barMax;
  const lf = r.lightfoot ? Math.max(0, r.lightfoot.savings_percent) / 100 * barMax : 0;
  const bold = r.name === 'all workloads';
  return `<text x="60" y="${y + 24}" ${font(21, text, bold ? '700' : '500', true)}>${esc(r.name)}</text>
    <text x="60" y="${y + 50}" ${font(15, muted)}>${r.calls.toLocaleString('en-US')} calls · $${r.before_usd.toFixed(2)} before</text>
    <rect x="${left}" y="${y + 6}" width="${Math.max(td, 3)}" height="${hasLightfoot ? 26 : 40}" rx="6" fill="${mint}"/>
    <text x="${left + Math.max(td, 3) + 14}" y="${y + 27}" ${font(19, text, '700')}>${r.savings_percent.toFixed(1)}%</text>
    ${r.lightfoot ? `<rect x="${left}" y="${y + 38}" width="${Math.max(lf, 3)}" height="16" rx="5" fill="${edge}"/>
    <text x="${left + Math.max(lf, 3) + 14}" y="${y + 52}" ${font(15, muted)}>${r.lightfoot.savings_percent.toFixed(1)}% Lightfoot</text>` : ''}`;
}).join('');
const chart = `<svg xmlns="http://www.w3.org/2000/svg" width="${chartWidth}" height="${chartHeight}" viewBox="0 0 ${chartWidth} ${chartHeight}">
<rect width="${chartWidth}" height="${chartHeight}" rx="24" fill="${bg}"/>
<text x="60" y="68" ${font(29, text, '700')}>Estimated saving by workload</text>
<text x="60" y="106" ${font(18, muted)}>Synthetic, reproducible corpus (seed ${bench.seed}) · conservative account scenario · list prices · make bench</text>
${bars}
<text x="60" y="${chartHeight - 30}" ${font(16, muted)}>Offline estimates with output and agent behaviour held unchanged, not measured bills.</text>
</svg>`;
fs.writeFileSync(path.join(out,'benchmark.png'), await sharp(Buffer.from(chart)).png().toBuffer());

await renderBrand(out, sharp);
console.log('Generated brand, concept, estimate, and benchmark graphics');
