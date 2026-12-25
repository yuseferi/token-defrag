// Run from the project root. Numbers come from the production planner in the
// quality tests. Code samples are excerpts so the GIF stays legible on GitHub.
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import sharp from 'sharp';

const log = execFileSync('go', ['test', '-count=1', './internal/rules', '-run', '^TestQuality(JSONTable|GrepPaths|ReadOverlap)$', '-v'], {encoding:'utf8'});
const mark = readFileSync('docs/assets/mark.svg','utf8').replace(/^<svg[^>]+>|<\/svg>\s*$/g,'');
const scenes = [
  {rule:'json_table', title:'Write the keys once.', detail:'240 JSON records  /  The pending record stays in row 123.',
    left:['{ "recordNumber": 122,','  "processingStatus": "processed",','  "routingCode": "R39-838" },','{ "recordNumber": 123,','  "processingStatus": "pending",','  "routingCode": "R8K-73Q" }'],
    right:['"columns": ["recordNumber",','  "processingStatus", "routingCode"],','"rows": [','  [122, "processed", "R39-838"],','  [123, "pending", "R8K-73Q"],','  … ]'], hot:[4,4]},
  {rule:'grep_paths', title:'Shorten repeated paths.', detail:'120 grep matches  /  Every path, line number and match stays in order.',
    left:['internal/payments/service/handlers.go','  :1:  lookup(accountID)','internal/payments/service/handlers.go','  :2:  lookup(accountID)','internal/payments/service/tests.go','  :3:  lookup(accountID)'],
    right:['@1=internal/payments/service/handlers.go','@2=internal/payments/service/tests.go','','@1:1:  lookup(accountID)','@1:2:  lookup(accountID)','@2:3:  lookup(accountID)'],hot:[3,4]},
  {rule:'read_overlap',title:'Reuse unchanged lines.', detail:'Read 1–100, then 51–150  /  Only the second read is counted here.',
    left:[' 51  validatePayment(account, …, 51)',' 52  validatePayment(account, …, 52)',' …','100  validatePayment(account, …, 100)','101  validatePayment(account, …, 101)',' …   through line 150'],
    right:['[TokenDefrag: lines 51-100 unchanged;', ' see full tool result "old".]','','101  validatePayment(account, …, 101)','102  validatePayment(account, …, 102)',' …   through line 150'],hot:[4,3]},
];
const mint='#75eac5', blue='#8dc4ff', light='#f0f6fb', muted='#a8bace', bg='#0b1118';
const fmt=n=>n.toLocaleString('en-US');
const rect=(x,y,w,h,r,fill)=>`<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${r}" fill="${fill}"/>`;
const text=(x,y,s,size,color=light,bold=false,mono=false,end=false)=>`<text x="${x}" y="${y}" fill="${color}" font-size="${size}" font-family="${mono?'Menlo, monospace':'Arial, sans-serif'}" font-weight="${bold?700:400}" text-anchor="${end?'end':'start'}" xml:space="preserve">${s}</text>`;
const ease=x=>{x=Math.max(0,Math.min(1,x));return x*x*(3-2*x)};
const fps=15, duration=6, frames=fps*duration;
function render(scene,i,f,before,after){
  const t=f/fps, p=ease((t-.55)/1.35), glow=ease((t-1.35)/.6), progress=f/frames;
  const panel=(x,label,lines,hot,color,right)=>{
    const w=542;
    return rect(x,205,w,266,16,'#142130')+text(x+22,244,label,19,color,true)+
      rect(x+22,262,w-44,1,0,'#304358')+
      `<g opacity="${right?glow:1}">${rect(x+12,277+hot*30,w-24,29,6,right?'#154539':'#203c58')}</g>`+
      lines.map((line,j)=>`<g opacity="${right?.17+.83*ease((t-.32-j*.11)/.5):1}">${text(x+22,298+j*30,line,20,j===hot?color:light,false,true)}</g>`).join('');
  };
  const width=780, kept=width*(1-(1-after/before)*p);
  return `<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="680" viewBox="0 0 1200 680">
    ${rect(0,0,1200,680,0,bg)}<g transform="translate(44 30) scale(.32)">${mark}</g>
    ${text(100,60,'TokenDefrag',29,light,true)}${text(1156,58,`OPT-IN   /   0${i+1} OF 03`,19,mint,true,true,true)}
    ${text(44,132,scene.title,52,light,true)}${text(45,173,scene.detail,26,muted)}
    ${panel(44,'BEFORE   /   EXCERPT',scene.left,scene.hot[0],blue,false)}
    ${panel(614,'AFTER   /   EXCERPT',scene.right,scene.hot[1],mint,true)}
    ${text(45,521,'Estimated tokens',24,muted,true)}
    ${text(824,522,`${fmt(before)}  →  ${fmt(after)}`,30,light,true,true,true)}
    ${rect(44,546,width,20,10,'#233448')}${rect(44,546,kept,20,10,mint)}
    ${text(1156,557,`${Math.round((1-after/before)*100)}% fewer`,49,mint,true,false,true)}
    ${text(44,623,'Synthetic examples  ·  Counts include the recovery note  ·  task quality',21,muted)}
    ${scenes.map((_,j)=>rect(44+j*374,651,364,5,2,'#243449')+rect(44+j*374,651,j<i?364:j===i?364*progress:0,5,2,mint)).join('')}
    </svg>`;
}
const dir=mkdtempSync(join(tmpdir(),'td-frames-'));
try {
  for(const [i,scene] of scenes.entries()){
    const match=log.match(new RegExp(`${scene.rule}: (\\d+) -> (\\d+) estimated tokens`));
    if(!match) throw new Error(`Missing measured result for ${scene.rule}`);
    for(let f=0; f<frames; f++){
      const svg=render(scene,i,f,Number(match[1]),Number(match[2]));
      await sharp(Buffer.from(svg)).png({compressionLevel:1}).toFile(join(dir,`${i*frames+f}.png`));
    }
  }
  const input=['-v','error','-y','-framerate',String(fps),'-i',join(dir,'%d.png')];
  const palette=join(dir,'palette.png');
  execFileSync('ffmpeg',[...input,'-vf','palettegen=reserve_transparent=1','-frames:v','1',palette]);
  execFileSync('ffmpeg',[...input,'-i',palette,'-lavfi','paletteuse=dither=none:diff_mode=rectangle','-loop','0','docs/assets/structured.gif']);
} finally {
  rmSync(dir,{recursive:true,force:true});
}
