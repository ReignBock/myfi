package oidctest

// User is a made-up person the fake provider can sign in as.
type User struct {
	Sub     string
	Name    string
	Picture string
	Groups  []string
}

// The made-up people. Groups "family" and "admins" are the test
// configuration's user group and admin group.
var (
	Jordan     = User{Sub: "jordan", Name: "Jordan", Groups: []string{"family"}}
	Casey      = User{Sub: "casey", Name: "Casey", Groups: []string{"family"}}
	Riley      = User{Sub: "riley", Name: "Riley", Groups: []string{"family"}}
	Sam        = User{Sub: "sam", Name: "Sam", Groups: []string{"family"}}
	AdminAvery = User{Sub: "admin-avery", Name: "Admin Avery", Groups: []string{"admins", "family"}}
	Outsider   = User{Sub: "outsider", Name: "Outsider", Groups: []string{}}
)

func allUsers() []User {
	return []User{Jordan, Casey, Riley, Sam, AdminAvery, Outsider}
}
