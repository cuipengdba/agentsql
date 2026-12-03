package model

type AgentAccessMode string

const (
	AgentAccessPolicy   AgentAccessMode = "policy"
	AgentAccessReadOnly AgentAccessMode = "read_only"
	AgentAccessDisabled AgentAccessMode = "disabled"
)

func (mode AgentAccessMode) Valid() bool {
	return mode == AgentAccessPolicy || mode == AgentAccessReadOnly || mode == AgentAccessDisabled
}

type AgentAccessSettings struct {
	Mode     AgentAccessMode `json:"mode"`
	Revision int64           `json:"revision"`
}

// WithAccessCeiling returns the effective runtime identity. It never changes
// the stored Agent or grants rights beyond it.
func (agent Agent) WithAccessCeiling() Agent {
	switch agent.AccessCeiling {
	case "", AgentAccessPolicy:
	case AgentAccessReadOnly:
		if agent.Level == "ddl" || agent.Level == "dml" {
			agent.Level = "readonly"
		}
	default:
		agent.Status = "disabled"
	}
	return agent
}
