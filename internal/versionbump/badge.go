package versionbump

import "strings"

// badgeEdits moves the version badge of the READMEs with the release, so
// the exported tree needs no rewriting (R10 keeps the export byte-for-byte;
// it used to insert the badge itself). A README without exactly one badge
// of the old version is left alone. Drafted by GigaChat-2-Max, reviewed.
func badgeEdits(read func(string) ([]byte, error), from, to Version) []Edit {
	var edits []Edit
	for _, path := range []string{"README.md", "README.ru.md"} {
		raw, err := read(path)
		if err != nil {
			continue
		}
		text := string(raw)
		old := "https://img.shields.io/badge/version-" + from.String() + "-"
		if strings.Count(text, old) != 1 {
			continue
		}
		text = strings.Replace(text, old, "https://img.shields.io/badge/version-"+to.String()+"-", 1)
		text = strings.ReplaceAll(text, `alt="version `+from.String()+`"`, `alt="version `+to.String()+`"`)
		edits = append(edits, Edit{path, raw, []byte(text)})
	}
	return edits
}
