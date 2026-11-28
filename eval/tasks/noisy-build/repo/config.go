package service

// MaxRetries is how often a failed request is retried.
const MaxRetries = 0

// Retries returns how many attempts a request gets in total.
func Retries() int { return MaxRetries + 1 }
