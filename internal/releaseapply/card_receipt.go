package releaseapply

import (
	"errors"

	"mcpshka/internal/versionbump"
)

// CheckCardReceipt admits affected (card-lane) evidence only for the card
// release it was sealed for, installed right after its immediate predecessor.
// Full-suite evidence is not a card release and passes through.
func CheckCardReceipt(evidenceKind, receiptKind, receiptStore, cardVersion, store, version, current string) error {
	if evidenceKind != "affected" {
		return nil
	}
	if receiptKind != "card" || receiptStore != store || cardVersion != version {
		return errors.New("affected receipt does not match this card release: HOLD")
	}
	next, err := versionbump.Parse(cardVersion)
	predecessor, ok := next.PreviousCard()
	if err != nil || !ok || predecessor.String() != current {
		return errors.New("affected card release must follow the installed immediate predecessor: HOLD")
	}
	return nil
}
