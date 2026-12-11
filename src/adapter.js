import {setTimeout as sleep} from 'node:timers/promises';
import {quote} from './ssh.js';

// The upstream file is exclusively managed by this controller.
export function upstream(service, color, port) {
  return 'server ' + service + '-' + color + ':' + port + ';';
}
export function createAdapter(run, options) {
  const {compose, service, tag, project, nginx, upstreamFile, probe, timeoutMs = 120000} = options;
  const dc = (color, ...args) => run('env','IMAGE_TAG='+tag,'docker','compose','-f',compose,'-p',project+'-'+color,...args);
  const docker = (...args) => run('docker',...args);
  const inspect = async name => JSON.parse(await docker('inspect',name))[0];
  const write = async content => run('sh','-c','printf "%s\\n" '+quote(content)+' > '+quote(upstreamFile+'.tmp')+' && mv '+quote(upstreamFile+'.tmp')+' '+quote(upstreamFile));
  const reload = async () => { await docker('exec',nginx,'nginx','-t'); await docker('exec',nginx,'nginx','-s','reload'); };
  return {
    async preflight() {
      const cfg = JSON.parse(await dc('blue','config','--format','json'));
      const s = cfg.services[service];
      if (!s || !s.image || s.build || s.ports?.length || s.container_name || s.network_mode || s.depends_on && Object.keys(s.depends_on).length || s.volumes?.some(v=>v.type==='volume' && !cfg.volumes?.[v.source]?.external)) throw new Error('Unsupported service: requires image, no published ports, fixed names, dependencies or project-local named volumes');
      if (!s.healthcheck || s.healthcheck.disable || !s.healthcheck.test || s.healthcheck.test[0]==='NONE') throw new Error('Explicit Docker healthcheck required');
      const ports = s.expose || [];
      if (ports.length !== 1 || !/^\d+$/.test(String(ports[0]))) throw new Error('Exactly one numeric exposed port required');
      const port = Number(ports[0]);
      const networks = Object.keys(s.networks || {});
      if (networks.length !== 1 || !cfg.networks?.[networks[0]]?.external) throw new Error('Exactly one external shared network required');
      const network = cfg.networks[networks[0]].name;
      const previous = await run('cat',upstreamFile);
      const active = ['blue','green'].find(c=>previous===upstream(service,c,port));
      if (!active) throw new Error('Existing managed upstream required; see bootstrap instructions');
      const next = active==='blue'?'green':'blue';
      const old = await inspect(service+'-'+active);
      const proxy = await inspect(nginx);
      if (!old.State.Running || old.State.Health?.Status!=='healthy' || !old.NetworkSettings.Networks[network] || !proxy.NetworkSettings.Networks[network]) throw new Error('Active instance and proxy must be on shared network; active must be healthy');
      const existing = await docker('ps','-a','--filter','name=^/'+service+'-'+next+'$','--format','{{.Names}}');
      if (existing) throw new Error('Inactive slot already exists; inspect manually');
      return {active,next,previous,port,network,networkKey:networks[0],image:s.image};
    },
    pull: state => dc(state.next,'pull',service),
    async start(state) {
      // compose run preserves the service definition but assigns a unique DNS name.
      await dc(state.next,'run','-d','--no-deps','--name',service+'-'+state.next,service);
    },
    async waitHealthy(state) {
      const end = Date.now()+timeoutMs;
      do {
        const c = await inspect(service+'-'+state.next);
        if (!c.State.Running) throw new Error('Candidate stopped');
        if (c.State.Health?.Status==='healthy') return;
        await sleep(1000);
      } while(Date.now()<end);
      throw new Error('Candidate healthcheck timeout');
    },
    async switchProxy(state) { await write(upstream(service,state.next,state.port)); await reload(); },
    async restoreProxy(state) { await write(state.previous); await reload(); },
    async verify() { await run('curl','--fail','--silent','--show-error','--max-time','15',probe); },
    drain: sleep,
    async stopOld(state) { await docker('stop',service+'-'+state.active); await docker('rm',service+'-'+state.active); },
    async removeCandidate(state) {
      const name = service+'-'+state.next;
      if (await docker('ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}')) await docker('rm','-f',name);
    }
  };
}
