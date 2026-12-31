package container

import (
	"fmt"

	"github.com/fxamacker/cbor/v2"
)

// statsAlias avoids invoking UnmarshalCBOR recursively while decoding the
// unmodified fields.
type statsAlias Stats

// statsCBORCompat shadows key 11 (UpdateAvailable bool in the current layout)
// with a raw message so both the current bool and the pre-merge fork string
// (State) can be decoded without changing the struct tags.
type statsCBORCompat struct {
	statsAlias
	Compat11 cbor.RawMessage `cbor:"11,keyasint,omitempty"`
}

// UnmarshalCBOR decodes both the current layout (key 11 UpdateAvailable bool,
// key 14 State string) and the pre-merge fork layout (key 11 State string).
// A non-empty key 14 State wins when both layouts are present.
func (s *Stats) UnmarshalCBOR(data []byte) error {
	var compat statsCBORCompat
	if err := cbor.Unmarshal(data, &compat); err != nil {
		return err
	}
	decoded := Stats(compat.statsAlias)
	raw11 := compat.Compat11
	if len(raw11) == 0 || isCBORNull(raw11) {
		*s = decoded
		return nil
	}
	var updateAvailable bool
	if err := cbor.Unmarshal(raw11, &updateAvailable); err == nil {
		decoded.UpdateAvailable = updateAvailable
		*s = decoded
		return nil
	}
	var state string
	if err := cbor.Unmarshal(raw11, &state); err == nil {
		if decoded.State == "" {
			decoded.State = state
		}
		*s = decoded
		return nil
	}
	return fmt.Errorf("container.Stats: cbor key 11 must be bool or text string")
}

func isCBORNull(data []byte) bool {
	return len(data) == 1 && data[0] == 0xf6
}
