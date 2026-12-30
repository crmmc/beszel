package hub

import (
	"net/http"

	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

type agentConfigCounts struct {
	Inherited     int `json:"inherited"`
	Overridden    int `json:"overridden"`
	EnvOverridden int `json:"envOverridden"`
	Unsupported   int `json:"unsupported"`
}

type agentConfigResponse struct {
	Policy shared.Policy     `json:"policy"`
	Counts agentConfigCounts `json:"counts"`
}

type systemAgentConfigResponse struct {
	Inherit  bool           `json:"inherit"`
	Resolved shared.Policy  `json:"resolved"`
	Override *shared.Policy `json:"override,omitempty"`
	Status   shared.Status  `json:"status"`
}

type systemAgentConfigRequest struct {
	Inherit bool           `json:"inherit"`
	Policy  *shared.Policy `json:"policy"`
}

type applyAllAgentConfigRequest struct {
	Policy         shared.Policy `json:"policy"`
	ClearOverrides bool          `json:"clearOverrides"`
}

func (h *Hub) getAgentConfig(e *core.RequestEvent) error {
	store := hubconfig.NewStore(h)
	policy, err := store.GetDefaultPolicy()
	if err != nil {
		return err
	}
	counts, err := h.agentConfigCounts(store)
	if err != nil {
		return err
	}
	return e.JSON(http.StatusOK, agentConfigResponse{Policy: policy, Counts: counts})
}

func (h *Hub) updateDefaultAgentConfig(e *core.RequestEvent) error {
	var policy shared.Policy
	if err := e.BindBody(&policy); err != nil {
		return e.BadRequestError("Bad agent config", err)
	}
	policy.Version = hubconfig.NewVersion()
	saved, err := hubconfig.NewStore(h).SaveDefaultPolicy(policy)
	if err != nil {
		return e.BadRequestError("Invalid agent config", err)
	}
	h.sm.SyncAgentConfigs()
	return e.JSON(http.StatusOK, saved)
}

func (h *Hub) getSystemAgentConfig(e *core.RequestEvent) error {
	response, err := h.systemAgentConfigResponse(e.Request.PathValue("id"))
	if err != nil {
		return err
	}
	return e.JSON(http.StatusOK, response)
}

func (h *Hub) updateSystemAgentConfig(e *core.RequestEvent) error {
	systemID := e.Request.PathValue("id")
	var request systemAgentConfigRequest
	if err := e.BindBody(&request); err != nil {
		return e.BadRequestError("Bad agent config", err)
	}
	store := hubconfig.NewStore(h)
	if request.Inherit {
		if err := store.SaveOverride(systemID, nil); err != nil {
			return err
		}
	} else {
		if request.Policy == nil {
			return e.BadRequestError("Policy is required", nil)
		}
		request.Policy.Version = hubconfig.NewVersion()
		if err := store.SaveOverride(systemID, request.Policy); err != nil {
			return e.BadRequestError("Invalid agent config", err)
		}
	}
	h.sm.SyncAgentConfig(systemID)
	response, err := h.systemAgentConfigResponse(systemID)
	if err != nil {
		return err
	}
	return e.JSON(http.StatusOK, response)
}

func (h *Hub) applyAgentConfigToAll(e *core.RequestEvent) error {
	var request applyAllAgentConfigRequest
	if err := e.BindBody(&request); err != nil {
		return e.BadRequestError("Bad agent config", err)
	}
	request.Policy.Version = hubconfig.NewVersion()
	store := hubconfig.NewStore(h)
	systems, err := h.FindAllRecords("systems", dbx.NewExp("id != ''"))
	if err != nil {
		return err
	}
	for _, system := range systems {
		if request.ClearOverrides {
			if err := store.SaveOverride(system.Id, nil); err != nil {
				return err
			}
			continue
		}
		policy := request.Policy
		if err := store.SaveOverride(system.Id, &policy); err != nil {
			return e.BadRequestError("Invalid agent config", err)
		}
	}
	h.sm.SyncAgentConfigs()
	return e.JSON(http.StatusOK, map[string]int{"updated": len(systems)})
}

func (h *Hub) systemAgentConfigResponse(systemID string) (systemAgentConfigResponse, error) {
	store := hubconfig.NewStore(h)
	override, err := store.GetOverride(systemID)
	if err != nil {
		return systemAgentConfigResponse{}, err
	}
	resolved, err := store.Resolve(systemID)
	if err != nil {
		return systemAgentConfigResponse{}, err
	}
	status, err := store.GetStatus(systemID)
	if err != nil {
		return systemAgentConfigResponse{}, err
	}
	return systemAgentConfigResponse{
		Inherit:  override == nil,
		Resolved: resolved,
		Override: override,
		Status:   status,
	}, nil
}

func (h *Hub) agentConfigCounts(store hubconfig.Store) (agentConfigCounts, error) {
	systems, err := h.FindAllRecords("systems", dbx.NewExp("id != ''"))
	if err != nil {
		return agentConfigCounts{}, err
	}
	counts := agentConfigCounts{}
	for _, system := range systems {
		override, err := store.GetOverride(system.Id)
		if err != nil {
			return counts, err
		}
		if override == nil {
			counts.Inherited++
		} else {
			counts.Overridden++
		}
		status, err := store.GetStatus(system.Id)
		if err != nil {
			return counts, err
		}
		addAgentConfigStatusCounts(&counts, status)
	}
	return counts, nil
}

func addAgentConfigStatusCounts(counts *agentConfigCounts, status shared.Status) {
	hasEnvOverride := false
	hasUnsupported := false
	for _, collector := range status.Collectors {
		hasEnvOverride = hasEnvOverride || collector.State == shared.StateOverriddenByEnv
		hasUnsupported = hasUnsupported || collector.State == shared.StateUnsupported
	}
	if hasEnvOverride {
		counts.EnvOverridden++
	}
	if hasUnsupported {
		counts.Unsupported++
	}
}
