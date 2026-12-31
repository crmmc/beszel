package hub

import (
	"context"
	"net/http"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	shared "github.com/henrygd/beszel/internal/entities/agentconfig"
	hubconfig "github.com/henrygd/beszel/internal/hub/agentconfig"
)

type agentConfigCounts struct {
	Inherited     int `json:"inherited"`
	Overridden    int `json:"overridden"`
	EnvOverridden int `json:"envOverridden"`
	Unsupported   int `json:"unsupported"`
	Unavailable   int `json:"unavailable"`
}

type agentConfigResponse struct {
	Policy shared.Policy     `json:"policy"`
	Counts agentConfigCounts `json:"counts"`
}

type systemAgentConfigResponse struct {
	Inherit               bool                    `json:"inherit"`
	Resolved              shared.Policy           `json:"resolved"`
	Override              *shared.Policy          `json:"override,omitempty"`
	Status                shared.Status           `json:"status"`
	Capabilities          *shared.CapabilityCache `json:"capabilities,omitempty"`
	CapabilityRefreshedAt int64                   `json:"capabilityRefreshedAt,omitempty"`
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

func (h *Hub) AgentConfigEnabled(systemID, collector string) bool {
	if h.sm == nil {
		return true
	}
	system, err := h.sm.GetSystem(systemID)
	if err != nil {
		return true
	}
	return system.CollectorAvailable(collector)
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

func (h *Hub) refreshAgentCapabilities(e *core.RequestEvent) error {
	systemID := e.Request.PathValue("id")
	system, err := h.sm.GetSystem(systemID)
	if err != nil {
		return e.BadRequestError("Invalid system parameter", err)
	}
	ctx, cancel := context.WithTimeout(e.Request.Context(), 10*time.Second)
	defer cancel()
	if err := system.RefreshAgentCapabilities(ctx); err != nil {
		return e.JSON(http.StatusBadGateway, map[string]string{"error": err.Error()})
	}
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
	capabilities, err := store.GetCapabilities(systemID)
	if err != nil {
		return systemAgentConfigResponse{}, err
	}
	derived := hubconfig.DeriveStatus(resolved, capabilities, status)
	var refreshedAt int64
	if capabilities != nil {
		refreshedAt = capabilities.RefreshedAt
	}
	return systemAgentConfigResponse{
		Inherit:               override == nil,
		Resolved:              resolved,
		Override:              override,
		Status:                derived,
		Capabilities:          capabilities,
		CapabilityRefreshedAt: refreshedAt,
	}, nil
}

func (h *Hub) agentConfigCounts(store hubconfig.Store) (agentConfigCounts, error) {
	defaultPolicy, err := store.GetDefaultPolicy()
	if err != nil {
		return agentConfigCounts{}, err
	}
	systems, err := h.FindAllRecords("systems", dbx.NewExp("id != ''"))
	if err != nil {
		return agentConfigCounts{}, err
	}
	counts := agentConfigCounts{}
	for _, system := range systems {
		var override *shared.Policy
		if !hubconfig.IsEmptyJSON(system.Get("agent_config_override")) {
			var decoded shared.Policy
			if err := hubconfig.DecodeJSON(system.Get("agent_config_override"), &decoded); err != nil {
				return counts, err
			}
			override = &decoded
		}
		if override == nil {
			counts.Inherited++
		} else {
			counts.Overridden++
		}
		resolved := defaultPolicy
		if override != nil {
			resolved = shared.OverlayPolicy(defaultPolicy, *override)
		}
		var status shared.Status
		if !hubconfig.IsEmptyJSON(system.Get("agent_config_status")) {
			if err := hubconfig.DecodeJSON(system.Get("agent_config_status"), &status); err != nil {
				return counts, err
			}
		}
		var capabilities *shared.CapabilityCache
		if !hubconfig.IsEmptyJSON(system.Get("agent_capabilities")) {
			var decoded shared.CapabilityCache
			if err := hubconfig.DecodeJSON(system.Get("agent_capabilities"), &decoded); err != nil {
				return counts, err
			}
			capabilities = &decoded
		}
		addAgentConfigStatusCounts(&counts, hubconfig.DeriveStatus(resolved, capabilities, status))
	}
	return counts, nil
}

func addAgentConfigStatusCounts(counts *agentConfigCounts, status shared.Status) {
	hasEnvOverride := false
	hasUnsupported := false
	hasUnavailable := false
	for _, collector := range status.Collectors {
		hasEnvOverride = hasEnvOverride || collector.State == shared.StateOverriddenByEnv
		hasUnsupported = hasUnsupported || collector.State == shared.StateUnsupported
		hasUnavailable = hasUnavailable || collector.State == shared.StateUnavailable
	}
	if hasEnvOverride {
		counts.EnvOverridden++
	}
	if hasUnsupported {
		counts.Unsupported++
	}
	if hasUnavailable {
		counts.Unavailable++
	}
}
