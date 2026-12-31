const err = e => e.name + ': ' + e.message;
const say = async s => { for (const c of await clients.matchAll({ includeUncontrolled: true })) c.postMessage(s); };
self.oninstall = () => self.skipWaiting();
self.onnotificationclick = e => {
	const n = e.notification;
	if (n.title === 'late') {
		setTimeout(() => clients.openWindow('other.html').then(() => say('late opened'), x => say('late ' + err(x))), 0);
		return;
	}
	let p = Promise.resolve('');
	if (n.title === 'open') p = clients.openWindow('other.html').then(c => 'opened ' + (c && [c.url, c.focused, c.visibilityState, c.constructor.name]), err);
	if (n.title === 'openx') p = clients.openWindow('https://x.test/').then(c => 'openedx ' + c, err);
	if (n.title === 'focus') p = clients.matchAll({ includeUncontrolled: true }).then(cs => cs[0].focus()).then(c => 'focused ' + c.url + ' ' + c.focused, err);
	e.waitUntil(p.then(s => say(['click', n.title, e.action, String(e.reply), JSON.stringify(n.data), n.actions.map(a => a.action + ':' + a.icon).join(), e.constructor.name, e.cancelable, e.bubbles, e.isTrusted, s].join(' '))));
};
self.onnotificationclose = e => e.waitUntil(say('close ' + e.notification.title + ' ' + e.action));
