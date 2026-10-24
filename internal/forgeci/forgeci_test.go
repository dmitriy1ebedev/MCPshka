package forgeci

import (
	"strings"
	"testing"
)

const sha = "59f7e51a05d78a315218db016712328bac8e666e"

func TestArgvFixedScripts(t *testing.T) {
	for _, tc := range []struct{ provider, mode, want string }{
		{"gitverse", "publish", Root + "/packaging/gitverse/snapshot_immutable.py publish --commit " + sha},
		{"gitverse", "rerun", Root + "/packaging/gitverse/ci_rerun.py --commit " + sha},
		{"gitverse", "status", Root + "/packaging/gitverse/ci_status.py --branch mcpshka-snapshots/" + sha},
		{"moshub", "plan", Root + "/packaging/moshub/snapshot.py plan --commit " + sha},
		{"moshub", "status", Root + "/packaging/moshub/ci_status.py " + sha},
		{"sourcecraft", "publish", Root + "/packaging/forges/extra_forge.py sourcecraft publish --commit " + sha},
		{"sourcecraft", "mirror", Root + "/packaging/forges/extra_forge.py sourcecraft mirror --commit " + sha},
		{"gitflic", "status", Root + "/packaging/forges/extra_forge.py gitflic status --commit " + sha},
	} {
		argv, err := Argv(tc.provider, tc.mode, sha)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(argv[:3], " ") != "python3 -I -B" || strings.Join(argv[3:], " ") != tc.want {
			t.Fatalf("%s/%s: %q", tc.provider, tc.mode, argv)
		}
	}
}

func TestArgvRejects(t *testing.T) {
	for _, tc := range [][3]string{
		{"moshub", "rerun", sha}, {"github", "publish", sha}, {"gitflic", "mirror", sha}, {"sourcecraft", "rerun", sha}, {"gitverse", "push", sha}, {"moshub", "publish", "HEAD"},
		{"gitverse", "publish", sha[:12]}, {"gitverse", "publish", strings.ToUpper(sha)},
		{"gitverse", "publish", sha + " --force"}, {"../gitverse", "publish", sha},
	} {
		if _, err := Argv(tc[0], tc[1], tc[2]); err == nil {
			t.Fatalf("accepted %q", tc)
		}
	}
}
