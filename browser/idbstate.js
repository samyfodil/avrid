// The IndexedDB of a storage state, run in a page of the origin: given
// no databases, it gives the origin's as JSON, as Playwright's
// storageState collects them; given some, it makes them, as Playwright's
// newContext restores them. Values and keys are in Playwright's JSON:
// plain JSON where all they hold is plain objects, arrays, strings,
// numbers, booleans and null, and otherwise in the serialization of its
// evaluate. As in Playwright, a plain one that is falsy is left out.
async dbs => {
  const kinds = {
    i8: Int8Array, ui8: Uint8Array, ui8c: Uint8ClampedArray, i16: Int16Array, ui16: Uint16Array,
    i32: Int32Array, ui32: Uint32Array, f32: Float32Array, f64: Float64Array, bi64: BigInt64Array, bui64: BigUint64Array,
  };
  const tag = v => Object.prototype.toString.call(v);
  const request = r => new Promise((ok, no) => {
    r.addEventListener('success', () => ok(r.result));
    r.addEventListener('error', () => no(r.error));
  });
  const base64 = a => {
    const b = new Uint8Array(a.buffer, a.byteOffset, a.byteLength);
    let s = '';
    for (let i = 0; i < b.length; i++)
      s += String.fromCharCode(b[i]);
    return btoa(s);
  };

  const encode = value => {
    let plain = true;
    const seen = new Map();
    let last = 0;
    const walk = v => {
      if (!(v && typeof v === 'object' && v.constructor === Object) && !Array.isArray(v) && typeof v !== 'string' &&
        typeof v !== 'number' && typeof v !== 'boolean' && v !== null)
        plain = false;
      if (typeof v === 'symbol' || v === undefined) return { v: 'undefined' };
      if (v === null) return { v: 'null' };
      if (Number.isNaN(v)) return { v: 'NaN' };
      if (v === Infinity) return { v: 'Infinity' };
      if (v === -Infinity) return { v: '-Infinity' };
      if (Object.is(v, -0)) return { v: '-0' };
      if (typeof v === 'boolean' || typeof v === 'number' || typeof v === 'string') return v;
      if (typeof v === 'bigint') return { bi: v.toString() };
      if (v instanceof Error || Object.getPrototypeOf(v)?.name === 'Error') {
        const stack = v.stack?.startsWith(v.name + ': ' + v.message) ? v.stack : `${v.name}: ${v.message}\n${v.stack}`;
        return { e: { n: v.name, m: v.message, s: stack } };
      }
      if (v instanceof Date || tag(v) === '[object Date]') return { d: v.toJSON() };
      if (v instanceof RegExp || tag(v) === '[object RegExp]') return { r: { p: v.source, f: v.flags } };
      for (const [k, ctor] of Object.entries(kinds)) {
        if (v instanceof ctor || tag(v) === `[object ${ctor.name}]`)
          return { ta: { b: base64(v), k } };
      }
      if (seen.get(v)) return { ref: seen.get(v) };
      const id = ++last;
      seen.set(v, id);
      if (Array.isArray(v)) {
        const a = [];
        for (let i = 0; i < v.length; i++)
          a.push(walk(v[i]));
        return { a, id };
      }
      const o = [];
      for (const k of Object.keys(v)) {
        let x;
        try {
          x = v[k];
        } catch {
          continue;
        }
        o.push({ k, v: k === 'toJSON' && typeof x === 'function' ? { o: [], id: 0 } : walk(x) });
      }
      if (!o.length && typeof v.toJSON === 'function') {
        try {
          return walk(v.toJSON());
        } catch {}
      }
      return { o, id };
    };
    const encoded = walk(value);
    return plain ? { plain: value } : { encoded };
  };

  const decode = (v, refs = new Map()) => {
    if (v === undefined || v === null || typeof v !== 'object') return v;
    if ('ref' in v) return refs.get(v.ref);
    if ('v' in v) return { null: null, NaN: NaN, Infinity: Infinity, '-Infinity': -Infinity, '-0': -0 }[v.v];
    if ('d' in v) return new Date(v.d);
    if ('u' in v) return new URL(v.u);
    if ('bi' in v) return BigInt(v.bi);
    if ('e' in v) {
      const e = new Error(v.e.m);
      e.name = v.e.n;
      e.stack = v.e.s;
      return e;
    }
    if ('r' in v) return new RegExp(v.r.p, v.r.f);
    if ('a' in v) {
      const out = [];
      refs.set(v.id, out);
      for (const x of v.a)
        out.push(decode(x, refs));
      return out;
    }
    if ('o' in v) {
      const out = {};
      refs.set(v.id, out);
      for (const { k, v: x } of v.o) {
        if (k !== '__proto__')
          out[k] = decode(x, refs);
      }
      return out;
    }
    if ('h' in v) return undefined;
    if ('ta' in v) {
      const s = atob(v.ta.b);
      const b = new Uint8Array(s.length);
      for (let i = 0; i < s.length; i++)
        b[i] = s.charCodeAt(i);
      return new kinds[v.ta.k](b.buffer);
    }
    return v;
  };

  const keyPaths = p => ({ keyPath: typeof p === 'string' ? p : undefined, keyPathArray: Array.isArray(p) ? p : undefined });

  const collect = async info => {
    if (!info.name) throw new Error('Database name is empty');
    if (!info.version) throw new Error('Database version is unset');
    const db = await request(indexedDB.open(info.name));
    const out = { name: info.name, version: info.version, stores: [] };
    if (!db.objectStoreNames.length) {
      db.close();
      return out;
    }
    const tx = db.transaction(db.objectStoreNames, 'readonly');
    out.stores = await Promise.all([...db.objectStoreNames].map(async name => {
      const st = tx.objectStore(name);
      const inline = st.keyPath !== null;
      const head = { name, autoIncrement: st.autoIncrement, ...keyPaths(st.keyPath) };
      const indexes = [...st.indexNames].map(n => {
        const ix = st.index(n);
        return { name: ix.name, ...keyPaths(ix.keyPath), multiEntry: ix.multiEntry, unique: ix.unique };
      });
      const [keys, values] = await Promise.all([request(st.getAllKeys()), request(st.getAll())]);
      const records = keys.map((key, i) => {
        const rec = {};
        if (!inline) {
          const { plain, encoded } = encode(key);
          if (plain) rec.key = plain;
          else rec.keyEncoded = encoded;
        }
        const { plain, encoded } = encode(values[i]);
        if (plain) rec.value = plain;
        else rec.valueEncoded = encoded;
        return rec;
      });
      return { ...head, records, indexes };
    }));
    db.close();
    return out;
  };

  const restore = async info => {
    const open = indexedDB.open(info.name, info.version);
    open.addEventListener('upgradeneeded', () => {
      for (const s of info.stores) {
        const st = open.result.createObjectStore(s.name, { autoIncrement: s.autoIncrement, keyPath: s.keyPathArray ?? s.keyPath });
        for (const ix of s.indexes)
          st.createIndex(ix.name, ix.keyPathArray ?? ix.keyPath, { unique: ix.unique, multiEntry: ix.multiEntry });
      }
    });
    const db = await request(open);
    if (!db.objectStoreNames.length) {
      db.close();
      return;
    }
    const tx = db.transaction(db.objectStoreNames, 'readwrite');
    const done = new Promise((ok, no) => {
      tx.addEventListener('complete', ok);
      tx.addEventListener('abort', () => no(tx.error));
    });
    done.catch(() => {});
    await Promise.all(info.stores.map(s => {
      const st = tx.objectStore(s.name);
      return Promise.all(s.records.map(r => request(st.add(r.value ?? decode(r.valueEncoded), r.key ?? decode(r.keyEncoded)))));
    }));
    await done;
    db.close();
  };

  if (dbs) {
    try {
      for (const info of dbs)
        await restore(info);
    } catch (e) {
      throw new Error('Unable to restore IndexedDB: ' + e.message);
    }
    return '';
  }
  try {
    const out = [];
    for (const info of await indexedDB.databases())
      out.push(await collect(info));
    return JSON.stringify(out);
  } catch (e) {
    throw new Error('Unable to serialize IndexedDB: ' + e.message);
  }
}
