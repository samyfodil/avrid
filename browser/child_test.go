package browser

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

// inChildEnv marks a run of the tests whose contexts each run in a child
// process, and hookEnv a child whose calls named by it hang or crash.
const (
	inChildEnv = "AVRID_TEST_IN_CHILD"
	hookEnv    = "AVRID_TEST_CHILD_HOOK"
)

// TestMain serves as a context's process when the tests start one, the
// test binary run again, which the hooks of hookEnv can make hang or
// crash.
func TestMain(m *testing.M) {
	if h := os.Getenv(hookEnv); h != "" {
		what, name, _ := strings.Cut(h, ":")
		serveHook = func(call string) {
			if call != name {
				return
			}
			switch what {
			case "hang":
				select {}
			case "crash":
				// A stack overflowing is a fatal error, which no recover
				// catches.
				debug.SetMaxStack(1 << 20)
				var deep func(int) int
				deep = func(n int) int { return deep(n+1) + 1 }
				deep(0)
			}
		}
	}
	Serve()
	os.Exit(m.Run())
}

// childSuite are the tests of the automation API that TestInChild runs
// again with each context in a child process.
var childSuite = []string{"TestGoto", "TestWaitUntil", "TestNavigationHook", "TestEvaluate", "TestContexts",
	"TestConsoleAndDialogs", "TestScreenshot", "TestSnapshot", "TestUnload", "TestBeforeUnload", "TestActionsChrome",
	"TestActionWaits", "TestActionNavigates", "TestLocators", "TestLocatorRoles", "TestLocatorSelectors", "TestLocatorCalls", "TestWaitFor", "TestFrames", "TestFrameGotoChrome", "TestFrameHistoryChrome", "TestRedirectReferrerChrome", "TestEventCoordinates", "TestLayerXYChrome",
	"TestInputChrome", "TestClickOptions", "TestInitScripts", "TestScreenshotsChrome", "TestCookiesChrome", "TestIndexedDBStateChrome", "TestRoutingChrome", "TestRouteFetchChrome", "TestRouteWebSocketChrome", "TestCORSChrome", "TestPreflightCacheChrome", "TestHTTPCacheChrome", "TestBackChrome", "TestBackReferrerChrome", "TestBackRestoreOrderChrome", "TestBackFilesChrome", "TestBackPostChrome", "TestFrameBackPostChrome", "TestOpaqueOriginChrome", "TestCrossOriginWindowChrome", "TestFrameDownloadChrome", "TestFrameBeforeUnloadChrome", "TestFrameClock", "TestFetchPreloadChrome", "TestXHRPreloadChrome", "TestServiceWorkerErrorsChrome", "TestSheetAgainChrome", "TestSheetKeptOverCollection", "TestBackgroundRequestOrder", "TestSheetImportAgainChrome", "TestSharedWorkerPortsChrome", "TestServiceWorkerPortsChrome", "TestHeadCacheChrome", "TestSharedWorkerErrorsChrome", "TestServiceWorkerSoftUpdateChrome", "TestIsValueChrome", "TestBlankFrameHistoryChrome", "TestXPathIteratorChrome", "TestTrackPreloadChrome", "TestStaleWhileRevalidateChrome", "TestStaleRevalidationEvents", "TestFailedLoadsChrome", "TestLinkHintsChrome", "TestModuleMIMEChrome", "TestProxyTunnel", "TestUploadChrome", "TestSrcdocChrome", "TestSrcdocPaintChrome", "TestBlankFramePaintChrome", "TestBlankFrameGeometryChrome", "TestBlankFrameCrossingChrome", "TestBlankFrameLoadChrome", "TestBlankFrameSelectionChrome", "TestBlankFrameClickChrome", "TestFrameReferrerChrome", "TestBlankFrameBaseChrome", "TestBaseChrome", "TestBlankFrameNavigateChrome", "TestBlankFrameCSSOMChrome", "TestBlankFrameScrollChrome", "TestBlankFrameTargetChrome", "TestFrameSrcRemovedChrome", "TestBlankFrameNestedChrome", "TestBlankFrameBoxScrollChrome", "TestBlankFrameScrollIntoViewChrome", "TestDropFilesChrome", "TestDragOut", "TestNotifications", "TestContextClipboard", "TestClockChrome", "TestClockAnimationsChrome", "TestClockFrames", "TestEditChrome", "TestEditSpacesChrome", "TestEditPlainChrome", "TestEditCommandsChrome", "TestEditKeysChrome", "TestCaretChrome", "TestEditLinesChrome", "TestSelectionPaintChrome", "TestShadowSelectionChrome", "TestKeyScrollChrome", "TestKeyScrollFramesChrome", "TestFormatChrome", "TestFormatDeepChrome", "TestFormatKeysChrome", "TestUndoChrome", "TestFieldSelectionChrome", "TestInsertHTMLChrome", "TestPasteChrome", "TestPasteTextChrome", "TestEditBlocksChrome", "TestEditSplitChrome", "TestEditHostsChrome", "TestScrollWhileParsingChrome", "TestFrameEditChrome", "TestSelectionEventsChrome", "TestMouseSelectionChrome", "TestCopyTextChrome", "TestDropChrome", "TestEditStyleChrome", "TestImageCaretChrome", "TestInlineBlockCaretChrome", "TestEvaluateGestureChrome", "TestLocationBaseChrome", "TestEvaluateValuesChrome", "TestDocumentOpenChrome", "TestPopupChrome", "TestDownloadChrome", "TestDownloadCancelChrome", "TestDownloadRequestsChrome", "TestFailedTimingChrome"}

// TestInChild runs the tests of the automation API again, each context in
// a child process: the test binary run again.
func TestInChild(t *testing.T) {
	if os.Getenv(inChildEnv) != "" {
		t.Skip("already in a child")
	}
	if testing.Short() {
		t.Skip("short")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^("+strings.Join(childSuite, "|")+")$", "-test.count=1")
	cmd.Env = append(os.Environ(), inChildEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the automation tests with contexts in child processes: %v\n%s", err, out)
	}
}

// launchChild is a browser whose contexts each run in a child process,
// whose calls named in hook, as hookEnv has it, hang or crash, closed when
// the test ends.
func launchChild(t *testing.T, hook string) *Browser {
	t.Helper()
	t.Setenv(hookEnv, hook)
	b, err := Launch(LaunchOptions{Process: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

// TestChildCrashes checks that a context's process ending in a fatal
// error, which no recover catches, fails the call under way and the
// calls after it, its other pages' too, with ErrProcessEnded and what the
// process wrote, and that the program and its other contexts carry on.
func TestChildCrashes(t *testing.T) {
	b := launchChild(t, "crash:Title")
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := p.Title(ctx); !errors.Is(err, ErrProcessEnded) || !strings.Contains(err.Error(), "stack overflow") {
		t.Fatalf("a call that crashes the process: %v", err)
	}
	if _, err := other.URL(ctx); !errors.Is(err, ErrProcessEnded) {
		t.Errorf("a call on another page after: %v", err)
	}
	t.Setenv(hookEnv, "")
	c2, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := c2.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if u, err := p2.URL(ctx); err != nil || u != "about:blank" {
		t.Errorf("another context after: %q, %v", u, err)
	}
}

// TestChildHangs checks that a context's process that stops answering is
// killed once a call has waited the page's hang time and childSlack past
// its context's end, the call failing with ErrHung.
func TestChildHangs(t *testing.T) {
	defer func(m, s time.Duration) { hangMargin, childSlack = m, s }(hangMargin, childSlack)
	hangMargin, childSlack = 100*time.Millisecond, 100*time.Millisecond
	b := launchChild(t, "hang:Title")
	c, err := b.NewContext(ContextOptions{ScriptTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := p.Title(ctx); !errors.Is(err, ErrHung) || !errors.Is(err, ErrProcessEnded) {
		t.Fatalf("a call the process never answers: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("killed after %v", d)
	}
	if _, err := p.URL(context.Background()); !errors.Is(err, ErrProcessEnded) {
		t.Errorf("a call after: %v", err)
	}
}
