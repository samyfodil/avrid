package browser

import (
	"context"
	_ "embed"
	"encoding/json"
	"time"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

//go:embed idbstate.js
var idbStateScript string

// indexedDBOf is the IndexedDB databases of origin, as Playwright's
// storageState gives them.
func (c *Context) indexedDBOf(ctx context.Context, origin string) ([]IndexedDB, error) {
	res, err := c.inOrigin(ctx, origin, []byte("null"))
	if err != nil {
		return nil, err
	}
	var s string
	if err := json.Unmarshal(res, &s); err != nil {
		return nil, err
	}
	dbs := []IndexedDB{}
	return dbs, json.Unmarshal([]byte(s), &dbs)
}

// restoreIndexedDB makes the databases dbs in origin, as Playwright's
// newContext does with those of a storage state.
func (c *Context) restoreIndexedDB(ctx context.Context, origin string, dbs []IndexedDB) error {
	arg, err := json.Marshal(dbs)
	if err != nil {
		return err
	}
	_, err = c.inOrigin(ctx, origin, arg)
	return err
}

// inOrigin runs the storage state's script with arg in an empty page of
// origin, as Playwright runs its own in a page it sends there, and gives
// what it gives.
func (c *Context) inOrigin(ctx context.Context, origin string, arg []byte) ([]byte, error) {
	wake := make(chan struct{}, 1)
	rt, err := js.Open(nil, page.Options{Width: 1, Height: 1, BaseURL: origin + "/"}, js.Options{Origins: c.origins, Wake: func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}})
	if err != nil {
		return nil, err
	}
	defer rt.Close()
	var res []byte
	done := false
	rt.Evaluate(ctx, idbStateScript, arg, func(r []byte, e error) { res, err, done = r, e, true })
	for !done {
		rt.Advance(time.Millisecond)
		if done {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wake:
		case <-time.After(time.Millisecond):
		}
	}
	return res, err
}
