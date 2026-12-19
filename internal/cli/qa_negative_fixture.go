package cli

// QANegativeUncovered is a temporary QA validation fixture for proving that
// insufficient coverage blocks merging. It is never part of PR #17.
func QANegativeUncovered(input int) int {
	value := input
	value++
	value += 2
	value *= 3
	value -= 4
	value += 5
	value *= 2
	value -= 1
	value += 7
	value -= 3
	value *= 2
	value += 9
	value -= 5
	value += 11
	return value
}
