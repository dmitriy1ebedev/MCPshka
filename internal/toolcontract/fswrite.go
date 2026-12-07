package toolcontract

import (
	"encoding/base64"
	"errors"
)

// Normalize folds the content aliases into ContentBase64. fs_read returns
// base64/text while fs_write took only content_base64: the 07.12 audit agent
// lost a try on the field name. Empty content over an existing file is
// refused: a missing field must not truncate it.
func (in *FSWriteInput) Normalize() error {
	set := 0
	for _, v := range []string{in.ContentBase64, in.Base64, in.Text} {
		if v != "" {
			set++
		}
	}
	if set > 1 {
		return errors.New("INVALID_ARGUMENT: give exactly one of content_base64, base64 or text")
	}
	switch {
	case in.Base64 != "":
		in.ContentBase64 = in.Base64
	case in.Text != "":
		in.ContentBase64 = base64.StdEncoding.EncodeToString([]byte(in.Text))
	}
	in.Base64, in.Text = "", ""
	if set == 0 && in.ExpectedSHA256 != "" && !in.Append {
		return errors.New("INVALID_ARGUMENT: no content (content_base64, base64 or text) for an existing file; refusing to truncate it")
	}
	return nil
}
