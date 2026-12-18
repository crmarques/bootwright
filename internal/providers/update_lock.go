package providers

// lockedPlay is a rhel-update play. Its observer answers only while it holds
// the host's update lock that every apply module holds for its whole run
// (OS-68), so a stopped controller worker admits the stop by itself.
type lockedPlay struct{ *playStep }

// ObservesRemoteWork: OS-68.
func (lockedPlay) ObservesRemoteWork() {}
