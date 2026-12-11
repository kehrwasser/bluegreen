#!/usr/bin/env node
import {parseArgs} from 'node:util';
import {ssh} from './ssh.js';
import {createAdapter} from './adapter.js';
import {deploy} from './deploy.js';
try {
  const {values:v} = parseArgs({options:Object.fromEntries(['host','compose','service','tag','project','nginx','upstream-file','probe','drain-ms','timeout-ms'].map(k=>[k,{type:'string'}]))});
  for (const k of ['host','compose','service','tag','project','nginx','upstream-file','probe']) if (!v[k]) throw new Error('Missing --'+k);
  for (const k of ['service','project','nginx']) if (!/^[a-z0-9][a-z0-9-]*$/.test(v[k])) throw new Error('Invalid '+k);
  if (!/^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$/.test(v.tag)) throw new Error('Invalid tag');
  if (!v.compose.startsWith('/') || !v['upstream-file'].startsWith('/')) throw new Error('Absolute remote paths required');
  if (!['http:','https:'].includes(new URL(v.probe).protocol)) throw new Error('HTTP probe required');
  const duration = (key, fallback) => {const n=Number(v[key]??fallback); if (!Number.isSafeInteger(n)||n<0||n>240000) throw new Error('Invalid '+key);return n;};
  const run = ssh(v.host);
  const lock = v['upstream-file']+'.lock';
  // Fail closed on concurrent runs or stale locks.
  await run('mkdir',lock);
  try {
    const state = await deploy(createAdapter(run,{...v,upstreamFile:v['upstream-file'],timeoutMs:duration('timeout-ms',120000)}),{drainMs:duration('drain-ms',10000)});
    console.log('Deployed '+v.service+' '+v.tag+' to '+state.next);
  } finally {await run('rmdir',lock);}
} catch(error) {console.error(error);process.exitCode=1;}
