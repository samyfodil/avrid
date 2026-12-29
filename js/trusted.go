package js

import wjs "github.com/samyfodil/warp/js"

// codeLike is h.codeLike(proto): a code-like object of prototype proto,
// as Blink makes a TrustedScript, which eval compiles as codeGeneration
// says.
func (r *Runtime) codeLike(c wjs.FunctionCall) (wjs.Value, error) {
	if r.codeLikes == nil {
		r.codeLikes = r.vm.NewObjectTemplate()
		r.codeLikes.SetCodeLike()
	}
	return r.codeLikes.NewInstance(c.Argument(0))
}

// codeGeneration is the code generation callback of the page's VM: eval
// compiles the text of a TrustedScript, as in Chrome, and returns any
// other object.
func (r *Runtime) codeGeneration(_, source wjs.Value, codeLike bool) (_ wjs.ModifyCodeGenerationFromStringsResult, err error) {
	defer r.caught("code generation callback", &err)
	res := wjs.ModifyCodeGenerationFromStringsResult{CodegenAllowed: true}
	if !codeLike {
		return res, nil
	}
	text, err := r.trustedText.Call(wjs.Value{}, source)
	if err != nil {
		return res, err
	}
	res.ModifiedSource = text
	return res, nil
}
