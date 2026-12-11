export async function deploy(adapter, {drainMs = 10000} = {}) {
  const state = await adapter.preflight();
  let started = false, switched = false, committed = false;
  try {
    await adapter.pull(state);
    started = true;
    await adapter.start(state);
    await adapter.waitHealthy(state);
    switched = true;
    await adapter.switchProxy(state);
    await adapter.verify(state);
    await adapter.drain(drainMs);
    await adapter.waitHealthy(state);
    committed = true;
    await adapter.stopOld(state);
    return state;
  } catch (error) {
    // After retirement begins the new instance must remain online.
    if (committed) throw new Error('New version is serving; old-instance cleanup requires inspection', {cause:error});
    try {
      if (switched) await adapter.restoreProxy(state);
      if (started) await adapter.removeCandidate(state);
    } catch (rollback) {
      throw new AggregateError([error, rollback], 'Rollback incomplete; inspect both instances before cleanup');
    }
    throw error;
  }
}
