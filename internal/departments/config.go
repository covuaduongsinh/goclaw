package departments

import (
	"encoding/json"
	"strings"
)

// other_config keys on the agents table (JSONB extensibility bag; no migration).
const (
	KeyDepartment = "department"
	KeyIsChief    = "is_chief"
	KeyManaged    = "managed_departments"
)

// Assignment is the department data stored in an agent's other_config.
type Assignment struct {
	Department string   `json:"department"`
	IsChief    bool     `json:"isChief"`
	Managed    []string `json:"managedDepartments,omitempty"`
}

// ParseAssignment extracts the department assignment from an agent's other_config.
// Missing or malformed config yields the zero Assignment (no department).
func ParseAssignment(otherConfig json.RawMessage) Assignment {
	if len(otherConfig) <= 2 {
		return Assignment{}
	}
	var bag struct {
		Department string   `json:"department"`
		IsChief    bool     `json:"is_chief"`
		Managed    []string `json:"managed_departments"`
	}
	if json.Unmarshal(otherConfig, &bag) != nil {
		return Assignment{}
	}
	return Assignment{
		Department: strings.TrimSpace(bag.Department),
		IsChief:    bag.IsChief,
		Managed:    cleanNames(bag.Managed),
	}
}

// MergeAssignment returns otherConfig with the department keys set from a. Other
// keys are preserved. An empty department removes all three keys (agent leaves
// the department model).
func MergeAssignment(otherConfig json.RawMessage, a Assignment) (json.RawMessage, error) {
	bag := map[string]json.RawMessage{}
	if len(otherConfig) > 2 {
		if err := json.Unmarshal(otherConfig, &bag); err != nil {
			return nil, err
		}
	}
	a.Department = strings.TrimSpace(a.Department)
	a.Managed = cleanNames(a.Managed)
	if a.Department == "" && len(a.Managed) == 0 {
		delete(bag, KeyDepartment)
		delete(bag, KeyIsChief)
		delete(bag, KeyManaged)
	} else {
		set := func(k string, v any) error {
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			bag[k] = b
			return nil
		}
		if err := set(KeyDepartment, a.Department); err != nil {
			return nil, err
		}
		if err := set(KeyIsChief, a.IsChief); err != nil {
			return nil, err
		}
		if a.IsChief && len(a.Managed) > 0 {
			if err := set(KeyManaged, a.Managed); err != nil {
				return nil, err
			}
		} else {
			delete(bag, KeyManaged)
		}
	}
	return json.Marshal(bag)
}

// Policy system_configs keys.
const (
	ConfigKeyReach   = "departments.reach"
	ConfigKeyBlocked = "departments.blocked"
)

// ParseBlocked decodes the stored blocked pairs (JSON array of [from,to]).
func ParseBlocked(raw string) [][2]string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var pairs [][2]string
	if json.Unmarshal([]byte(raw), &pairs) != nil {
		return nil
	}
	return pairs
}

// PreserveInMap copies the department keys of old other_config into incoming when
// incoming sets none of them. Generic agent updates replace other_config wholesale;
// department membership is managed through the departments API, so an update that
// merely omits the keys must not erase it.
func PreserveInMap(old json.RawMessage, incoming map[string]any) {
	if incoming == nil || len(old) <= 2 {
		return
	}
	for _, k := range []string{KeyDepartment, KeyIsChief, KeyManaged} {
		if _, has := incoming[k]; has {
			return
		}
	}
	var prev map[string]json.RawMessage
	if json.Unmarshal(old, &prev) != nil {
		return
	}
	for _, k := range []string{KeyDepartment, KeyIsChief, KeyManaged} {
		if raw, ok := prev[k]; ok {
			var v any
			if json.Unmarshal(raw, &v) == nil {
				incoming[k] = v
			}
		}
	}
}

// PreserveRaw is PreserveInMap for a raw JSON incoming other_config.
func PreserveRaw(old, incoming json.RawMessage) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(incoming, &m) != nil || m == nil {
		return incoming
	}
	PreserveInMap(old, m)
	out, err := json.Marshal(m)
	if err != nil {
		return incoming
	}
	return out
}
