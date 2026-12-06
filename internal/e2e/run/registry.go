package run

import "strings"

// lookupCheck resolves "name" or "name=arg" (the arg reaches the check as CheckCtx.Arg).
func lookupCheck(r *Registry, spec string) (CheckFunc, string) {
	name, arg, _ := strings.Cut(spec, "=")
	if r == nil || r.Checks == nil {
		return nil, arg
	}
	return r.Checks[name], arg
}

func lookupSetup(r *Registry, name string) (SetupFunc, bool) {
	if r == nil || r.Setups == nil {
		return nil, false
	}
	fn, ok := r.Setups[name]
	return fn, ok
}
