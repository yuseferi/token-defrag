// Run from the repo root with `task demo-hook`. Only fixture counts enter the artwork.
import {execFileSync} from 'node:child_process';
import sharp from 'sharp';
import {colors as c, mark} from './brand.mjs';

const log = execFileSync('python3', ['scripts/eval-claude-hook.py', 'bin/tokendefrag'], {encoding:'utf8'});
const counts = Object.fromEntries([...log.matchAll(/^([\w-]+): (\d+) tool-result characters, diagnostic retained$/gm)].map(m => [m[1],Number(m[2])]));
const rows = [['Original',counts.baseline,c.blue],['Hook · shadow',counts.shadow,c.blue],['Hook · live',counts.live,c.mint],['Proxy · live',counts.proxy,c.violet]];
if (rows.some(([,n]) => !n)) throw new Error('Incomplete Claude comparison');
const fmt = n => n.toLocaleString('en-US');
const rect = (x,y,w,h,color,r=10) => `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${r}" fill="${color}"/>`;
const label = (x,y,s,size,color=c.text,mono=false,bold=false) => `<text x="${x}" y="${y}" font-family="${mono?'Menlo, monospace':'Arial, sans-serif'}" font-weight="${bold?700:400}" font-size="${size}" fill="${color}">${s}</text>`;
const page = (title,sub,body,footer,step='CLAUDE CODE') => `<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="620">
  ${rect(0,0,1200,620,c.bg,0)}${mark(46,32,44)}${label(106,65,'TokenDefrag',30,c.text,false,true)}
  ${label(898,63,step,21,c.mint,true,true)}${label(46,146,title,48,c.text,false,true)}${label(47,195,sub,26,'#aec1d3')}
  ${body}${label(47,580,footer,22,'#aec1d3')}</svg>`;

const bars = rows.map(([name,n,color],i) => {
  const y=238+i*74;
  return label(48,y+28,name,25,color,false,true)+rect(275,y,736,36,c.edge)+
    rect(275,y,736*n/counts.baseline,36,color,5)+label(1044,y+28,fmt(n),26,c.text,true,true);
}).join('');
const chart = page('What reached the mock provider?', 'Bash tool-result characters in the next request  /  One synthetic log with repeated lines',
  bars,'All runs retained TD-4821. Character counts measure this tool result only.','LOCAL CLI TEST');
const png = svg => sharp(Buffer.from(svg)).png();
await png(chart).toFile('docs/assets/hook-comparison.png');
