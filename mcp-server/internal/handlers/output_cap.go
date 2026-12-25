package handlers

import "unicode/utf8"

// outputMaxChars bounds a long read (transcript, project timeline). About
// 15,000 tokens: under the point where common clients cut a tool result.
var outputMaxChars = 60000

// fitCount returns how many of n items fit the budget, at least one when there
// are any. render(k) is the output holding k of them and must grow with k.
func fitCount(n, budget int, render func(k int) string) int {
	if n == 0 || utf8.RuneCountInString(render(n)) <= budget {
		return n
	}
	lo, hi := 1, n-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if utf8.RuneCountInString(render(mid)) <= budget {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}
