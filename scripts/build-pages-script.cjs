const fs = require('node:fs');
const path = require('node:path');
function buildPagesScript(base, out) {
  const url = new URL(base);
  if ((url.protocol !== 'https:' && !(url.protocol === 'http:' && ['localhost','127.0.0.1'].includes(url.hostname))) || url.username || url.password || url.search || url.hash) throw Error('Use an HTTPS Pages base URL without credentials, query or fragment');
  base = url.href.replace(/\/$/, '');
  const root = path.resolve(__dirname, '..');
  let script = fs.readFileSync(path.join(root, 'userscripts/ac-predictor-better.user.js'), 'utf8');
  const provider = fs.readFileSync(path.join(root, 'userscripts/pages-provider.js'), 'utf8').replace('__PAGES_BASE_URL__', JSON.stringify(base));
  const start = script.indexOf('// Native ac-predictor-better');
  const end = script.indexOf('// [start, end]', start);
  if (start < 0 || end < 0) throw Error('Missing provider markers');
  script = script.slice(0,start) + provider + '\n\n' + script.slice(end);
  script = script.replace(/^\/\/ @name\s+.*$/m, '// @name           ac-predictor-better Pages 中文版');
  script = script.replace(/^\/\/ @namespace\s+.*$/m, '// @namespace      '+base+'/');
  script = script.replace(/^\/\/ @description\s+.*$/m, '// @description    从 GitHub Pages 读取完整 APerf 数据，赛中新用户使用默认值，预测 AtCoder perf 和 rating');
  script = script.replace(/^\/\/ @downloadURL\s+.*$/m, '// @downloadURL    '+base+'/ac-predictor-better-pages.user.js');
  script = script.replace(/^\/\/ @updateURL\s+.*$/m, '// @updateURL      '+base+'/ac-predictor-better-pages.user.js');
  fs.mkdirSync(out,{recursive:true});
  const file=path.join(out,'ac-predictor-better-pages.user.js');
  fs.writeFileSync(file,script);
  return file;
}
if(require.main===module){
  const args=process.argv.slice(2);
  const base=args[args.indexOf('--base-url')+1],out=args[args.indexOf('--out')+1];
  if(!args.includes('--base-url')||!args.includes('--out')) throw Error('Usage: node scripts/build-pages-script.cjs --base-url https://OWNER.github.io/REPO --out _site');
  console.log(buildPagesScript(base,out));
}
module.exports={buildPagesScript};
