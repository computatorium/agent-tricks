// Package bundle reads reviewed JSON shipped inside the binary.
package bundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// Decode rejects misspelled fields and trailing content. Remote feeds have
// their own parsers because they can add fields independently of ax.
func Decode(name string, data []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return fmt.Errorf("decode %s: %w", name, err)
	}
	if decoder.Decode(new(json.RawMessage)) != io.EOF {
		return fmt.Errorf("decode %s: trailing content", name)
	}
	return nil
}
