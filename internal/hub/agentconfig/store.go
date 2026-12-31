package agentconfig

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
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
	if err := shared.ValidatePolicy(policy, true); err != nil {
		return shared.Policy{}, err
	}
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
	var found struct {
		Id string `db:"id"`
	}
	err := s.app.DB().NewQuery("SELECT id FROM systems WHERE id = {:id}").
		Bind(dbx.Params{"id": systemID}).
		One(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return sql.ErrNoRows
	}
	if err != nil {
		return err
	}
	params := dbx.Params{"id": systemID}
	if policy == nil {
		params["override"] = nil
		params["version"] = 0
	} else {
		if err := shared.ValidatePolicy(*policy, true); err != nil {
			return err
		}
		data, err := json.Marshal(*policy)
		if err != nil {
			return err
		}
		params["override"] = string(data)
		params["version"] = int64(policy.Version)
	}
	return s.updateSystemColumns("UPDATE systems SET agent_config_override = {:override}, agent_config_version = {:version} WHERE id = {:id}", params)
}

func (s Store) Resolve(systemID string) (shared.Policy, error) {
	base, err := s.GetDefaultPolicy()
	if err != nil && !errors.Is(err, errNoDefaultPolicy) {
		return shared.Policy{}, err
	}
	override, err := s.GetOverride(systemID)
	if err != nil || override == nil {
		base.ProcessPatterns = s.resolveProcessPatterns(systemID)
		base.ProcessPatternsSet = true
		return base, err
	}
	policy := shared.OverlayPolicy(base, *override)
	policy.ProcessPatterns = s.resolveProcessPatterns(systemID)
	policy.ProcessPatternsSet = true
	return policy, nil
}

func (s Store) resolveProcessPatterns(systemID string) []string {
	records, err := s.app.FindAllRecords("alerts",
		dbx.NewExp("system={:system} AND name={:name}",
			dbx.Params{"system": systemID, "name": "ProcessStatus"}))
	if err != nil || len(records) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	patterns := make([]string, 0, len(records))
	for _, record := range records {
		target := record.GetString("target")
		if target == "" {
			continue
		}
		if _, ok := seen[target]; ok {
			continue
		}
		seen[target] = struct{}{}
		patterns = append(patterns, target)
	}
	return patterns
}

func (s Store) SaveStatus(systemID string, status shared.Status) error {
	data, err := json.Marshal(status)
	if err != nil {
		return err
	}
	return s.updateSystemColumns("UPDATE systems SET agent_config_status = {:status} WHERE id = {:id}", dbx.Params{
		"status": string(data),
		"id":     systemID,
	})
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

func (s Store) SaveCapabilities(systemID string, cache shared.CapabilityCache) error {
	data, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	return s.updateSystemColumns("UPDATE systems SET agent_capabilities = {:capabilities} WHERE id = {:id}", dbx.Params{
		"capabilities": string(data),
		"id":           systemID,
	})
}

// updateSystemColumns writes only the config-owned columns so concurrent full-record
// saves are not reverted and systems update hooks are not triggered.
func (s Store) updateSystemColumns(query string, params dbx.Params) error {
	result, err := s.app.DB().NewQuery(query).Bind(params).Execute()
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s Store) GetCapabilities(systemID string) (*shared.CapabilityCache, error) {
	record, err := s.app.FindRecordById("systems", systemID)
	if err != nil {
		return nil, err
	}
	if isEmptyJSON(record.Get("agent_capabilities")) {
		return nil, nil
	}
	var cache shared.CapabilityCache
	if err := decodeJSON(record.Get("agent_capabilities"), &cache); err != nil {
		return nil, err
	}
	return &cache, nil
}

func DecodeJSON(value any, dest any) error {
	return decodeJSON(value, dest)
}

func IsEmptyJSON(value any) bool {
	return isEmptyJSON(value)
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
