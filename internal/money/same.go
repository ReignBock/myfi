package money

// Same reports whether two optional values, such as amounts or IDs, are both nil or equal.
func Same[T comparable](a, b *T) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}
