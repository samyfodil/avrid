const log = [];
const watch = (n, name) => { for (const t of ['show', 'error', 'close', 'click']) n.addEventListener(t, e => log.push(name + ':' + t + (e.bubbles || e.cancelable ? '!' : ''))); };
log.push('perm:' + Notification.permission);
const a = new Notification('a'); watch(a, 'a');
const b = new Notification('b'); watch(b, 'b'); b.close(); log.push('sync');
setTimeout(() => { a.close(); a.close(); log.push('closed-a'); }, 100);
setTimeout(() => { const c = new Notification('c', { tag: 't' }); watch(c, 'c'); const d = new Notification('d', { tag: 't' }); watch(d, 'd'); }, 200);
setTimeout(() => { const e = new Notification('e', { tag: 't' }); watch(e, 'e'); }, 300);
setTimeout(() => report(log.join(' ')), 500);
