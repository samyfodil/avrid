package browser

import (
	"net/http/httptest"
	"testing"
)

// TestXPath checks document.evaluate against Chrome 143
// (zz_loc/xpath/want.mjs): what each axis, node test, operator and
// function finds and comes to, in each result type, the errors of
// expressions that are not XPath or name namespaces no resolver knows, the
// interfaces of XPathResult, XPathExpression and XPathEvaluator, and
// iterators the document's mutations invalidate. Two of Chrome's answers
// are left out: it numbers each document's mutations apart, where the
// page numbers all of them together, and does not count setting an inline
// style through CSSOM as one.
func TestXPath(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(pageServer(t, "xpath", result))
	defer srv.Close()
	compareLines(t, "xpath", pageResult(t, srv.URL+"/", result))
}
