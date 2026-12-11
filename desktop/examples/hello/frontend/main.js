import {Greet, Rename} from './bindings/main/Greeter.js';
import {EventsOn, EventsEmit, Quit} from './bindings/runtime.js';

const $ = id => document.getElementById(id);
let pings = 0;

$('greet').addEventListener('submit', async e => {
	e.preventDefault();
	try {
		const g = await Greet($('name').value);
		$('greeting').textContent = g.text;
		$('greeting').className = '';
	} catch (err) {
		$('greeting').textContent = err.message;
		$('greeting').className = 'error';
	}
});

EventsOn('time', t => { $('time').textContent = t; });
EventsOn('pong', p => { $('pong').textContent = p; });
$('ping').addEventListener('click', () => EventsEmit('ping', ++pings));
$('title').addEventListener('click', () => Rename(`Hello, pinged ${pings} times`));
$('quit').addEventListener('click', () => Quit());

fetch('/api/version').then(r => r.json()).then(v => { $('version').textContent = `API version ${v.version}`; });
