package releasecleanup

type Build struct{ Permit, Commit, Tree, Image, Broker string }

// A sealed build with no installation proof is still a future release. Keep
// every test of its commit, including evidence sealed before release_local.
func ProtectedPermits(builds []Build, manifests map[string]string, installed, retained map[string]bool) map[string]bool {
	keep, commits := map[string]bool{}, map[string]bool{}
	for _, b := range builds {
		if b.Image == "" || !installed[b.Image] || retained[b.Image] {
			keep[b.Permit], commits[b.Commit] = true, true
		}
	}
	for id, commit := range manifests {
		if commits[commit] {
			keep[id] = true
		}
	}
	return keep
}
