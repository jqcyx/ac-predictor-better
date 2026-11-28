const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const os=require('node:os');
const path=require('node:path');
const vm=require('node:vm');
const {execFileSync}=require('node:child_process');
const {buildPagesScript}=require('../scripts/build-pages-script.cjs');
const root=path.resolve(__dirname,'..');
const fixture=fs.mkdtempSync(path.join(os.tmpdir(),'predictor-pages-'));
const site=path.join(fixture,'site');
execFileSync('go',['test','-count=1','-run','^TestPagesExportFixture$','.'],{cwd:root,env:{...process.env,PAGES_FIXTURE_DIR:site},stdio:'pipe'});
const manifest=JSON.parse(fs.readFileSync(path.join(site,'manifest')));
const expected=JSON.parse(fs.readFileSync(path.join(site,'expected-test-data')));
test.after(()=>fs.rmSync(fixture,{recursive:true,force:true}));
function setup(options={}){
  let now=Date.now(),fail=false;
  const calls=[],warnings=[];
  const context=vm.createContext({Date:{now:()=>now,parse:Date.parse},Response,Blob,DecompressionStream,TextDecoder,Uint8Array,AbortSignal,setTimeout:fn=>{fn();return 0},EManager:{addErrorMessage(){},addWarningSet:x=>warnings.push(x),print(){}},fetch:async address=>{
    calls.push(address);
    if(fail)throw Error('offline');
    const url=new URL(address);
    assert.equal(url.origin,'https://example.github.io');
    assert.ok(url.pathname.startsWith('/predictor/'));
    const local=path.join(site,url.pathname.slice('/predictor/'.length));
    if(!fs.existsSync(local))return new Response('missing',{status:404});
    let bytes=fs.readFileSync(local);
    if(options.decoded&&local.endsWith('.gz'))bytes=require('node:zlib').gunzipSync(bytes);
    return new Response(bytes);
  }});
  const provider=fs.readFileSync(path.join(__dirname,'pages-provider.js'),'utf8').replace('__PAGES_BASE_URL__',JSON.stringify('https://example.github.io/predictor'));
  vm.runInContext(provider,context);
  return{run:source=>vm.runInContext(source,context),tick:n=>{now+=n},fail:()=>{fail=true},calls,warnings};
}
test('browser replay matches Go API for latest, historical, equal-time, overlapping, unrated and heuristic contests',async()=>{
  const s=setup();
  for(const id of Object.keys(expected)){
    const data=await s.run(`getAPerfs(${JSON.stringify(id)})`);
    assert.deepEqual(JSON.parse(JSON.stringify(data)),expected[id],id);
  }
  assert.equal(s.run('getContestAPerf({},"newUser",1200)'),1200);
});
test('latest full dictionary uses a single snapshot; unchanged manifests do not redownload it',async()=>{
  const s=setup();
  const [a,b]=await Promise.all([s.run('getAPerfs("live")'),s.run('getAPerfs("live")')]);
  assert.strictEqual(a,b);assert.equal(a.lateEntrant,2300);assert.equal(a.zero,0);
  assert.equal(s.calls.filter(x=>x.endsWith('.gz')).length,1);
  s.tick(61000);assert.strictEqual(await s.run('getAPerfs("live")'),a);
  assert.equal(s.calls.filter(x=>x.endsWith('.gz')).length,1);
});
test('handles already-decoded gzip, bounded offline fallback and missing contests',async()=>{
  const s=setup({decoded:true});
  const a=await s.run('getAPerfs("live")');s.tick(61000);s.fail();
  assert.strictEqual(await s.run('getAPerfs("live")'),a);assert.ok(s.warnings.length);
  s.tick(600001);await assert.rejects(s.run('getAPerfs("live")'));
  const fresh=setup();await assert.rejects(fresh.run('getAPerfs("missing")'));
  await assert.rejects(fresh.run('loadPagesBlob("https://other.example/file")'));
});
test('generated script uses Pages base path for catalog, data and updates, without old API requests',()=>{
  const out=path.join(fixture,'script');
  const file=buildPagesScript('https://example.github.io/predictor/',out);
  execFileSync(process.execPath,['--check',file]);
  const code=fs.readFileSync(file,'utf8');
  assert.ok(code.includes('https://example.github.io/predictor/ac-predictor-better-pages.user.js'));
  assert.ok(!code.includes('atc.jqcyx.qzz.io'));
  assert.ok(!code.includes('requestPredictor(`/aperfs/'));
  assert.throws(()=>buildPagesScript('http://insecure.example',out));
  assert.throws(()=>buildPagesScript('https://user:secret@example.com',out));
  assert.equal(manifest.version,1);
});
