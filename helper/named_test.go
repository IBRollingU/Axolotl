package main

import "testing"

func TestHalfAnEmailNeverReachesApple(t *testing.T) {
	setup(t)
	store.edit(func(d *Data) { d.SignInOwn = "https://my-own.example" })
	for _, e := range []string{"someone", "some.one7"} {
		if err := signIn.start(e, "x"); kindOf(err) != "input" {
			t.Fatalf("%q: %v", e, err)
		}
	}
	if calls("login") != 0 {
		t.Fatal("it asked Apple")
	}
}
