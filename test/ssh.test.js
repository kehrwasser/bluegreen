import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {quote} from '../src/ssh.js';
import {upstream} from '../src/adapter.js';
test('shell arguments round-trip without evaluation',()=>{
 for(const value of ["a b","a'b","$(false)","a; false","a\nb"]) assert.equal(execFileSync('sh',['-c','printf %s '+quote(value)],{encoding:'utf8'}),value);
});
test('upstream addresses the unique slot',()=>assert.equal(upstream('signals-api','green',3100),'server signals-api-green:3100;'));
