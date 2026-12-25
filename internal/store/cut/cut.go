// Package cut names the steps of a write, so that a test can end the process between two of them.
package cut

// At is called at each step. Only a test replaces it.
var At = func(step string) {}
