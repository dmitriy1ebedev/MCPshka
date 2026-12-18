package hostboot

import (
	"strings"
	"testing"
)

func TestRestartLoopAndBootBlockers(t *testing.T) {
	journal := strings.NewReader(
		"{\"UNIT\":\"example.service\",\"MESSAGE_ID\":\"" + startingID + "\"}\n" +
			"{\"UNIT\":\"example.service\",\"MESSAGE_ID\":\"" + failedID + "\"}\n" +
			"{\"UNIT\":\"example.service\",\"MESSAGE_ID\":\"" + startingID + "\"}\n" +
			"{\"UNIT\":\"example.service\",\"MESSAGE_ID\":\"" + failedID + "\"}\n" +
			"{\"UNIT\":\"example.service\",\"MESSAGE_ID\":\"" + startingID + "\"}\n" +
			"{\"UNIT\":\"example.service\",\"MESSAGE_ID\":\"" + failedID + "\",\"MESSAGE\":\"Failed with result 'exit-code'\"}\n")
	loops, err := scanLoops(journal)
	if err != nil || len(loops) != 1 || loops[0].Unit != "example.service" || loops[0].Starts != 3 || loops[0].Failures != 3 || loops[0].LastError != "Failed with result 'exit-code'" {
		t.Fatalf("loops = %+v, %v", loops, err)
	}

	blockers, waiting := bootBlockers("68 multi-user.target start waiting\n\tWaiting for job 52 (example.target/start)\n52 example.target start waiting\n\tWaiting for job 19 (example.service/start)\n19 example.service start running\n33 other.service start running\n")
	if !waiting || strings.Join(blockers, ",") != "example.service,example.target" {
		t.Fatalf("blockers = %v", blockers)
	}
}
