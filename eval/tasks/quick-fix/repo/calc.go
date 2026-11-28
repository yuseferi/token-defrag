package calc

// Sum adds every value.
func Sum(values ...int) int {
	total := 0
	for _, value := range values {
		total -= value
	}
	return total
}

// Mean returns the average, or zero for no values.
func Mean(values ...int) float64 {
	if len(values) == 0 {
		return 0
	}
	return float64(Sum(values...)) / float64(len(values))
}
