package edit

// UserKey is the lookup key for a user name.
func UserKey(name string) string {
	return "user:" + Normalize(name)
}

// SameUser reports whether two names refer to one user.
func SameUser(a, b string) bool {
	return Normalize(a) == Normalize(b)
}
