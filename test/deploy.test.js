import test from 'node:test';
import assert from 'node:assert/strict';
import {deploy} from '../src/deploy.js';
function fixture(fail=[]) {
  const calls=[];
  const adapter=Object.fromEntries(['preflight','pull','start','waitHealthy','switchProxy','verify','drain','stopOld','restoreProxy','removeCandidate'].map(name=>[name,async()=>{calls.push(name);if(fail.includes(name))throw Error(name);return {active:'blue',next:'green'};}]));
  return {calls,adapter};
}
test('switches only after readiness, then drains and retires',async()=>{
 const {calls,adapter}=fixture(); await deploy(adapter);
 assert.deepEqual(calls,['preflight','pull','start','waitHealthy','switchProxy','verify','drain','waitHealthy','stopOld']);
});
test('failed health leaves old proxy untouched',async()=>{
 const {calls,adapter}=fixture(['waitHealthy']);await assert.rejects(deploy(adapter));
 assert.deepEqual(calls,['preflight','pull','start','waitHealthy','removeCandidate']);
});
test('failed proxy reload restores old routing before cleanup',async()=>{
 const {calls,adapter}=fixture(['switchProxy']);await assert.rejects(deploy(adapter));
 assert.deepEqual(calls.slice(-3),['switchProxy','restoreProxy','removeCandidate']);
});
test('failed probe restores previous route',async()=>{
 const {calls,adapter}=fixture(['verify']);await assert.rejects(deploy(adapter));
 assert.deepEqual(calls.slice(-3),['verify','restoreProxy','removeCandidate']);
});
test('failed restore preserves both containers',async()=>{
 const {calls,adapter}=fixture(['verify','restoreProxy']);await assert.rejects(deploy(adapter),AggregateError);
 assert.equal(calls.at(-1),'restoreProxy');
});
test('retirement failure never rolls back to possibly stopped old instance',async()=>{
 const {calls,adapter}=fixture(['stopOld']);await assert.rejects(deploy(adapter));
 assert.equal(calls.at(-1),'stopOld');
});
