package agentconfig

type CollectorCapability struct {
	Name      string `json:"name" cbor:"0,keyasint"`
	Supported bool   `json:"supported" cbor:"1,keyasint"`
	Available bool   `json:"available" cbor:"2,keyasint"`
	Reason    string `json:"reason,omitempty" cbor:"3,keyasint,omitempty"`
}

type CapabilityReport struct {
	ProtocolVersion uint32                `json:"protocolVersion" cbor:"0,keyasint"`
	Collectors      []CollectorCapability `json:"collectors" cbor:"1,keyasint"`
}

type CapabilityCache struct {
	ProtocolVersion    uint32                `json:"protocolVersion"`
	AgentVersion       string                `json:"agentVersion,omitempty"`
	DiscoverySupported bool                  `json:"discoverySupported"`
	Reason             string                `json:"reason,omitempty"`
	Collectors         []CollectorCapability `json:"collectors,omitempty"`
	RefreshedAt        int64                 `json:"refreshedAt"`
}
