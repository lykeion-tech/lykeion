//go:build !unix

package agent

// SweepRunHomes does nothing where no agent can be run.
func SweepRunHomes() {}
