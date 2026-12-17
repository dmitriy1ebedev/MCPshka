package train

import "errors"

// Search bisects prefixes of the suspect cards, keeping every unrelated
// change on the original train tip. A passing tip without just the suspect
// confirms that removing it actually repairs the full set.
type Search struct {
	Phase     string
	Low, High int
}

func (s Search) Exclusions(cards []Card) []Card {
	switch s.Phase {
	case "baseline":
		return cards
	case "bisect":
		return cards[(s.Low+s.High)/2:]
	case "confirm":
		return cards[s.High-1 : s.High]
	default:
		return nil
	}
}

func (s *Search) Observe(red bool, n int) (culprit int, err error) {
	switch s.Phase {
	case "":
		if !red || n == 0 {
			return -1, errors.New("no card regression reproduced")
		}
		s.Phase = "baseline"
	case "baseline":
		if red {
			return -1, errors.New("tests still fail with all suspected cards removed")
		}
		s.Low, s.High, s.Phase = 0, n, "bisect"
	case "bisect":
		mid := (s.Low + s.High) / 2
		if red {
			s.High = mid
		} else {
			s.Low = mid
		}
	case "confirm":
		if red {
			return -1, errors.New("removing one card does not repair the full tip")
		}
		return s.High - 1, nil
	}
	if s.Phase == "bisect" && s.High-s.Low == 1 {
		s.Phase = "confirm"
	}
	return -1, nil
}
