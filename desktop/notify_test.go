package desktop

import (
	"context"
	"testing"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/window"
)

type testNotifier struct{}

func (testNotifier) Show(context.Context, window.Notification, func(window.NotificationEvent)) error {
	return nil
}

func (testNotifier) Close(context.Context, string) error { return nil }

func (testNotifier) RequestPermission(context.Context, string) (string, error) { return "denied", nil }

// TestNotifier checks an app's windows show their notifications through
// Options.Notifier, else, in native windows, as the system's, the app's
// own origin allowed them without asking.
func TestNotifier(t *testing.T) {
	w := &Window{}
	a := &App{native: true}
	if nf, ok := a.tabOptions(w).Notifier.(systemNotifier); !ok {
		t.Fatalf("native: %T", a.tabOptions(w).Notifier)
	} else if state, err := nf.RequestPermission(context.Background(), Origin); state != js.NotificationsGranted || err != nil {
		t.Errorf("the app's own origin: %q %v", state, err)
	}
	a.opt.Notifier = testNotifier{}
	if nf := a.tabOptions(w).Notifier; nf != browser.Notifier(testNotifier{}) {
		t.Errorf("Options.Notifier: %T", nf)
	}
	if nf := (&App{}).tabOptions(w).Notifier; nf != nil {
		t.Errorf("not native: %T", nf)
	}
}
