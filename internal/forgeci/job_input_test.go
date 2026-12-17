package forgeci

import (
	"testing"
	"time"
)

// 30.11: the publish must not wait in the H96 heavy FIFO behind H96's own
// test — the shards exist to take load off it.
func TestDistributedPublishBypassesHeavyQueue(t *testing.T) {
	for _, mode := range []string{"plan", "publish", "status"} {
		_, opts, err := JobInput("distributed", mode, sha, "retry", "test-holder", "")
		if err != nil {
			t.Fatal(err)
		}
		if opts.LowPriority || opts.HolderToken != "test-holder" {
			t.Fatalf("%s: queued behind heavy work or wrong lease", mode)
		}
		if mode == "publish" && (!opts.DisableLowPriority || opts.CPUTimeLimit != 6*time.Minute || opts.Timeout <= opts.CPUTimeLimit || opts.CPUQuotaPercent != 50) {
			t.Fatalf("%s: wrong CPU or wall budget", mode)
		}
	}
}
