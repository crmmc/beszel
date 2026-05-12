package agentconfig

import (
	"encoding/json"
	"errors"
	"time"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

const defaultRecordName = "default"

var errNoDefaultPolicy = errors.New("default agent config not found")

type Store struct {
	app core.App
}

func NewStore(app core.App) Store {
	return Store{app: app}
}

func NewVersion() uint64 {
	return uint64(time.Now().UTC().UnixMilli())
}

func (s Store) GetDefaultPolicy() (shared.Policy, error) {
	record, err := s.app.FindFirstRecordByFilter(
		"agent_config_defaults",
		"name = {:name}",
		dbx.Params{"name": defaultRecordName},
	)
	if err != nil {
		return shared.BuiltInDefault(), nil
	}
	var policy shared.Policy
	if err := decodeJSON(record.Get("config"), &policy); err != nil {
		return shared.Policy{}, err
	}
	return shared.NormalizeFullPolicy(policy), nil
}

func (s Store) SaveDefaultPolicy(policy shared.Policy) (shared.Policy, error) {
	policy = shared.NormalizeFullPolicy(policy)
	if err := shared.ValidatePolicy(policy, false); err != nil {
		return shared.Policy{}, err
	}
	record, err := s.defaultRecord()
	if err != nil {
		return shared.Policy{}, err
	}
	record.Set("name", defaultRecordName)
	record.Set("config", policy)
	record.Set("version", policy.Version)
	return policy, s.app.Save(record)
}

func (s Store) GetOverride(systemID string) (*shared.Policy, error) {
	record, err := s.app.FindRecordById("systems", systemID)
	if err != nil {
		return nil, err
	}
	if isEmptyJSON(record.Get("agent_config_override")) {
		return nil, nil
	}
	var policy shared.Policy
	if err := decodeJSON(record.Get("agent_config_override"), &policy); err != nil {
		return nil, err
	}
	return &policy, nil
}

func (s Store) SaveOverride(systemID string, policy *shared.Policy) error {
	record, err := s.app.FindRecordById("systems", systemID)
	if err != nil {
		return err
	}
	if policy == nil {
		record.Set("agent_config_override", nil)
		record.Set("agent_config_version", 0)
		return s.app.SaveNoValidate(record)
	}
	if err := shared.ValidatePolicy(*policy, true); err != nil {
		return err
	}
	record.Set("agent_config_override", policy)
	record.Set("agent_config_version", policy.Version)
	return s.app.SaveNoValidate(record)
}

func (s Store) Resolve(systemID string) (shared.Policy, error) {
	base, err := s.GetDefaultPolicy()
	if err != nil && !errors.Is(err, errNoDefaultPolicy) {
		return shared.Policy{}, err
	}
	override, err := s.GetOverride(systemID)
	if err != nil || override == nil {
		return base, err
	}
	return shared.OverlayPolicy(base, *override), nil
}

func (s Store) SaveStatus(systemID string, status shared.Status) error {
	record, err := s.app.FindRecordById("systems", systemID)
	if err != nil {
		return err
	}
	record.Set("agent_config_status", status)
	return s.app.SaveNoValidate(record)
}

func (s Store) GetStatus(systemID string) (shared.Status, error) {
	record, err := s.app.FindRecordById("systems", systemID)
	if err != nil {
		return shared.Status{}, err
	}
	var status shared.Status
	if isEmptyJSON(record.Get("agent_config_status")) {
		return status, nil
	}
	return status, decodeJSON(record.Get("agent_config_status"), &status)
}

func (s Store) defaultRecord() (*core.Record, error) {
	record, err := s.app.FindFirstRecordByFilter(
		"agent_config_defaults",
		"name = {:name}",
		dbx.Params{"name": defaultRecordName},
	)
	if err == nil {
		return record, nil
	}
	collection, err := s.app.FindCollectionByNameOrId("agent_config_defaults")
	if err != nil {
		return nil, err
	}
	return core.NewRecord(collection), nil
}

func decodeJSON(value any, dest any) error {
	switch v := value.(type) {
	case nil:
		return errNoDefaultPolicy
	case types.JSONRaw:
		return json.Unmarshal(v, dest)
	case []byte:
		return json.Unmarshal(v, dest)
	case string:
		return json.Unmarshal([]byte(v), dest)
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, dest)
	}
}

func isEmptyJSON(value any) bool {
	raw, ok := value.(types.JSONRaw)
	return value == nil || (ok && (len(raw) == 0 || raw.String() == "null"))
}
