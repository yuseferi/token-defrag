// Brand and concept graphics for the README. Everything is hand-written SVG,
// so the images are reproducible, crisp, and contain no real session data.
import fs from 'node:fs';
import path from 'node:path';

export const colors = {
  bg: '#0b1118', panel: '#111c27', edge: '#263747', text: '#e4edf3', muted: '#91a6b8',
  mint: '#69e5bd', blue: '#6bb5ff', orange: '#ffbd72', violet: '#b79cff', red: '#ff7d72', ink: '#0b1118',
};
const c = colors;
const font = (size, color = c.text, weight = '400', mono = false) =>
  `font-family="${mono ? 'Menlo, monospace' : 'Arial, Helvetica, sans-serif'}" font-size="${size}" fill="${color}" font-weight="${weight}"`;
const esc = s => String(s).replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');

// The mark: scattered fragments on top settle into solid, compact rows below.
export function mark(x = 0, y = 0, size = 128, id = 'm') {
  const s = size / 128;
  const block = (bx, by, w, opacity) =>
    `<rect x="${bx}" y="${by}" width="${w}" height="12" rx="4" fill="${c.ink}" opacity="${opacity}"/>`;
  return `<g transform="translate(${x} ${y}) scale(${s})">
    <defs><linearGradient id="${id}" x1="0" y1="0" x2="1" y2="1"><stop stop-color="#7cf0c8"/><stop offset="1" stop-color="#4fb6e6"/></linearGradient></defs>
    <rect width="128" height="128" rx="32" fill="url(#${id})"/>
    ${block(24, 24, 12, 0.35)}${block(44, 24, 20, 0.35)}${block(74, 24, 8, 0.35)}${block(90, 24, 14, 0.35)}
    ${block(24, 44, 22, 0.55)}${block(56, 44, 10, 0.55)}${block(78, 44, 26, 0.55)}
    ${block(24, 72, 80, 1)}
    ${block(24, 92, 54, 1)}
    <rect x="86" y="92" width="18" height="12" rx="4" fill="${c.ink}" opacity="0.18"/>
  </g>`;
}

function logo(textColor) {
  return `<svg xmlns="http://www.w3.org/2000/svg" width="760" height="160" viewBox="0 0 760 160">
  ${mark(16, 16, 128, 'logo')}
  <text x="172" y="104" ${font(68, textColor, '700')} letter-spacing="-1">Token<tspan fill="#3fcf9f">Defrag</tspan></text>
</svg>`;
}

function rereadingTax() {
  const W = 1600, H = 800, left = 120, base = 390, base2 = 690, barW = 34, gap = 16, n = 24;
  const floor = 18, step = 11;
  const scale = 0.8;
  let before = '', after = '';
  let context = 0;
  let saved = 0, total = 0;
  const pruneAt = new Set([12, 19]);
  let condensed = 0;
  for (let i = 0; i < n; i++) {
    const x = left + i * (barW + gap);
    const fresh = step;
    const reread = floor + context;
    total += reread + fresh;
    const h1 = (reread) * scale, h2 = fresh * scale;
    before += `<rect x="${x}" y="${base - h1 - h2}" width="${barW}" height="${h2}" rx="4" fill="${c.mint}"/>
      <rect x="${x}" y="${base - h1}" width="${barW}" height="${h1}" rx="4" fill="${c.edge}"/>`;
    if (pruneAt.has(i)) condensed = Math.round(context * 0.62);
    const readAfter = Math.max(floor, floor + context - condensed);
    saved += reread - readAfter;
    const a1 = readAfter * scale;
    const isPrune = pruneAt.has(i);
    after += `<rect x="${x}" y="${base2 - a1 - h2}" width="${barW}" height="${h2}" rx="4" fill="${c.mint}"/>
      <rect x="${x}" y="${base2 - a1}" width="${barW}" height="${a1}" rx="4" fill="${isPrune ? c.blue : '#1d3a47'}"/>
      <rect x="${x}" y="${base2 - h1}" width="${barW}" height="${Math.max(h1 - a1, 0)}" rx="4" fill="none" stroke="${c.muted}" stroke-opacity="0.5" stroke-dasharray="4 4"/>`;
    context += fresh;
  }
  const lastX = left + (n - 1) * (barW + gap) + barW;
  const pct = Math.round(100 * saved / total);
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}">
  <rect width="${W}" height="${H}" rx="24" fill="${c.bg}"/>
  <text x="60" y="66" ${font(30, c.text, '700')}>The re-reading tax</text>
  <text x="60" y="102" ${font(18, c.muted)}>Every call sends the whole conversation again. The new part is a sliver; the re-read part keeps growing.</text>
  <text x="60" y="150" ${font(16, c.muted, '700', true)}>WITHOUT</text>
  ${before}
  <line x1="${left - 10}" y1="${base}" x2="${lastX + 10}" y2="${base}" stroke="${c.edge}"/>
  <text x="${lastX + 30}" y="${base - 200}" ${font(18, c.text, '600')}>call 24 re-reads</text>
  <text x="${lastX + 30}" y="${base - 172}" ${font(18, c.text, '600')}>everything again</text>
  <text x="60" y="${base2 - 250}" ${font(16, c.mint, '700', true)}>WITH TOKENDEFRAG</text>
  ${after}
  <line x1="${left - 10}" y1="${base2}" x2="${lastX + 10}" y2="${base2}" stroke="${c.edge}"/>
  <text x="${left + 12 * (barW + gap) - 40}" y="${base2 - 196}" ${font(17, c.blue, '600')}>old turns become one summary,</text>
  <text x="${left + 12 * (barW + gap) - 40}" y="${base2 - 172}" ${font(17, c.blue, '600')}>at your next prompt</text>
  <text x="${lastX + 30}" y="${base2 - 120}" ${font(40, c.mint, '700')}>-${pct}%</text>
  <text x="${lastX + 30}" y="${base2 - 88}" ${font(17, c.muted)}>tokens re-read</text>
  <text x="${lastX + 30}" y="${base2 - 64}" ${font(17, c.muted)}>in this sketch</text>
  <rect x="60" y="${H - 52}" width="18" height="14" rx="3" fill="${c.mint}"/><text x="86" y="${H - 40}" ${font(15, c.muted)}>new tokens</text>
  <rect x="200" y="${H - 52}" width="18" height="14" rx="3" fill="${c.edge}"/><text x="226" y="${H - 40}" ${font(15, c.muted)}>re-read from the cache</text>
  <rect x="420" y="${H - 52}" width="18" height="14" rx="3" fill="${c.blue}"/><text x="446" y="${H - 40}" ${font(15, c.muted)}>one-time cache rebuild</text>
  <rect x="650" y="${H - 52}" width="18" height="14" rx="3" fill="none" stroke="${c.muted}" stroke-dasharray="4 4"/><text x="676" y="${H - 40}" ${font(15, c.muted)}>no longer sent</text>
  <text x="${W - 60}" y="${H - 40}" text-anchor="end" ${font(15, c.muted)}>Illustration, not measured data</text>
</svg>`;
}

function defragConcept() {
  const W = 1600, H = 720;
  const row = (y, items) => {
    let x = 60, out = '';
    for (const item of items) {
      const fill = item.fill || c.edge;
      out += `<rect x="${x}" y="${y}" width="${item.w}" height="64" rx="10" fill="${fill}" ${item.stroke ? `stroke="${item.stroke}" stroke-width="2"` : ''} ${item.opacity ? `opacity="${item.opacity}"` : ''}/>`;
      if (item.pattern) out += `<rect x="${x}" y="${y}" width="${item.w}" height="64" rx="10" fill="url(#${item.pattern})"/>`;
      if (item.label) out += `<text x="${x + item.w / 2}" y="${y + 39}" text-anchor="middle" ${font(15, item.ink || c.ink, '700')}>${esc(item.label)}</text>`;
      x += item.w + 10;
    }
    return out;
  };
  const prompt = (label = 'you') => ({ w: 62, fill: c.blue, label });
  const reply = { w: 44, fill: '#3b5266' };
  const before = [prompt('ask'), reply, { w: 170, fill: c.orange, label: 'build log 9k' }, reply, { w: 120, fill: c.violet, label: 'JSON 4k' },
    reply, { w: 96, fill: c.orange, pattern: 'noise', label: 'noise' }, reply, { w: 110, fill: '#d6a55f', label: 'old read' },
    prompt(), reply, { w: 130, fill: c.orange, label: 'test 6k' }, prompt(), reply, { w: 70, fill: '#d6a55f', label: 'read' }, prompt(), reply];
  const after = [prompt('ask'), { w: 150, fill: c.mint, label: 'summary 1k' }, prompt(), reply, { w: 56, fill: c.orange, label: '1k' },
    prompt(), reply, { w: 70, fill: '#d6a55f', label: 'read' }, prompt(), reply];
  const sum = items => items.reduce((a, b) => a + b.w + 10, -10);
  const bw = sum(before), aw = sum(after);
  const span = (items, from, to) => [60 + sum(items.slice(0, from)) + (from ? 10 : 0), 60 + sum(items.slice(0, to + 1))];
  const [b0, b1] = span(before, 1, 8);
  const [k0, k1] = span(before, 9, before.length - 1);
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}">
  <defs><pattern id="noise" width="12" height="12" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
    <rect width="6" height="12" fill="${c.ink}" opacity="0.28"/></pattern></defs>
  <rect width="${W}" height="${H}" rx="24" fill="${c.bg}"/>
  <text x="60" y="66" ${font(30, c.text, '700')}>Defragmenting a conversation</text>
  <text x="60" y="102" ${font(18, c.muted)}>Same session, same recent work. The old turns and the bulky output stop being sent on every call.</text>
  <text x="60" y="170" ${font(16, c.muted, '700', true)}>BEFORE · sent on every call</text>
  ${row(190, before)}
  <path d="M${b0} 268v12H${b1}v-12" fill="none" stroke="${c.mint}" stroke-width="3"/>
  <text x="${(b0 + b1) / 2}" y="310" text-anchor="middle" ${font(16, c.mint, '700')}>old turns: condensed into one summary</text>
  <path d="M${k0} 268v12H${k1}v-12" fill="none" stroke="${c.blue}" stroke-width="3"/>
  <text x="${(k0 + k1) / 2}" y="310" text-anchor="middle" ${font(16, c.blue, '700')}>last 3 prompts: kept</text>
  <path d="M${(b0 + b1) / 2} 324 C ${(b0 + b1) / 2} 360, 210 350, 210 392" fill="none" stroke="${c.mint}" stroke-width="3" stroke-dasharray="8 8"/>
  <path d="m200 382 10 12 10-12" fill="none" stroke="${c.mint}" stroke-width="3"/>
  <text x="60" y="390" ${font(16, c.mint, '700', true)}>AFTER</text>
  ${row(410, after)}
  <text x="${60 + aw + 30}" y="452" ${font(36, c.mint, '700')}>${Math.round(100 * (1 - aw / bw))}% shorter</text>
  <text x="${60 + aw + 30}" y="482" ${font(16, c.muted)}>in this illustration; recent work is untouched</text>
  <g transform="translate(60 540)">
    <rect width="${W - 120}" height="130" rx="16" fill="${c.panel}" stroke="${c.edge}"/>
    <text x="28" y="44" ${font(18, c.text, '700')}>Kept verbatim</text>
    <text x="28" y="76" ${font(16, c.muted)}>your first request, your last 3 prompts</text>
    <text x="28" y="102" ${font(16, c.muted)}>and all their work, signed thinking</text>
    <text x="400" y="44" ${font(18, c.mint, '700')}>Old turns → one summary</text>
    <text x="400" y="76" ${font(16, c.muted)}>extractive, no model call, only at your</text>
    <text x="400" y="102" ${font(16, c.muted)}>next prompt past 200k tokens</text>
    <text x="780" y="44" ${font(18, c.orange, '700')}>Big output → head, tail, errors</text>
    <text x="780" y="76" ${font(16, c.muted)}>noise and JSON whitespace removed first,</text>
    <text x="780" y="102" ${font(16, c.muted)}>losslessly, before the model sees them</text>
    <text x="1170" y="44" ${font(18, '#d6a55f', '700')}>Stale reads → pointers</text>
    <text x="1170" y="76" ${font(16, c.muted)}>a newer read of the same file</text>
    <text x="1170" y="102" ${font(16, c.muted)}>is already in the context</text>
  </g>
</svg>`;
}

function frozenReplay() {
  const W = 1600, H = 600;
  const req = (x, y, label, parts) => {
    let out = `<text x="${x}" y="${y + 26}" ${font(16, c.muted, '600', true)}>${label}</text>`;
    let px = x + 130;
    for (const p of parts) {
      out += `<rect x="${px}" y="${y}" width="${p.w}" height="40" rx="8" fill="${p.fill}" ${p.dash ? `stroke="${c.red}" stroke-width="2" stroke-dasharray="6 5"` : ''}/>`;
      if (p.label) out += `<text x="${px + p.w / 2}" y="${y + 26}" text-anchor="middle" ${font(14, p.fill === '#1d3a47' ? c.muted : c.ink, '700')}>${p.label}</text>`;
      px += p.w + 6;
    }
    return out;
  };
  const cached = w => ({ w, fill: '#1d3a47', label: 'cached' });
  const hit = w => ({ w, fill: c.mint, label: 'cache hit' });
  const miss = w => ({ w, fill: c.red, label: 'rewritten: miss', dash: true });
  const fresh = w => ({ w, fill: c.blue, label: 'new' });
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}">
  <rect width="${W}" height="${H}" rx="24" fill="${c.bg}"/>
  <text x="60" y="66" ${font(30, c.text, '700')}>Rewrite once, replay forever</text>
  <text x="60" y="102" ${font(18, c.muted)}>A prompt cache only hits on an identical prefix. Condensing differently each turn throws the cache away.</text>
  <rect x="40" y="140" width="740" height="380" rx="18" fill="${c.panel}" stroke="${c.edge}"/>
  <text x="70" y="186" ${font(20, c.red, '700')}>Naive compression</text>
  <text x="70" y="214" ${font(16, c.muted)}>re-summarizes on every call</text>
  ${req(70, 250, 'call N', [miss(260), fresh(120)])}
  ${req(70, 320, 'call N+1', [miss(300), fresh(110)])}
  ${req(70, 390, 'call N+2', [miss(340), fresh(100)])}
  <text x="70" y="490" ${font(17, c.text, '600')}>Every call pays to write the cache again.</text>
  <rect x="820" y="140" width="740" height="380" rx="18" fill="${c.panel}" stroke="${c.mint}"/>
  <text x="850" y="186" ${font(20, c.mint, '700')}>TokenDefrag</text>
  <text x="850" y="214" ${font(16, c.muted)}>stores each rewrite and replays it byte for byte</text>
  ${req(850, 250, 'call N', [cached(120), { w: 150, fill: c.orange, label: 'rewrite, once' }, fresh(110)])}
  ${req(850, 320, 'call N+1', [hit(276), fresh(110)])}
  ${req(850, 390, 'call N+2', [hit(392), fresh(100)])}
  <text x="850" y="490" ${font(17, c.text, '600')}>One rebuild, then cheap cache reads on a shorter prefix.</text>
  <text x="${W - 60}" y="${H - 34}" text-anchor="end" ${font(15, c.muted)}>A rewrite of history happens only when the saving repays its one-time cache rebuild.</text>
</svg>`;
}

function architecture() {
  const W = 1600, H = 640;
  const box = (x, y, w, h, title, lines, accent = c.edge) => `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="16" fill="${c.panel}" stroke="${accent}" stroke-width="2"/>
    <text x="${x + 24}" y="${y + 40}" ${font(21, c.text, '700')}>${esc(title)}</text>
    ${lines.map((l, i) => `<text x="${x + 24}" y="${y + 72 + i * 26}" ${font(16, c.muted)}>${esc(l)}</text>`).join('')}`;
  const arrow = (x1, y1, x2, y2, color = c.mint, dash = '') => `<path d="M${x1} ${y1} L${x2} ${y2}" stroke="${color}" stroke-width="3" ${dash ? `stroke-dasharray="${dash}"` : ''}/>
    <circle cx="${x2}" cy="${y2}" r="5" fill="${color}"/>`;
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}">
  <rect width="${W}" height="${H}" rx="24" fill="${c.bg}"/>
  <text x="60" y="66" ${font(30, c.text, '700')}>One engine, two ways in</text>
  <text x="60" y="102" ${font(18, c.muted)}>Shadow mode forwards every request unchanged and records only numbers.</text>
  ${box(60, 150, 330, 150, 'Claude Code', ['tokendefrag claude', 'ANTHROPIC_BASE_URL → 127.0.0.1'], c.blue)}
  ${box(60, 380, 330, 150, 'OpenCode', ['plugin on the context hook', 'any provider, Bedrock included', 'calls its provider as usual'], c.violet)}
  ${box(500, 150, 330, 150, 'Loopback proxy', ['byte-for-byte forwarding', 'usage read from the stream'])}
  ${box(500, 380, 330, 150, 'Plugin copy', ['fire and forget, never waits', 'media bytes dropped'])}
  ${box(940, 250, 300, 190, 'TokenDefrag engine', ['rules + frozen rewrites', 'cache accounting', 'summary recall', 'one Go binary'], c.mint)}
  ${box(1300, 150, 240, 120, 'Model API', ['request unchanged', 'your own upstream'])}
  ${box(1300, 330, 240, 200, 'Local ledger', ['numbers only', 'tokendefrag stats', 'tokendefrag off'], c.orange)}
  ${arrow(390, 225, 500, 225, c.blue)}
  ${arrow(390, 455, 500, 455, c.violet)}
  ${arrow(830, 200, 1300, 200, c.text)}
  ${arrow(830, 250, 940, 310)}
  ${arrow(830, 455, 940, 390)}
  ${arrow(1240, 380, 1300, 420, c.orange)}
  <text x="1010" y="186" ${font(15, c.muted)}>forwarded unchanged</text>
  <text x="60" y="${H - 40}" ${font(16, c.muted)}>Offline, tokendefrag estimate runs the same engine over ~/.claude/projects and OpenCode's local database.</text>
</svg>`;
}

function hero() {
  const W = 1600, H = 520;
  let frag = '';
  // Fragmented context on the right settling into compact rows.
  const rows = [
    [[0, 40], [56, 90], [160, 30], [206, 70], [292, 50]],
    [[0, 70], [86, 30], [130, 110], [256, 40], [312, 30]],
    [[0, 342, 1]],
    [[0, 230, 1]],
  ];
  const ys = [110, 170, 290, 350];
  rows.forEach((r, i) => r.forEach(([x, w, solid]) => {
    frag += `<rect x="${1080 + x}" y="${ys[i]}" width="${w}" height="34" rx="9" fill="${solid ? c.mint : c.edge}" opacity="${solid ? 1 : 0.95 - i * 0.25}"/>`;
  }));
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}">
  <defs><linearGradient id="hg" x1="0" x2="1" y1="0" y2="1"><stop stop-color="#0f2b29"/><stop offset="1" stop-color="#0b1118"/></linearGradient>
  <radialGradient id="glow" cx="0.78" cy="0.5" r="0.4"><stop stop-color="#69e5bd" stop-opacity="0.18"/><stop offset="1" stop-color="#69e5bd" stop-opacity="0"/></radialGradient></defs>
  <rect width="${W}" height="${H}" rx="28" fill="url(#hg)"/>
  <rect width="${W}" height="${H}" rx="28" fill="url(#glow)"/>
  ${mark(66, 66, 76, 'hero')}
  <text x="162" y="120" ${font(40, c.text, '700')}>Token<tspan fill="${c.mint}">Defrag</tspan></text>
  <text x="66" y="236" ${font(58, c.text, '700')}>Less re-reading.</text>
  <text x="66" y="306" ${font(58, c.mint, '700')}>More building.</text>
  <text x="66" y="368" ${font(23, c.muted)}>Your coding agent re-sends the whole conversation on every call.</text>
  <text x="66" y="400" ${font(23, c.muted)}>See what that costs, and cut it, for Claude Code and OpenCode.</text>
  <rect x="66" y="432" width="356" height="46" rx="10" fill="${c.panel}" stroke="${c.edge}"/>
  <text x="86" y="462" ${font(20, c.mint, '400', true)}>$</text><text x="108" y="462" ${font(20, c.text, '400', true)}>tokendefrag estimate</text>
  ${frag}
  <path d="M1251 222v46m-13-13 13 13 13-13" fill="none" stroke="${c.mint}" stroke-width="4" stroke-linecap="round" stroke-linejoin="round"/>
  <text x="1080" y="430" ${font(17, c.muted)}>fragmented context → compact, cache-stable prefix</text>
</svg>`;
}

function social() {
  const W = 1280, H = 640;
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}">
  <defs><linearGradient id="sg" x1="0" x2="1" y1="0" y2="1"><stop stop-color="#0f2b29"/><stop offset="1" stop-color="#0b1118"/></linearGradient></defs>
  <rect width="${W}" height="${H}" fill="url(#sg)"/>
  ${mark(96, 120, 150, 'social')}
  <text x="286" y="222" ${font(76, c.text, '700')}>Token<tspan fill="${c.mint}">Defrag</tspan></text>
  <text x="96" y="380" ${font(44, c.text, '700')}>Stop paying your agent to re-read itself.</text>
  <text x="96" y="440" ${font(28, c.muted)}>Cache-aware savings for Claude Code and OpenCode</text>
  <text x="96" y="540" ${font(26, c.mint, '400', true)}>$ tokendefrag estimate</text>
  <g opacity="0.9">
    <rect x="900" y="470" width="60" height="26" rx="8" fill="${c.edge}"/><rect x="972" y="470" width="110" height="26" rx="8" fill="${c.edge}"/><rect x="1094" y="470" width="40" height="26" rx="8" fill="${c.edge}"/><rect x="1146" y="470" width="44" height="26" rx="8" fill="${c.edge}"/>
    <rect x="900" y="512" width="290" height="26" rx="8" fill="${c.mint}"/>
  </g>
</svg>`;
}

export async function renderBrand(out, sharp) {
  const write = async (name, svg, png = true) => {
    if (name.endsWith('.svg')) fs.writeFileSync(path.join(out, name), svg);
    if (png) fs.writeFileSync(path.join(out, name.replace(/\.svg$/, '.png')), await sharp(Buffer.from(svg), { density: 144 }).png().toBuffer());
  };
  await write('logo-dark.svg', logo('#e4edf3'), false);
  await write('logo-light.svg', logo('#0b1118'), false);
  await write('mark.svg', `<svg xmlns="http://www.w3.org/2000/svg" width="128" height="128" viewBox="0 0 128 128">${mark(0, 0, 128, 'mk')}</svg>`);
  await write('hero.png', hero());
  await write('concept-rereading.png', rereadingTax());
  await write('concept-defrag.png', defragConcept());
  await write('concept-frozen.png', frozenReplay());
  await write('architecture.png', architecture());
  await write('social-preview.png', social());
}
