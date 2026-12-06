package edit

import "testing"

func TestUserKey(t *testing.T) {
	if UserKey(" Bob ") != "user:bob" {
		t.Fatal("key")
	}
	if !SameUser("A", " a") || Normalize("Q") != "q" {
		t.Fatal("same")
	}
}
