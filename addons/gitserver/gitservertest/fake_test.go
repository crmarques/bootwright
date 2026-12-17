package gitservertest

import "testing"

func TestFake(t *testing.T) {
	// Proves: GIT-67
	Run(t, FakeBackend)
}
