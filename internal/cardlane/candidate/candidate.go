package cardcandidate

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"mcpshka/internal/archlint"
	"mcpshka/internal/cardflag"
	"mcpshka/internal/versionbump"
)

// CardStoreAuto requests the unique protected store at the pinned card base.
const CardStoreAuto = "00000000000000000000000000000000"

type GitRead func(args ...string) ([]byte, error)

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

type Candidate struct {
	Card, Base, Code, Version string
}

// CheckDiff checks the complete code delta, including both names of a rename.
func CheckDiff(git GitRead, base, code string) error {
	if !fullSHA.MatchString(base) || !fullSHA.MatchString(code) || base == code {
		return errors.New("card needs distinct full base and code commits")
	}
	if _, err := git("merge-base", "--is-ancestor", base, code); err != nil {
		return errors.New("card must be based on the pinned main")
	}
	paths, err := changedPaths(git, base, code)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("card changes no files")
	}
	if ok, reason := archlint.FastLaneAllowed(paths); !ok {
		return errors.New(reason)
	}
	return nil
}

func changedPaths(git GitRead, from, to string) ([]string, error) {
	raw, err := git("diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", from, to, "--")
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00"), nil
}

func BumpMessage(card, base string) string { return "card-release " + card + " " + base }

func ReadCandidate(git GitRead, commit string) (Candidate, error) {
	if !fullSHA.MatchString(commit) {
		return Candidate{}, errors.New("invalid card release commit")
	}
	raw, err := git("show", "-s", "--format=%P%n%B", commit)
	if err != nil {
		return Candidate{}, err
	}
	parent, message, _ := strings.Cut(string(raw), "\n")
	fields := strings.Split(strings.TrimSpace(message), " ")
	if !fullSHA.MatchString(parent) || len(fields) != 3 || fields[0] != "card-release" || !cardflag.Valid(fields[1]) || !fullSHA.MatchString(fields[2]) {
		return Candidate{}, errors.New("affected evidence requires kind=card")
	}
	return Candidate{Card: fields[1], Base: fields[2], Code: parent}, nil
}

// VerifyCandidate checks the code delta against the trusted main pin and the
// release delta against the exact three normal version edits.
func VerifyCandidate(git GitRead, base, commit string) (Candidate, error) {
	c, err := ReadCandidate(git, commit)
	if err != nil {
		return c, err
	}
	if c.Base != base {
		return c, errors.New("card base differs from protected integration target")
	}
	if err := CheckDiff(git, base, c.Code); err != nil {
		return c, err
	}
	version, edits, err := BumpPlan(git, c.Code)
	if err != nil {
		return c, err
	}
	changed, err := changedPaths(git, c.Code, commit)
	if err != nil || len(changed) != len(edits) {
		return c, errors.New("card release must change exactly the version pins")
	}
	for _, edit := range edits {
		raw, err := git("show", commit+":"+edit.Path)
		if err != nil || !bytes.Equal(raw, edit.After) {
			return c, fmt.Errorf("invalid card version edit in %s", edit.Path)
		}
		for _, head := range []string{c.Code, commit} {
			entry, err := git("ls-tree", head, "--", edit.Path)
			if err != nil || !bytes.HasPrefix(entry, []byte("100644 blob ")) {
				return c, fmt.Errorf("invalid card version pin mode in %s", edit.Path)
			}
		}
	}
	c.Version = version
	return c, nil
}

func BumpPlan(git GitRead, code string) (string, []versionbump.Edit, error) {
	if !fullSHA.MatchString(code) {
		return "", nil, errors.New("invalid card code commit")
	}
	read := func(path string) ([]byte, error) { return git("show", code+":"+path) }
	raw, err := read("VERSION")
	if err != nil {
		return "", nil, err
	}
	old, err := versionbump.Parse(strings.TrimSpace(string(raw)))
	if err != nil {
		return "", nil, err
	}
	next, err := old.NextCard()
	if err != nil {
		return "", nil, err
	}
	edits, err := versionbump.PlanFrom(read, old, next)
	return next.String(), edits, err
}
