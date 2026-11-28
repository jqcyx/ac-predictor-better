const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const script = fs.readFileSync(__dirname+'/ac-predictor-better.user.js','utf8');
const provider = script.slice(script.indexOf('// Native ac-predictor-better'),script.indexOf('// [start, end]'));
function setup(fetch) {
  let now=100000;
  const errors=[],warnings=[];
  const context=vm.createContext({fetch,AbortSignal,Date:{now:()=>now},setTimeout:fn=>{fn();return 0;},EManager:{addErrorMessage:x=>errors.push(x),addWarningSet:x=>warnings.push(x),print(){}}});
  vm.runInContext(provider,context);
  return {context,errors,warnings,tick:n=>{now+=n;},run:expression=>vm.runInContext(expression,context)};
}
const ok = data=>({ok:true,json:async()=>data});
test('downloads full dictionary, shares concurrent fetches, preserves zero and defaults missing newcomers',async()=>{
  let calls=0;
  const s=setup(async(url,options)=>{calls++;assert.equal(url,'https://atc.jqcyx.qzz.io/aperfs/abc500');assert.equal(options.credentials,'omit');return ok({existing:1500,lateEntrant:1800,zero:0,bad:'123'});});
  const [a,b]=await Promise.all([s.run('getAPerfs("abc500")'),s.run('getAPerfs("abc500")')]);
  assert.strictEqual(a,b);assert.equal(calls,1);
  assert.equal(s.run('getContestAPerf(aperfCache.get("abc500").data,"lateEntrant",1200)'),1800);
  assert.equal(s.run('getContestAPerf(aperfCache.get("abc500").data,"newcomer",1200)'),1200);
  assert.equal(s.run('getContestAPerf(aperfCache.get("abc500").data,"zero",1200)'),0);
  assert.equal(s.run('getContestAPerf(aperfCache.get("abc500").data,"bad",1200)'),1200);
  assert.equal(s.run('getContestAPerf({},"toString",1000)'),1000);
  await s.run('getAPerfs("abc500")');assert.equal(calls,1);
  s.tick(61000);await s.run('getAPerfs("abc500")');assert.equal(calls,2);
});
test('retries busy responses, then uses bounded recent data and fails when too old',async()=>{
  let calls=0,fail=false;
  const s=setup(async()=>{calls++;return fail?{ok:false,status:503,headers:{get:()=> '2'}}:ok({user:42});});
  await s.run('getAPerfs("abc500")');fail=true;s.tick(61000);
  const data=await s.run('getAPerfs("abc500")');assert.equal(data.user,42);assert.equal(calls,4);assert.equal(s.warnings.length,1);
  s.tick(600000);await assert.rejects(s.run('getAPerfs("abc500")'));assert.equal(s.errors.length,1);
});
test('rejects malformed dictionaries and does not retry a missing contest',async()=>{
  const s=setup(async()=>ok([]));await assert.rejects(s.run('getAPerfs("abc500")'));
  let calls=0;const t=setup(async()=>{calls++;return {ok:false,status:404};});
  await assert.rejects(t.run('getAPerfs("missing")'));assert.equal(calls,1);
});
test('upstream response caches expire, and default APerf follows the contest type and date',()=>{
  const code=script.slice(script.indexOf('// [start, end]'),script.indexOf('const handlers ='));
  const c=vm.createContext({Date,Map,fetch(){throw Error('not used');}});vm.runInContext(code,c);
  assert.equal(vm.runInContext('new ContestDetails("ABC","abc500","algorithm",new Date("2026-11-28"),6000,new Range(-10000,1999)).defaultAPerf',c),1200);
  assert.equal(vm.runInContext('new ContestDetails("AHC","ahc100","heuristic",new Date("2026-11-28"),6000,new Range(-10000,10000)).defaultAPerf',c),1000);
  assert.equal(vm.runInContext('const cacheTest=new Cache(-1);cacheTest.set("x",1);cacheTest.has("x")',c),false);
});
