package js

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"

	wjs "github.com/samyfodil/warp/js"
)

// IndexedDB's databases are kept in Origins, by origin and name, while the
// browser runs, and web/indexeddb.js gives scripts the API over them: it
// schedules each runtime's transactions and runs their requests in order,
// asking the host functions here, as each request comes to run, to do it
// to the database. The open and delete requests of every runtime of an
// origin wait here for those before them, as the spec's connection queues
// have them, and the connections they would change are sent versionchange
// events in their own runtimes.
//
// Keys come encoded as indexeddb.js encodes them, strings whose order is
// that of the keys; values are kept serialized as structuredClone has
// them.
//
// Transactions of different runtimes are not kept from overlapping:
// requests are each done whole, but a frame or worker that writes an
// object store that a page's transaction writes at the same time sees its
// writes before they commit, and an abort undoes writes made since in the
// other runtime. A lock per object store, taken here by each transaction
// as it starts, would keep them apart.
//
// The runtimes of an origin may run on several goroutines, as a browser
// parses the page it goes to while the one it shows runs: each host
// function holds the origin's lock, and what is sent to a runtime of
// another group waits in its mail until it next runs its tasks.

// idbOrigin is the databases of an origin, and the open and delete
// requests waiting for them, by name. by is the runtime holding mu.
type idbOrigin struct {
	mu     sync.Mutex
	by     *Runtime
	dbs    map[string]*idbDB
	queues map[string][]*idbOpen
}

func (o *idbOrigin) lock(r *Runtime) {
	o.mu.Lock()
	o.by = r
}

func (o *idbOrigin) unlock() {
	o.by = nil
	o.mu.Unlock()
}

type idbDB struct {
	name    string
	version float64
	stores  map[string]*idbStore
	conns   []*idbConn
}

type idbStore struct {
	name    string
	keyPath json.RawMessage
	autoInc bool
	// current is the key generator's next key.
	current int64
	records []*idbRecord
	indexes map[string]*idbIndex
}

type idbRecord struct {
	key   string
	value []byte
	// keys are the record's keys in each index.
	keys map[*idbIndex][]string
}

type idbIndex struct {
	name    string
	keyPath json.RawMessage
	unique  bool
	multi   bool
	entries []idbEntry
}

type idbEntry struct{ key, primary string }

// An idbConn is a connection to a database, of runtime rt, its id there.
type idbConn struct {
	rt    *Runtime
	owner *idbRuntime
	id    int
	db    *idbDB
}

// An idbOpen is an open or delete request of runtime rt, its id there,
// waiting for those before it to finish. Once it runs, to change db from
// version old to its own, or delete it, notifying is the connections
// still to be fired versionchange at, and once they have been, checked
// is set and it waits for them all to close.
type idbOpen struct {
	rt        *Runtime
	id        int
	name      string
	del       bool
	version   float64
	started   bool
	created   bool
	db        *idbDB
	old       float64
	notifying map[*idbConn]bool
	checked   bool
}

// An idbTx is a transaction, with how to undo what it did.
type idbTx struct {
	db   *idbDB
	undo []func()
}

// idbRuntime is what a runtime keeps of IndexedDB: the function of its
// scripts the database's events go to, and its connections and
// transactions by id.
type idbRuntime struct {
	notify    wjs.Value
	listening bool
	origin    *idbOrigin
	conns     map[int]*idbConn
	txs       map[int]*idbTx
	next      int
}

// Infinite sorts after every encoded key, whose first byte is a tag
// below it, and "" before them.
const idbInfinite = "\xff"

func (o *Origins) indexedDB(origin string) *idbOrigin {
	o.mu.Lock()
	defer o.mu.Unlock()
	d := o.idb[origin]
	if d == nil {
		d = &idbOrigin{dbs: map[string]*idbDB{}, queues: map[string][]*idbOpen{}}
		o.idb[origin] = d
	}
	return d
}

// IndexedDBOrigins are the origins that have a database of IndexedDB, in
// order.
func (o *Origins) IndexedDBOrigins() []string {
	o.mu.Lock()
	idb := maps.Clone(o.idb)
	o.mu.Unlock()
	var out []string
	for origin, d := range idb {
		d.lock(nil)
		for _, db := range d.dbs {
			if db.version > 0 {
				out = append(out, origin)
				break
			}
		}
		d.unlock()
	}
	slices.Sort(out)
	return out
}

// indexedDB is the runtime's IndexedDB state, made as its scripts first
// use it: an opaque origin's databases are its own.
func (r *Runtime) indexedDB() *idbRuntime {
	if r.idb == nil {
		r.idb = &idbRuntime{conns: map[int]*idbConn{}, txs: map[int]*idbTx{}}
		if o := r.origin(); o != "null" {
			r.idb.origin = r.opt.Origins.indexedDB(o)
		} else {
			r.idb.origin = &idbOrigin{dbs: map[string]*idbDB{}, queues: map[string][]*idbOpen{}}
		}
	}
	return r.idb
}

// send queues a task of runtime to that gives its scripts message m, and
// then calls then, if not nil, holding the lock, which the runtime
// sending holds.
func (o *idbOrigin) send(to *Runtime, m map[string]any, then func()) {
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	task := func() {
		if to.idb != nil && to.idb.listening {
			to.call(to.idb.notify, to.val(string(b)))
		}
		if then != nil {
			o.lock(to)
			defer o.unlock()
			then()
		}
	}
	o.by.send(to, task)
}

// pump starts the first request waiting for database name, unless it
// runs already.
func (o *idbOrigin) pump(name string) {
	q := o.queues[name]
	if len(q) == 0 {
		delete(o.queues, name)
		return
	}
	req := q[0]
	if req.started {
		return
	}
	req.started = true
	db := o.dbs[name]
	if req.del {
		if db == nil {
			o.send(req.rt, map[string]any{"t": "deleted", "req": req.id, "old": 0}, nil)
			o.done(name)
			return
		}
		o.changeVersion(req, db)
		return
	}
	if db == nil {
		db = &idbDB{name: name, stores: map[string]*idbStore{}}
		o.dbs[name] = db
		req.created = true
	}
	v := req.version
	if v == 0 {
		v = max(db.version, 1)
	}
	if db.version > v {
		o.send(req.rt, map[string]any{"t": "error", "req": req.id, "name": "VersionError",
			"message": "The requested version (" + jsNumber(v) + ") is less than the existing version (" + jsNumber(db.version) + ")."}, nil)
		o.done(name)
		return
	}
	req.version = v
	if db.version == v {
		c := o.connect(req, db)
		o.send(req.rt, map[string]any{"t": "success", "req": req.id, "conn": c.id, "version": v, "stores": db.schema()}, nil)
		o.done(name)
		return
	}
	o.changeVersion(req, db)
}

func jsNumber(v float64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// changeVersion fires versionchange at the connections open to db, for
// request req to change its version or delete it, and then goes on
// unless they stay open.
func (o *idbOrigin) changeVersion(req *idbOpen, db *idbDB) {
	req.db, req.old, req.notifying = db, db.version, map[*idbConn]bool{}
	for _, c := range db.conns {
		req.notifying[c] = true
	}
	for _, c := range slices.Clone(db.conns) {
		o.send(c.rt, map[string]any{"t": "versionchange", "conn": c.id, "old": req.old, "new": req.to()}, func() { o.notified(req, c) })
	}
	if len(req.notifying) == 0 {
		o.notified(req, nil)
	}
}

func (req *idbOpen) to() any {
	if req.del {
		return nil
	}
	return req.version
}

// notified notes that connection c was fired versionchange at, or closed,
// for request req, which once none are left fires blocked if connections
// stay open, or else carries on.
func (o *idbOrigin) notified(req *idbOpen, c *idbConn) {
	delete(req.notifying, c)
	if q := o.queues[req.name]; len(q) == 0 || q[0] != req || len(req.notifying) > 0 || req.checked {
		return
	}
	req.checked = true
	if len(req.db.conns) > 0 {
		o.send(req.rt, map[string]any{"t": "blocked", "req": req.id, "old": req.old, "new": req.to()}, nil)
		return
	}
	o.proceed(req)
}

// proceed carries on request req, the first waiting for its database,
// once no connections to it are open: deleting it, or upgrading it in a
// transaction its scripts run, after which they call idbUpgraded.
func (o *idbOrigin) proceed(req *idbOpen) {
	db := o.dbs[req.name]
	if req.del {
		delete(o.dbs, req.name)
		o.send(req.rt, map[string]any{"t": "deleted", "req": req.id, "old": db.version}, nil)
		o.done(req.name)
		return
	}
	c := o.connect(req, db)
	idb := req.rt.idb
	idb.next++
	tx := &idbTx{db: db}
	idb.txs[idb.next] = tx
	old := db.version
	db.version = req.version
	created := req.created
	tx.undo = append(tx.undo, func() {
		db.version = old
		if created && o.dbs[db.name] == db {
			delete(o.dbs, db.name)
		}
	})
	o.send(req.rt, map[string]any{"t": "upgrade", "req": req.id, "conn": c.id, "tx": idb.next, "old": old, "new": req.version, "stores": db.schema()}, nil)
}

// done drops the first request waiting for database name, which finished,
// and starts the next.
func (o *idbOrigin) done(name string) {
	if q := o.queues[name]; len(q) > 0 {
		o.queues[name] = q[1:]
	}
	o.pump(name)
}

func (o *idbOrigin) connect(req *idbOpen, db *idbDB) *idbConn {
	idb := req.rt.idb
	idb.next++
	c := &idbConn{rt: req.rt, owner: idb, id: idb.next, db: db}
	db.conns = append(db.conns, c)
	idb.conns[c.id] = c
	return c
}

// closed takes connection c, which closed, from its database, carrying
// on the request waiting for it to.
func (o *idbOrigin) closed(c *idbConn) {
	db := c.db
	db.conns = slices.DeleteFunc(db.conns, func(x *idbConn) bool { return x == c })
	delete(c.owner.conns, c.id)
	q := o.queues[db.name]
	if len(q) == 0 || q[0].db != db {
		return
	}
	if req := q[0]; !req.checked {
		o.notified(req, c)
	} else if len(db.conns) == 0 {
		o.proceed(req)
	}
}

// idbClose closes what the runtime's scripts have open, as it closes:
// its transactions abort, and its connections and requests go.
func (r *Runtime) idbClose() {
	idb := r.idb
	if idb == nil {
		return
	}
	o := idb.origin
	o.lock(r)
	defer o.unlock()
	r.idb = nil
	for _, tx := range idb.txs {
		tx.abort()
	}
	var restart []string
	for name, q := range o.queues {
		if len(q) > 0 && q[0].rt == r && q[0].started {
			restart = append(restart, name)
		}
		o.queues[name] = slices.DeleteFunc(q, func(x *idbOpen) bool { return x.rt == r })
	}
	for _, c := range idb.conns {
		o.closed(c)
	}
	for _, name := range restart {
		o.pump(name)
	}
}

func (tx *idbTx) abort() {
	for i := len(tx.undo) - 1; i >= 0; i-- {
		tx.undo[i]()
	}
	tx.undo = nil
}

// schema is the database's object stores and their indexes, by name, as
// its scripts take them.
func (db *idbDB) schema() []any {
	var out []any
	for _, name := range sortedKeys(db.stores) {
		st := db.stores[name]
		var ixs []any
		for _, n := range sortedKeys(st.indexes) {
			ix := st.indexes[n]
			ixs = append(ixs, map[string]any{"name": ix.name, "keyPath": ix.keyPath, "unique": ix.unique, "multiEntry": ix.multi})
		}
		out = append(out, map[string]any{"name": st.name, "keyPath": st.keyPath, "autoIncrement": st.autoInc, "indexes": ixs})
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

// ── records ─────────────────────────────────────────────────────────────

func (st *idbStore) find(key string) (int, bool) {
	return slices.BinarySearchFunc(st.records, key, func(r *idbRecord, k string) int { return strings.Compare(r.key, k) })
}

func (ix *idbIndex) find(e idbEntry) (int, bool) {
	return slices.BinarySearchFunc(ix.entries, e, cmpEntry)
}

func cmpEntry(a, b idbEntry) int {
	if c := strings.Compare(a.key, b.key); c != 0 {
		return c
	}
	return strings.Compare(a.primary, b.primary)
}

// set makes rec the record of key, nil for none, keeping the indexes,
// and gives the record it replaced.
func (st *idbStore) set(key string, rec *idbRecord) *idbRecord {
	i, found := st.find(key)
	var old *idbRecord
	if found {
		old = st.records[i]
		for ix, ks := range old.keys {
			for _, k := range ks {
				if j, ok := ix.find(idbEntry{k, key}); ok {
					ix.entries = slices.Delete(ix.entries, j, j+1)
				}
			}
		}
	}
	switch {
	case rec == nil && found:
		st.records = slices.Delete(st.records, i, i+1)
	case rec == nil:
	case found:
		st.records[i] = rec
	default:
		st.records = slices.Insert(st.records, i, rec)
	}
	if rec != nil {
		for ix, ks := range rec.keys {
			for _, k := range ks {
				e := idbEntry{k, key}
				if j, ok := ix.find(e); !ok {
					ix.entries = slices.Insert(ix.entries, j, e)
				}
			}
		}
	}
	return old
}

// put stores value under key, with its keys in the store's indexes, unless
// noOverwrite and a record has the key, or the keys break a unique index:
// it then gives why, an error message.
func (tx *idbTx) put(st *idbStore, key string, value []byte, keys map[*idbIndex][]string, noOverwrite bool) string {
	_, found := st.find(key)
	if found && noOverwrite {
		return "Key already exists in the object store."
	}
	for ix, ks := range keys {
		if !ix.unique {
			continue
		}
		for _, k := range ks {
			j, _ := ix.find(idbEntry{k, ""})
			if j < len(ix.entries) && ix.entries[j].key == k && (ix.entries[j].primary != key || j+1 < len(ix.entries) && ix.entries[j+1].key == k) {
				return "Unable to add key to index '" + ix.name + "': at least one key does not satisfy the uniqueness requirements."
			}
		}
	}
	if n, ok := idbNumber(key); ok && st.autoInc {
		if v := int64(math.Floor(math.Min(n, 1<<53))); v >= st.current {
			old := st.current
			st.current = v + 1
			tx.undo = append(tx.undo, func() { st.current = old })
		}
	}
	old := st.set(key, &idbRecord{key: key, value: value, keys: keys})
	tx.undo = append(tx.undo, func() { st.set(key, old) })
	return ""
}

// idbNumber is the number key k encodes, if it is one: tag 0x10 and the
// bits of the float64, the sign bit set for one not negative and every
// bit flipped for one negative, big-endian, each byte a character.
func idbNumber(k string) (float64, bool) {
	rs := []rune(k)
	if len(rs) != 9 || rs[0] != 0x10 {
		return 0, false
	}
	var b uint64
	for _, c := range rs[1:] {
		b = b<<8 | uint64(c)
	}
	if b&(1<<63) != 0 {
		b &^= 1 << 63
	} else {
		b = ^b
	}
	return math.Float64frombits(b), true
}

// ── ranges and cursors ──────────────────────────────────────────────────

// idbRange is a key range: lower and upper bounds, "" for none, and
// whether each is open.
type idbRange struct {
	Lower, Upper         string
	LowerOpen, UpperOpen bool
}

// idbList is what a cursor goes through: an object store's records, whose
// primary keys are their keys, or an index's entries.
type idbList struct {
	st *idbStore
	ix *idbIndex
}

func (l idbList) len() int {
	if l.ix != nil {
		return len(l.ix.entries)
	}
	return len(l.st.records)
}

func (l idbList) at(i int) idbEntry {
	if l.ix != nil {
		return l.ix.entries[i]
	}
	return idbEntry{l.st.records[i].key, l.st.records[i].key}
}

// first is the index of the first entry not before e, or after it if
// strict.
func (l idbList) first(e idbEntry, strict bool) int {
	n := l.len()
	lo, hi := 0, n
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		c := cmpEntry(l.at(m), e)
		if c < 0 || strict && c == 0 {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo
}

// in reports whether entry e's key is in range rg.
func (rg idbRange) in(e idbEntry) bool {
	if rg.Lower != "" {
		if c := strings.Compare(e.key, rg.Lower); c < 0 || c == 0 && rg.LowerOpen {
			return false
		}
	}
	if rg.Upper != "" {
		if c := strings.Compare(e.key, rg.Upper); c > 0 || c == 0 && rg.UpperOpen {
			return false
		}
	}
	return true
}

// idbStep is where a cursor iterating l in direction dir goes next, as
// IndexedDB's "iterate a cursor" has it: from position, its key and
// primary key, "" for none, to the first entry (or last, going back) in
// range rg past it and not before key and primary, "" for none: the index
// of the entry, or -1.
func (l idbList) step(rg idbRange, dir string, pos, posPrimary, key, primary string) int {
	n := l.len()
	unique := strings.HasSuffix(dir, "unique")
	if !strings.HasPrefix(dir, "prev") {
		i := 0
		if rg.Lower != "" {
			if rg.LowerOpen {
				i = l.first(idbEntry{rg.Lower, idbInfinite}, true)
			} else {
				i = l.first(idbEntry{rg.Lower, ""}, false)
			}
		}
		if pos != "" {
			if unique || l.ix == nil {
				i = max(i, l.first(idbEntry{pos, idbInfinite}, true))
			} else {
				i = max(i, l.first(idbEntry{pos, posPrimary}, true))
			}
		}
		if key != "" {
			i = max(i, l.first(idbEntry{key, primary}, false))
		}
		if i >= n || !rg.in(l.at(i)) {
			return -1
		}
		return i
	}
	i := n - 1
	if rg.Upper != "" {
		if rg.UpperOpen {
			i = l.first(idbEntry{rg.Upper, ""}, false) - 1
		} else {
			i = l.first(idbEntry{rg.Upper, idbInfinite}, true) - 1
		}
	}
	if pos != "" {
		if unique || l.ix == nil {
			i = min(i, l.first(idbEntry{pos, ""}, false)-1)
		} else {
			i = min(i, l.first(idbEntry{pos, posPrimary}, false)-1)
		}
	}
	if key != "" {
		p := primary
		if p == "" {
			p = idbInfinite
		}
		i = min(i, l.first(idbEntry{key, p}, true)-1)
	}
	if i < 0 || !rg.in(l.at(i)) {
		return -1
	}
	if unique {
		i = l.first(idbEntry{l.at(i).key, ""}, false)
	}
	return i
}

// ── host functions ──────────────────────────────────────────────────────

func (r *Runtime) idbHost(setHost func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	set := func(name string, f func(c wjs.FunctionCall) (wjs.Value, error)) {
		setHost(name, func(c wjs.FunctionCall) (wjs.Value, error) {
			o := r.indexedDB().origin
			o.lock(r)
			defer o.unlock()
			return f(c)
		})
	}
	str := func(c wjs.FunctionCall, i int) string { return c.Argument(i).String() }
	num := func(c wjs.FunctionCall, i int) float64 {
		n, _ := c.Argument(i).ToNumber()
		return n
	}
	tx := func(c wjs.FunctionCall) *idbTx { return r.indexedDB().txs[int(num(c, 0))] }
	store := func(c wjs.FunctionCall) (*idbTx, *idbStore) {
		t := tx(c)
		if t == nil {
			return nil, nil
		}
		return t, t.db.stores[str(c, 1)]
	}
	list := func(c wjs.FunctionCall) (*idbTx, idbList, bool) {
		t, st := store(c)
		if st == nil {
			return nil, idbList{}, false
		}
		l := idbList{st: st}
		if ix := c.Argument(2); !ix.IsNull() && !ix.IsUndefined() {
			l.ix = st.indexes[ix.String()]
			if l.ix == nil {
				return nil, idbList{}, false
			}
		}
		return t, l, true
	}
	rangeOf := func(c wjs.FunctionCall, i int) idbRange {
		var rg idbRange
		if v := c.Argument(i); !v.IsNull() && !v.IsUndefined() {
			json.Unmarshal([]byte(v.String()), &rg)
		}
		return rg
	}
	value := func(b []byte) wjs.Value {
		v, err := r.deserialize(b, nil, wjs.Value{})
		if err != nil {
			panic(err)
		}
		return v
	}
	record := func(l idbList, e idbEntry) *idbRecord {
		i, _ := l.st.find(e.primary)
		return l.st.records[i]
	}
	undef := wjs.Value{}

	// idbListen takes the function of the scripts that the database's
	// events go to.
	set("idbListen", func(c wjs.FunctionCall) (wjs.Value, error) {
		idb := r.indexedDB()
		idb.notify, idb.listening = c.Argument(0).Keep(), true
		return undef, nil
	})
	// idbTask queues a task that runs the next of the scripts' tasks.
	setHost("idbTask", func(c wjs.FunctionCall) (wjs.Value, error) {
		r.queueTask(func() {
			if r.idb != nil && r.idb.listening {
				r.call(r.idb.notify, r.val(""))
			}
		})
		return undef, nil
	})
	// idbOpen asks to open database name at version, 0 for its own,
	// or to delete it, for request id.
	set("idbOpen", func(c wjs.FunctionCall) (wjs.Value, error) {
		idb := r.indexedDB()
		name := str(c, 0)
		req := &idbOpen{rt: r, id: int(num(c, 2)), name: name, version: num(c, 1), del: c.Argument(3).ToBoolean()}
		idb.origin.queues[name] = append(idb.origin.queues[name], req)
		idb.origin.pump(name)
		return undef, nil
	})
	set("idbClosed", func(c wjs.FunctionCall) (wjs.Value, error) {
		idb := r.indexedDB()
		if conn := idb.conns[int(num(c, 0))]; conn != nil {
			idb.origin.closed(conn)
		}
		return undef, nil
	})
	// idbUpgraded is called once the upgrade of connection id finished.
	set("idbUpgraded", func(c wjs.FunctionCall) (wjs.Value, error) {
		idb := r.indexedDB()
		if conn := idb.conns[int(num(c, 0))]; conn != nil {
			if q := idb.origin.queues[conn.db.name]; len(q) > 0 && q[0].rt == r {
				idb.origin.done(conn.db.name)
			}
		}
		return undef, nil
	})
	set("idbDatabases", func(c wjs.FunctionCall) (wjs.Value, error) {
		o := r.indexedDB().origin
		var out []any
		for _, name := range sortedKeys(o.dbs) {
			if db := o.dbs[name]; db.version > 0 {
				out = append(out, map[string]any{"name": name, "version": db.version})
			}
		}
		b, _ := json.Marshal(out)
		return r.val(string(b)), nil
	})
	set("idbBegin", func(c wjs.FunctionCall) (wjs.Value, error) {
		idb := r.indexedDB()
		conn := idb.conns[int(num(c, 0))]
		if conn == nil {
			return r.val(0), nil
		}
		idb.next++
		idb.txs[idb.next] = &idbTx{db: conn.db}
		return r.val(idb.next), nil
	})
	// idbEnd commits transaction id, or aborts it, undoing what it did.
	set("idbEnd", func(c wjs.FunctionCall) (wjs.Value, error) {
		idb := r.indexedDB()
		id := int(num(c, 0))
		if t := idb.txs[id]; t != nil {
			if !c.Argument(1).ToBoolean() {
				t.abort()
			}
			delete(idb.txs, id)
		}
		return undef, nil
	})
	// idbNextKey generates a key for the store, -1 once there are none.
	set("idbNextKey", func(c wjs.FunctionCall) (wjs.Value, error) {
		t, st := store(c)
		if st == nil || st.current > 1<<53 {
			return r.val(-1), nil
		}
		k := st.current
		st.current++
		t.undo = append(t.undo, func() { st.current = k })
		return r.val(k), nil
	})
	// idbPut stores value under key, with its keys in each index, as
	// JSON, giving why it failed or "".
	set("idbPut", func(c wjs.FunctionCall) (wjs.Value, error) {
		t, st := store(c)
		if st == nil {
			return r.val("The object store was not found."), nil
		}
		data, _, err := r.serialize(c.Argument(3), wjs.Value{})
		if err != nil {
			return undef, err
		}
		var byName map[string][]string
		json.Unmarshal([]byte(str(c, 4)), &byName)
		keys := map[*idbIndex][]string{}
		for name, ks := range byName {
			if ix := st.indexes[name]; ix != nil && len(ks) > 0 {
				keys[ix] = ks
			}
		}
		return r.val(t.put(st, str(c, 2), data, keys, c.Argument(5).ToBoolean())), nil
	})
	// idbQuery does op to the records or index entries in a range, as
	// many as count, 0 for all, in direction dir: get, getKey, getAll,
	// getAllKeys, getAllRecords, count or delete.
	set("idbQuery", func(c wjs.FunctionCall) (wjs.Value, error) {
		t, l, ok := list(c)
		if !ok {
			return undef, nil
		}
		rg, op, count, dir := rangeOf(c, 3), str(c, 4), int(num(c, 5)), str(c, 6)
		if dir == "" || dir == "undefined" {
			dir = "next"
		}
		var found []idbEntry
		if op == "count" && l.ix == nil {
			lo := l.step(rg, "next", "", "", "", "")
			if lo < 0 {
				return r.val(0), nil
			}
			hi := l.step(rg, "prev", "", "", "", "")
			return r.val(hi - lo + 1), nil
		}
		pos, posPrimary := "", ""
		for count == 0 || len(found) < count {
			i := l.step(rg, dir, pos, posPrimary, "", "")
			if i < 0 {
				break
			}
			e := l.at(i)
			found = append(found, e)
			pos, posPrimary = e.key, e.primary
			if op == "get" || op == "getKey" {
				break
			}
		}
		switch op {
		case "count":
			return r.val(len(found)), nil
		case "delete":
			for _, e := range found {
				old := l.st.set(e.key, nil)
				st := l.st
				t.undo = append(t.undo, func() { st.set(old.key, old) })
			}
			return undef, nil
		case "get":
			if len(found) == 0 {
				return undef, nil
			}
			return value(record(l, found[0]).value), nil
		case "getKey":
			if len(found) == 0 {
				return undef, nil
			}
			return r.val(found[0].primary), nil
		}
		vs := make([]wjs.Value, len(found))
		for i, e := range found {
			switch op {
			case "getAll":
				vs[i] = value(record(l, e).value)
			case "getAllKeys":
				vs[i] = r.val(e.primary)
			default:
				a, err := r.vm.NewArray(r.val(e.key), r.val(e.primary), value(record(l, e).value))
				if err != nil {
					return undef, err
				}
				vs[i] = a
			}
		}
		return r.vm.NewArray(vs...)
	})
	// idbCursor moves a cursor over a range in direction dir from its
	// position, its key and primary key, to the first entry not before key
	// and primary, count times, giving the key, primary key and, with
	// values, the value of the entry it is at, or null.
	set("idbCursor", func(c wjs.FunctionCall) (wjs.Value, error) {
		_, l, ok := list(c)
		if !ok {
			return r.val(nil), nil
		}
		rg, dir := rangeOf(c, 3), str(c, 4)
		pos, posPrimary, key, primary := str(c, 5), str(c, 6), str(c, 7), str(c, 8)
		i := -1
		for n := max(int(num(c, 9)), 1); n > 0; n-- {
			if i = l.step(rg, dir, pos, posPrimary, key, primary); i < 0 {
				return r.val(nil), nil
			}
			e := l.at(i)
			pos, posPrimary = e.key, e.primary
		}
		e := l.at(i)
		if !c.Argument(10).ToBoolean() {
			return r.vm.NewArray(r.val(e.key), r.val(e.primary))
		}
		return r.vm.NewArray(r.val(e.key), r.val(e.primary), value(record(l, e).value))
	})
	set("idbClear", func(c wjs.FunctionCall) (wjs.Value, error) {
		t, st := store(c)
		if st == nil {
			return undef, nil
		}
		recs := st.records
		entries := map[*idbIndex][]idbEntry{}
		for _, ix := range st.indexes {
			entries[ix] = ix.entries
			ix.entries = nil
		}
		st.records = nil
		t.undo = append(t.undo, func() {
			st.records = recs
			for ix, es := range entries {
				ix.entries = es
			}
		})
		return undef, nil
	})
	// idbScan gives the store's records, each its key and value.
	set("idbScan", func(c wjs.FunctionCall) (wjs.Value, error) {
		_, st := store(c)
		if st == nil {
			return r.vm.NewArray()
		}
		vs := make([]wjs.Value, len(st.records))
		for i, rec := range st.records {
			a, err := r.vm.NewArray(r.val(rec.key), value(rec.value))
			if err != nil {
				return undef, err
			}
			vs[i] = a
		}
		return r.vm.NewArray(vs...)
	})
	// idbSchema changes the object stores and indexes in a version change
	// transaction, as JSON op has it, giving why it failed or "".
	set("idbSchema", func(c wjs.FunctionCall) (wjs.Value, error) {
		t := tx(c)
		if t == nil {
			return r.val(""), nil
		}
		var op struct {
			Op, Store, Name, To string
			KeyPath             json.RawMessage
			AutoIncrement       bool
			Unique, MultiEntry  bool
			Keys                [][]any
		}
		json.Unmarshal([]byte(str(c, 1)), &op)
		return r.val(t.schema(op.Op, op.Store, op.Name, op.To, op.KeyPath, op.AutoIncrement, op.Unique, op.MultiEntry, op.Keys)), nil
	})
}

// schema does op to the database's object stores and indexes: makes,
// deletes or renames store, or index name of store, to to. A new index
// takes keys, each a primary key and the keys of its record.
func (tx *idbTx) schema(op, store, name, to string, keyPath json.RawMessage, autoInc, unique, multi bool, keys [][]any) string {
	db := tx.db
	st := db.stores[store]
	switch op {
	case "createStore":
		st = &idbStore{name: store, keyPath: keyPath, autoInc: autoInc, current: 1, indexes: map[string]*idbIndex{}}
		db.stores[store] = st
		tx.undo = append(tx.undo, func() { delete(db.stores, store) })
	case "deleteStore":
		delete(db.stores, store)
		tx.undo = append(tx.undo, func() { db.stores[store] = st })
	case "renameStore":
		delete(db.stores, store)
		st.name = to
		db.stores[to] = st
		tx.undo = append(tx.undo, func() {
			delete(db.stores, to)
			st.name = store
			db.stores[store] = st
		})
	case "createIndex":
		ix := &idbIndex{name: name, keyPath: keyPath, unique: unique, multi: multi}
		st.indexes[name] = ix
		tx.undo = append(tx.undo, func() {
			delete(st.indexes, name)
			for _, rec := range st.records {
				delete(rec.keys, ix)
			}
		})
		var failed string
		for _, kk := range keys {
			if len(kk) != 2 {
				continue
			}
			primary, _ := kk[0].(string)
			list, _ := kk[1].([]any)
			i, ok := st.find(primary)
			if !ok {
				continue
			}
			rec := st.records[i]
			for _, k := range list {
				ks, _ := k.(string)
				e := idbEntry{ks, primary}
				j, found := ix.find(e)
				if found {
					continue
				}
				if unique && (j < len(ix.entries) && ix.entries[j].key == ks || j > 0 && ix.entries[j-1].key == ks) {
					failed = "Unable to add key to index '" + name + "': at least one key does not satisfy the uniqueness requirements."
				}
				ix.entries = slices.Insert(ix.entries, j, e)
				if rec.keys == nil {
					rec.keys = map[*idbIndex][]string{}
				}
				rec.keys[ix] = append(rec.keys[ix], ks)
			}
		}
		return failed
	case "deleteIndex":
		ix := st.indexes[name]
		delete(st.indexes, name)
		tx.undo = append(tx.undo, func() { st.indexes[name] = ix })
	case "renameIndex":
		ix := st.indexes[name]
		delete(st.indexes, name)
		ix.name = to
		st.indexes[to] = ix
		tx.undo = append(tx.undo, func() {
			delete(st.indexes, to)
			ix.name = name
			st.indexes[name] = ix
		})
	}
	return ""
}
