package kit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// ErrTooLarge is a read past its limit.
var ErrTooLarge = errors.New("kit: read over its limit")

// ReadAll reads r whole, or fails with ErrTooLarge past limit bytes.
func ReadAll(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1)) //nolint:forbidigo // the bounded read every other one goes through.
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%w: %d bytes", ErrTooLarge, limit)
	}
	return b, nil
}

// Decode reads r whole, within limit bytes, as JSON into v.
func Decode(r io.Reader, limit int64, v any) error {
	b, err := ReadAll(r, limit)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
