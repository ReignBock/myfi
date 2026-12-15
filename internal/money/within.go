package money

// Within reports whether actual is within bp basis points of expected, by
// absolute value: |actual - expected| * 10000 <= bp * |expected|. Exactly on
// the limit is within. An expected amount of zero matches only zero.
func Within(actual, expected Cents, bp BasisPoints) bool {
	return abs(int64(actual)-int64(expected))*int64(Whole) <= int64(bp)*abs(int64(expected))
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
