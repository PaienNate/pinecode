// Package balance reads account balances and subscription windows independently
// of inference. Credentials remain in the provider repository.
package balance

import "time"

// Entry is one amount or metered window; the API maps it to a discriminated union.
type Entry struct {
	ID               string
	Kind             string
	Label            string
	Remaining        string
	Unit             string
	Used             string
	Granted          string
	ToppedUp         string
	Window           string
	SourceUnit       string
	UsedPercent      float64
	RemainingPercent float64
	ResetsAt         *time.Time
}

type Reading struct {
	Entries   []Entry
	Plan      string
	Available *bool
	Warnings  []string
}

type QueryError struct {
	Code       string
	RetryAfter time.Duration
}

func (e *QueryError) Error() string { return "balance query: " + e.Code }
func failure(code string) error     { return &QueryError{Code: code} }
