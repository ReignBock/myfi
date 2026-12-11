package admin

// SetBeforeRelinkUpdate makes Relink call f just before it changes the sub.
func SetBeforeRelinkUpdate(s *Service, f func()) { s.beforeRelinkUpdate = f }
