// Run from the repo root with `task demo-hook`. Only fixture counts enter the artwork.
import {execFileSync} from 'node:child_process';
import {mkdtempSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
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

const scenes = [
  ['Claude Desktop and OpenCode Desktop', 'Tested on macOS with a synthetic build log and a real model in each app.',
    ['Claude Desktop     Local Code mode','OpenCode Desktop   Local V2 server','Both models reported the hidden diagnostic.'],
    'Claude Desktop used a project hook. OpenCode Desktop used the same plugin as the CLI.'],
  ['Claude Desktop: local Code mode', 'Use the native Bash hook with Claude Code CLI or a local Desktop Code session.',
    ['$ tokendefrag claude install-hooks','$ tokendefrag claude doctor','Managed Bash hook: shadow'],
    'Shadow mode leaves the original result intact. Check /hooks in a new local Code session.'],
  ['Enable the Claude hook across projects.', 'Live mode stores original stdout locally before replacing it.',
    ['$ tokendefrag claude install-hooks --live','Open Claude Desktop → Code → Local','Or run: claude'],
    'To remove the integration: tokendefrag claude uninstall-hooks'],
  ['OpenCode Desktop: local server', 'Install once for Desktop and CLI when they share the same server configuration.',
    ['$ tokendefrag opencode install','$ tokendefrag live on','After a session: tokendefrag stats --since 1d'],
    'Use the dashboard’s OpenCode switch to change only OpenCode. The CLI live command is global.'],
  ['Keep the diagnostic in view.', 'Claude CLI mock test  /  Synthetic log excerpt with 420 identical progress lines',
    ['progress step abc 12345','[TokenDefrag: previous line repeated 419 more times]','settings.env:2 ROUTE_BACKUP expected quartz (reference TD-4821)'],
    `Mock provider received ${fmt(counts.live)} of ${fmt(counts.baseline)} tool-result characters. Other logs will vary.`],
];
const dir=mkdtempSync(join(tmpdir(),'td-hook-'));
try {
  const fps=10, frames=55;
  for (const [i,[title,sub,lines,footer]] of scenes.entries()) {
    for (let f=0; f<frames; f++) {
      const panel=rect(46,240,1108,264,c.panel,18)+lines.map((line,j) => {
        const n=Math.max(0,Math.floor((f-j*10)*line.length/9));
        return label(74,309+j*72,line.slice(0,n),line.length>54?25:31,j===2?c.mint:c.text,true);
      }).join('')+rect(46,536,1108*(i+f/frames)/scenes.length,4,c.mint,2);
      await png(page(title,sub,panel,footer,`DESKTOP + CLI   0${i+1}/0${scenes.length}`)).toFile(join(dir,`${i*frames+f}.png`));
    }
  }
  const input=['-v','error','-y','-framerate',String(fps),'-i',join(dir,'%d.png')];
  const palette=join(dir,'palette.png');
  execFileSync('ffmpeg',[...input,'-vf','palettegen','-frames:v','1',palette]);
  execFileSync('ffmpeg',[...input,'-i',palette,'-lavfi','paletteuse=dither=none:diff_mode=rectangle','-loop','0','docs/assets/demo.gif']);
} finally {
  rmSync(dir,{recursive:true,force:true});
}
