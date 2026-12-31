const own = o => Object.getOwnPropertyNames(o).filter(k => k !== 'constructor').sort().join(',');
const err = e => e ? e.name + ': ' + e.message : 'none';
const tryIt = f => { try { return f(); } catch (e) { return err(e); } };
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', e => e.waitUntil(clients.claim()));
self.addEventListener('message', async e => {
	const reply = v => e.source.postMessage(v);
	switch (e.data) {
	case 'shape':
		return reply([typeof Notification, Notification.permission, typeof Notification.requestPermission, Notification.maxActions,
			typeof NotificationEvent, own(NotificationEvent.prototype), Object.getPrototypeOf(NotificationEvent).name, NotificationEvent.length,
			'onnotificationclick' in self, 'onnotificationclose' in self, self.onnotificationclick,
			tryIt(() => new Notification('x')), tryIt(() => new NotificationEvent('x')), tryIt(() => new NotificationEvent('x', { notification: null }))]);
	case 'show': {
		const out = [];
		for (const [t, o] of [['s-b', { tag: 'b', data: { k: [1, 2] } }], ['s-a', { tag: 'a', body: 'b', icon: 'i.png', actions: [{ action: 'x', title: 'X', icon: 'x.png' }, { action: 'y', title: 'Y', type: 'text', placeholder: 'say' }, { action: 'z', title: 'Z' }] }], ['s-1', {}], ['s-2', { requireInteraction: true, silent: true, timestamp: 5 }]])
			out.push(await registration.showNotification(t, o).then(v => String(v), err));
		return reply(out);
	}
	case 'list': {
		const ns = await registration.getNotifications();
		const again = await registration.getNotifications();
		const a = (await registration.getNotifications({ tag: 'a' }))[0];
		const ev = new NotificationEvent('notificationclick', { notification: a, action: 'x' });
		return reply([ns.map(n => n.title), ns[0] === again[0], Object.getPrototypeOf(ns[0]) === Notification.prototype, String(ns[0]),
			[a.title, a.body, a.tag, a.icon, a.data, a.actions, Object.isFrozen(a.actions), Object.isFrozen(a.actions[0]), a.actions === a.actions, a.onclick, a.dir, a.lang, a.renotify, a.silent, a.requireInteraction, a.vibrate, typeof a.timestamp],
			(await registration.getNotifications({ tag: 'b' }))[0].data,
			(await registration.getNotifications({ tag: 's-2' })).length,
			(await registration.getNotifications({ tag: '' })).length,
			ns.filter(n => n.title === 's-2').map(n => [n.requireInteraction, n.silent, n.timestamp, n.tag]),
			[ev.type, ev.action, ev.notification === a, ev.reply, ev.isTrusted, ev.bubbles, ev.cancelable, typeof ev.waitUntil]]);
	}
	case 'errors': {
		const out = [];
		for (const o of [{ actions: 5 }, { actions: [{ title: 'x' }] }, { actions: [{ action: 'x' }] }, { actions: [{ action: 'x', title: 'X', type: 'bogus' }] },
			{ actions: [{ action: 'x', title: 'X', placeholder: 'p' }] }, { actions: [null] }, { renotify: true }, { silent: true, vibrate: [1] }, { data: () => 1 }])
			out.push(await registration.showNotification('e', o).then(v => 'shown ' + v, err));
		out.push(await registration.showNotification().then(v => 'shown ' + v, err));
		return reply(out);
	}
	case 'close': {
		const ns = await registration.getNotifications();
		for (const n of ns) if (n.title !== 's-a') n.close();
		await new Promise(r => setTimeout(r, 100));
		return reply((await registration.getNotifications()).map(n => n.title));
	}
	}
});
