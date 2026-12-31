package system

import (
	"fmt"

	"github.com/fxamacker/cbor/v2"
)

// combinedDataAlias avoids invoking UnmarshalCBOR recursively while decoding
// the unmodified fields.
type combinedDataAlias CombinedData

// combinedDataCBORCompat shadows key 5 (SystemdServicesUpdated bool in the
// current layout) with a raw message so both the current bool and the pre-merge
// fork map (Processes) can be decoded without changing the struct tags.
type combinedDataCBORCompat struct {
	combinedDataAlias
	Compat5 cbor.RawMessage `cbor:"5,keyasint,omitempty"`
}

// UnmarshalCBOR decodes both the current layout (key 5 SystemdServicesUpdated
// bool, key 8 Processes map) and the pre-merge fork layout (key 5 Processes
// map). A non-nil key 8 Processes map wins over the key 5 map.
func (c *CombinedData) UnmarshalCBOR(data []byte) error {
	var compat combinedDataCBORCompat
	if err := cbor.Unmarshal(data, &compat); err != nil {
		return err
	}
	decoded := CombinedData(compat.combinedDataAlias)
	raw5 := compat.Compat5
	if len(raw5) == 0 || isCBORNull(raw5) {
		*c = decoded
		return nil
	}
	var updated bool
	if err := cbor.Unmarshal(raw5, &updated); err == nil {
		decoded.SystemdServicesUpdated = updated
		*c = decoded
		return nil
	}
	var processes map[string]bool
	if err := cbor.Unmarshal(raw5, &processes); err != nil {
		return fmt.Errorf("system.CombinedData: cbor key 5 must be bool or map: %w", err)
	}
	if decoded.Processes == nil {
		decoded.Processes = processes
	}
	*c = decoded
	return nil
}

func isCBORNull(data []byte) bool {
	return len(data) == 1 && data[0] == 0xf6
}
