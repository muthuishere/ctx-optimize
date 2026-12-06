package run

func lookupSetup(r *Registry, name string) (SetupFunc, bool) {
	if r == nil || r.Setups == nil {
		return nil, false
	}
	fn, ok := r.Setups[name]
	return fn, ok
}
