const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const os=require('node:os');
const path=require('node:path');
const {execFileSync}=require('node:child_process');
test('state branch persists partial progress and restores without stale locks',()=>{
  const temp=fs.mkdtempSync(path.join(os.tmpdir(),'predictor-state-'));
  const script=path.resolve(__dirname,'state-store.sh');
  try{
    const remote=path.join(temp,'remote.git');
    execFileSync('git',['init','--bare',remote],{stdio:'pipe'});
    const config=path.join(temp,'gitconfig');
    const fileURL=require('node:url').pathToFileURL(remote).href;
    execFileSync('git',['config','--file',config,`url.${fileURL}.insteadOf`,'https://github.com/example/predictor.git']);
    const env={...process.env,GITHUB_REPOSITORY:'example/predictor',GITHUB_TOKEN:'local-test-only',GIT_CONFIG_GLOBAL:config,GIT_CONFIG_NOSYSTEM:'1'};
    const bash=process.platform==='win32'?path.join(process.env.ProgramFiles,'Git/bin/bash.exe'):'bash';
    const bashScript=process.platform==='win32'?script.replaceAll('\\','/'):script;
    function run(mode,cwd){execFileSync(bash,[bashScript,mode],{cwd,env,stdio:'pipe'});}
    const first=path.join(temp,'first');fs.mkdirSync(first);run('restore',first);
    const results=path.join(first,'.sync-state/results');fs.mkdirSync(results);
    fs.writeFileSync(path.join(results,'partial.tsv'),'user\t100\n');
    const refresh=path.join(results,'.refresh-test');fs.mkdirSync(refresh);
    fs.writeFileSync(path.join(refresh,'abc430.tsv'),'user\t110\n');
    fs.writeFileSync(path.join(refresh,'.partial-incomplete'),'incomplete');
    // A failed first sync can have results but no state.gob yet.
    fs.writeFileSync(path.join(first,'.sync-state/sync.lock'),'123\n');
    run('save',first);
    const second=path.join(temp,'second');fs.mkdirSync(second);run('restore',second);
    assert.equal(fs.readFileSync(path.join(second,'.sync-state/results/partial.tsv'),'utf8'),'user\t100\n');
    const restoredRefresh=path.join(second,'.sync-state/results/.refresh-test');
    assert.equal(fs.readFileSync(path.join(restoredRefresh,'abc430.tsv'),'utf8'),'user\t110\n');
    assert.equal(fs.existsSync(path.join(restoredRefresh,'.partial-incomplete')),false);
    fs.unlinkSync(path.join(restoredRefresh,'abc430.tsv'));
    assert.equal(fs.existsSync(path.join(second,'.sync-state/sync.lock')),false);
    fs.writeFileSync(path.join(second,'.sync-state/state.gob'),'fixture-state');run('save',second);run('save',second);
    const third=path.join(temp,'third');fs.mkdirSync(third);run('restore',third);
    assert.equal(fs.readFileSync(path.join(third,'.sync-state/state.gob'),'utf8'),'fixture-state');
    assert.equal(fs.existsSync(path.join(third,'.sync-state/results/.refresh-test')),false);
  }finally{fs.rmSync(temp,{recursive:true,force:true});}
});
