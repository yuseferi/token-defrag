import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import sharp from 'sharp';

const dir = mkdtempSync(join(tmpdir(), 'td-dashboard-'));
try {
  execFileSync('npm', ['--prefix', 'web', 'run', 'e2e'], {
    env: { ...process.env, TD_SCREENSHOTS: dir }, stdio: 'inherit',
  });
  const scenes = ['overview', 'activity', 'insights', 'controls', 'settings'];
  for (const [i, name] of scenes.entries()) {
    const caption = `<svg width="1280" height="56" xmlns="http://www.w3.org/2000/svg">
      <rect width="1280" height="56" fill="#14312e"/>
      <text x="60" y="36" fill="#76efc9" font-family="Arial" font-size="22">TokenDefrag  /  ${i+1} of ${scenes.length}     ·     ${name}     ·     Synthetic example data</text></svg>`;
    const frame = await sharp(join(dir, name+'.png')).extend({top:56,background:'#14312e'})
      .composite([{input:Buffer.from(caption),gravity:'north'}]).png().toBuffer();
    if (!i) await sharp(frame).toFile('docs/assets/dashboard.png');
    await sharp(frame).resize(1000).toFile(join(dir,`${i}.png`));
  }
  execFileSync('ffmpeg', ['-v','error','-y','-framerate','1/4','-i',join(dir,'%d.png'),
    '-filter_complex','split[a][b];[a]palettegen[p];[b][p]paletteuse=dither=none','-loop','0','docs/assets/dashboard.gif']);
} finally {
  rmSync(dir,{recursive:true,force:true});
}
