import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
const exec = promisify(execFile);
export const quote = value => "'" + String(value).replaceAll("'", "'\\''") + "'";
export function ssh(host) {
  if (!/^[a-zA-Z0-9_][a-zA-Z0-9_.@-]*$/.test(host)) throw new Error('Invalid SSH host');
  return async (...args) => {
    const {stdout} = await exec('ssh', ['-o','BatchMode=yes','-o','StrictHostKeyChecking=yes','--',host,args.map(quote).join(' ')], {timeout: 300000,maxBuffer: 8*1024*1024});
    return stdout.trim();
  };
}
