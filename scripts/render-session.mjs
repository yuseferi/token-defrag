// Draws docs/assets/long-session.png from the measured run in long-session.json.
import sharp from 'sharp';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { colors as c, mark } from './brand.mjs';

const out = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', 'docs', 'assets');
const data = JSON.parse(fs.readFileSync(path.join(out, 'long-session.json'), 'utf8'));
const font = (size, color = c.text, weight = '400') =>
  `font-family="Arial, Helvetica, sans-serif" font-size="${size}" fill="${color}" font-weight="${weight}"`;

const W = 1600, H = 900, L = 120, R = 1130, T = 250, B = 760, max = 160000;
const n = data.without.prompts.length;
const x = step => L + step / n * (R - L), y = tokens => B - tokens / max * (B - T);
const points = side => side.prompts.flatMap((calls, i) => calls.map((tokens, j) => [x(i + (j + 1) / calls.length), y(tokens)]));
const line = p => p.map(([a, b], i) => `${i ? 'L' : 'M'}${a.toFixed(1)} ${b.toFixed(1)}`).join('');
const area = p => `${line(p)}L${p.at(-1)[0]} ${B}L${p[0][0]} ${B}Z`;
const before = points(data.without), after = points(data.with);
const end = side => Math.round(side.prompts.at(-1).at(-1) / 1000);

const grid = [0, 50000, 100000, 150000].map(v => `<path d="M${L} ${y(v)}H${R}" stroke="${c.edge}"/>
  <text x="${L - 16}" y="${y(v) + 7}" text-anchor="end" ${font(19, c.muted)}>${v / 1000}k</text>`).join('');
const breaks = data.breaks_before_steps.map(s => `<path d="M${x(s - 1)} ${T - 4}V${B}" stroke="${c.orange}" stroke-width="2" stroke-dasharray="5 8" opacity=".75"/>
  <text x="${x(s - 1)}" y="${T - 16}" text-anchor="middle" ${font(18, c.orange, '700')}>break</text>`).join('');
const stat = (top, value, label, note, color) => `<text x="1220" y="${top}" ${font(76, color, '700')}>${value}</text>
  <text x="1220" y="${top + 36}" ${font(23, c.text, '700')}>${label}</text><text x="1220" y="${top + 65}" ${font(19, c.muted)}>${note}</text>`;

const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}">
<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#102a27"/><stop offset=".5" stop-color="${c.bg}"/></linearGradient></defs>
<rect width="${W}" height="${H}" rx="28" fill="url(#g)"/>
<text x="60" y="92" ${font(54, c.text, '700')}>Take a break. <tspan fill="${c.mint}">Don’t pay for the whole chat again.</tspan></text>
<text x="60" y="140" ${font(25, c.muted)}>Tokens sent with each Claude Code request, in the same ${n}-step coding session</text>
${mark(1476, 44, 64, 'm')}
${grid}${breaks}
<path d="${area(before)}" fill="${c.red}" opacity=".12"/><path d="${area(after)}" fill="${c.mint}" opacity=".2"/>
<path d="${line(before)}" fill="none" stroke="${c.red}" stroke-width="5" stroke-linejoin="round"/>
<path d="${line(after)}" fill="none" stroke="${c.mint}" stroke-width="5" stroke-linejoin="round"/>
<text x="${R - 8}" y="${before.at(-1)[1] - 16}" text-anchor="end" ${font(22, c.red, '700')}>Without: ${end(data.without)}k</text>
<text x="${R - 8}" y="${after.at(-1)[1] - 22}" text-anchor="end" ${font(22, c.mint, '700')}>TokenDefrag: ${end(data.with)}k</text>
<text x="${L}" y="${B + 36}" ${font(19, c.muted)}>Step 1</text><text x="${R}" y="${B + 36}" text-anchor="end" ${font(19, c.muted)}>Step ${n}</text>
${stat(310, `${data.saving_percent.toFixed(0)}% less`, `Measured cost, ${data.model}`, 'Haiku costs 5x more above 100k tokens', c.mint)}
${stat(485, `${data.sonnet_saving_percent.toFixed(0)}% less`, 'Same tokens, Sonnet 5.6 prices', 'Calculated, with no price jump', c.blue)}
${stat(660, `${data.with.checks}/${data.checks}`, 'Code checks passed', `Without TokenDefrag: ${data.without.checks}/${data.checks}`, c.text)}
<text x="60" y="852" ${font(19, c.muted)}>${data.runs === 1 ? 'One paired run' : `${data.runs} paired runs, first one shown`} on one repository, with a five-minute cache and four longer breaks. Without breaks, expect little or no saving.</text>
</svg>`;
fs.writeFileSync(path.join(out, 'long-session.png'), await sharp(Buffer.from(svg)).png().toBuffer());
