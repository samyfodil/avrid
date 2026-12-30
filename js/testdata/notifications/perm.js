const out = [];
const log = (...a) => out.push(a.join(':'));
const shown = n => new Promise(r => { n.onerror = () => { log('error'); r(); }; n.onshow = () => { log('show'); r(); }; });
(async () => {
  log('perm', Notification.permission);
  const s = await navigator.permissions.query({ name: 'notifications' });
  s.onchange = () => log('change', s.state);
  log('query', s.state);
  await shown(new Notification('x'));
  const st = await Notification.requestPermission(x => log('cb', x));
  log('req', st, Notification.permission, s.state);
  await new Promise(r => setTimeout(r, 50));
  log('after', s.state, (await navigator.permissions.query({ name: 'notifications' })).state);
  await shown(new Notification('y'));
  log('again', await Notification.requestPermission());
  report(out.join(' '));
})();
