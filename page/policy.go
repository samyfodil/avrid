package page

import (
	"strings"

	"github.com/samyfodil/avrid/dom"
)

// policies are the referrer policies the Referrer Policy standard names,
// in the order of the bits of a Kind that hold one; the first, none, is
// the document's policy, and the document's none the default one.
var policies = [...]string{"", "no-referrer", "no-referrer-when-downgrade", "same-origin", "origin",
	"strict-origin", "origin-when-cross-origin", "strict-origin-when-cross-origin", "unsafe-url"}

// KindPolicy is the bits of a Kind that hold a referrer policy.
const KindPolicy Kind = 0xf << policyShift

const policyShift = 8

// ReferrerPolicy is what a referrer policy p, as an element's
// referrerpolicy attribute or a script names it, adds to the kind of
// what it fetches: none for one the standard does not name, which leaves
// it to the document's.
func ReferrerPolicy(p string) Kind {
	for i, s := range policies[1:] {
		if strings.EqualFold(p, s) {
			return Kind(i+1) << policyShift
		}
	}
	return 0
}

// Policy is the referrer policy k is fetched by, "" for the document's.
func (k Kind) Policy() string { return policies[min(int(k&KindPolicy)>>policyShift, len(policies)-1)] }

// HeaderReferrerPolicy is the referrer policy the Referrer-Policy header
// values vs set, "" for none: the last token it knows of the list they
// make, as Blink's SecurityPolicy::ReferrerPolicyFromHeaderValue has it,
// none if a token it does not know has a character other than a letter
// or a hyphen.
func HeaderReferrerPolicy(vs []string) string {
	p := ""
	for _, v := range vs {
		for t := range strings.SplitSeq(v, ",") {
			t = strings.Trim(t, " \t")
			if k := ReferrerPolicy(t); k != 0 {
				p = k.Policy()
				continue
			}
			for _, c := range []byte(t) {
				if c != '-' && (c|0x20 < 'a' || c|0x20 > 'z') {
					return ""
				}
			}
		}
	}
	return p
}

// MetaReferrerPolicy is the referrer policy the content v of a <meta
// name=referrer> sets, ok if it sets one: a single token, the legacy
// keywords too, as Blink's SecurityPolicy::ReferrerPolicyFromString has
// them.
func MetaReferrerPolicy(v string) (string, bool) {
	switch strings.ToLower(v) {
	case "never", "none":
		return "no-referrer", true
	case "always":
		return "unsafe-url", true
	case "default":
		return "strict-origin-when-cross-origin", true
	case "origin-when-crossorigin":
		return "origin-when-cross-origin", true
	}
	if k := ReferrerPolicy(v); k != 0 {
		return k.Policy(), true
	}
	return "", false
}

// ReferrerPolicy is the document's referrer policy, "" for the default:
// that of Options, as its Referrer-Policy header gives it, until a <meta
// name=referrer> sets another.
func (p *Page) ReferrerPolicy() string { return p.opt.ReferrerPolicy }

// SetReferrerPolicy sets the document's referrer policy: a worker's,
// which its script's Referrer-Policy header gives it.
func (p *Page) SetReferrerPolicy(policy string) { p.opt.ReferrerPolicy = policy }

// referrerMeta has the referrer policy that meta element n names, if it
// is in the document's tree, set the document's, as Blink's
// HTMLMetaElement::ProcessContent does as one is put in the document and
// as its name or content changes. Taking it out leaves the policy.
func (p *Page) referrerMeta(n dom.Ref) {
	d := p.doc
	if !d.IsHTML(n, dom.TagMeta) {
		return
	}
	r := n
	for r != 0 && r != d.Root {
		r = d.Parent(r)
	}
	if r == 0 {
		return
	}
	name, _ := d.Attr(n, "name")
	content, ok := d.Attr(n, "content")
	if !ok || !strings.EqualFold(string(name), "referrer") {
		return
	}
	if v, ok := MetaReferrerPolicy(string(content)); ok {
		p.opt.ReferrerPolicy = v
		return
	}
	// Blink's ExecutionContext::ParseAndSetReferrerPolicy logs what it
	// cannot read.
	reason := "A policy specified by a meta element must contain only one token."
	if !strings.Contains(string(content), ",") {
		reason = "The value '" + string(content) + "' is not one of 'always', 'default', 'never', 'origin-when-crossorigin', " + policyList + "."
	}
	p.Console("error", "Failed to set referrer policy: "+reason+" The referrer policy has been left unchanged.")
}

// policyList is how Chrome lists the referrer policies it knows in the
// errors it logs.
const policyList = "'no-referrer', 'no-referrer-when-downgrade', 'origin', 'origin-when-cross-origin', 'same-origin', " +
	"'strict-origin', 'strict-origin-when-cross-origin', or 'unsafe-url'"

// HeaderReferrerPolicyError is the error Chrome logs to the console of a
// document whose Referrer-Policy header values vs set no referrer policy,
// "" for none or for values that set one.
func HeaderReferrerPolicyError(vs []string) string {
	v := strings.Join(vs, ", ")
	if v == "" || HeaderReferrerPolicy(vs) != "" {
		return ""
	}
	return "Failed to set referrer policy: The value '" + v + "' is not one of " + policyList + ". The referrer policy has been left unchanged."
}

// OnConsole has fn take what the page logs to the console, as Blink logs
// a <meta name=referrer> it cannot read: at once what it logged before,
// the last 64 of it.
func (p *Page) OnConsole(fn func(level, msg string)) {
	p.onConsole = fn
	if fn == nil {
		return
	}
	for _, m := range p.logged {
		fn(m[0], m[1])
	}
	p.logged = nil
}

// Console logs msg at level to the page's console.
func (p *Page) Console(level, msg string) {
	if p.onConsole == nil {
		if len(p.logged) == 64 {
			p.logged = p.logged[1:]
		}
		p.logged = append(p.logged, [2]string{level, msg})
		return
	}
	p.onConsole(level, msg)
}

// referrerMetasIn is referrerMeta for the meta elements in the subtree
// at n, in tree order, which a call just put in the document.
func (p *Page) referrerMetasIn(n dom.Ref) {
	d := p.doc
	for c := n; c != 0; {
		if d.Kind(c) == dom.KindElement && d.Tag(c) == dom.TagMeta {
			p.referrerMeta(c)
		}
		if k := d.FirstChild(c); k != 0 {
			c = k
			continue
		}
		for c != n && d.Next(c) == 0 {
			c = d.Parent(c)
		}
		if c == n {
			return
		}
		c = d.Next(c)
	}
}
