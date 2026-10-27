package searchindex

import "encoding/json"

// fitReply retains the longest ranked prefix that fits the JSON-array budget.
func fitReply(hits []Hit, maxBytes int) ([]Hit, error) {
	if len(hits) == 0 {
		return hits, nil
	}

	var encoded replyByteCounter
	encoder := json.NewEncoder(&encoded)
	size, fitted := 2, 0 // Array brackets.
	for i := range hits {
		encoded = 0
		if err := encoder.Encode(&hits[i]); err != nil {
			return nil, err
		}
		size += int(encoded) - 1 // Encode adds a newline; Marshal does not.
		if i > 0 {
			size++ // Array comma.
		}
		if size <= maxBytes {
			fitted = i + 1
		}
		// Continue encoding even after overflow to preserve selected-set errors.
	}
	if fitted == 0 {
		return nil, ErrBudgetExceeded
	}
	return hits[:fitted], nil
}

// Count encoded bytes without allocating a serialized copy of every hit.
type replyByteCounter int

func (n *replyByteCounter) Write(p []byte) (int, error) {
	*n += replyByteCounter(len(p))
	return len(p), nil
}
