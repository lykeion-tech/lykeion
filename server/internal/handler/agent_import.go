package handler

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"lykeion/server/internal/agentfile"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

// maxLocalAgents is also what the daemon lists at most.
const maxLocalAgents = 200

// localAgent is one agent file found on a computer. Error says why it cannot be read.
type localAgent struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SourcePath  string `json:"source_path"`
	Error       string `json:"error,omitempty"`
}

// askLocalAgents stores the owner's request to list the agents on their
// computer, or to read one of them.
func (h *H) askLocalAgents(operation string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := runtimeSkillIDs(w, r, operation)
		if !ok {
			return
		}
		ready := func(rt db.Runtime) error {
			if !slices.Contains(agentfile.Providers(), rt.Harness) {
				return cardInputError("this provider's agents cannot be imported")
			}
			if rt.Status != "online" {
				return errRuntimeSkillOffline
			}
			if !rt.AgentImport {
				return conflict("Update Lykeion on this computer to find its agents")
			}
			return nil
		}
		keys := []string{}
		if operation == "agent" {
			// Check access before interpreting input, then recheck at insertion.
			if err := h.runtimeSkillTx(r, id, func(_ *store.Tx, rt db.Runtime) error { return ready(rt) }); !localAgentAnswer(w, r, err) {
				return
			}
			var in struct {
				Key string `json:"key"`
			}
			if err := readJSON(r, &in); err != nil || !validRuntimeSkillKey(in.Key) {
				writeErr(w, 400, "choose one of the listed agents")
				return
			}
			keys = append(keys, in.Key)
		}
		var out db.RuntimeSkillRequest
		err := h.runtimeSkillTx(r, id, func(tx *store.Tx, rt db.Runtime) error {
			if err := ready(rt); err != nil {
				return err
			}
			var err error
			out, err = tx.Q.InsertRuntimeSkillRequest(r.Context(), db.InsertRuntimeSkillRequestParams{WorkspaceID: id.workspace, ID: uuid.New(), RuntimeID: id.runtime, OwnerID: user(r), DaemonID: rt.DaemonID, Operation: operation, Keys: keys})
			if err != nil {
				return err
			}
			return runtimeSkillEvent(r, tx, out)
		})
		if localAgentAnswer(w, r, err) {
			writeJSON(w, 200, out)
		}
	}
}

func localAgentAnswer(w http.ResponseWriter, r *http.Request, err error) bool {
	var bad cardInputError
	var busy conflict
	if errors.As(err, &bad) || errors.As(err, &busy) {
		return answer(w, r, err)
	}
	return runtimeSkillAnswer(w, r, err)
}

// reportLocalAgents records what the daemon found, under the request's fence.
func (h *H) reportLocalAgents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, ok := runtimeSkillIDs(w, r, q.Get("operation"))
	if !ok {
		return
	}
	id.daemon = q.Get("daemon_id")
	var err error
	id.acquisition, err = uuid.Parse(q.Get("acquisition_id"))
	if err != nil || id.daemon == "" || id.operation != "agents" && id.operation != "agent" {
		writeErr(w, 400, "daemon identity, acquisition and operation required")
		return
	}
	var out db.RuntimeSkillRequest
	duplicate := false
	if err := h.runtimeSkillTx(r, id, func(tx *store.Tx, _ db.Runtime) error {
		var err error
		out, err = h.fenceRuntimeSkillResult(r, tx, id)
		if errors.Is(err, errRuntimeSkillDuplicate) {
			duplicate, err = true, nil
		}
		return err
	}); !runtimeSkillAnswer(w, r, err) {
		return
	}
	if duplicate {
		writeJSON(w, 200, out)
		return
	}
	var in struct {
		Status  string           `json:"status"`
		Agents  []localAgent     `json:"agents"`
		Folders []string         `json:"folders"`
		Agent   *agentfile.Agent `json:"agent"`
		Error   string           `json:"error"`
	}
	if err := readJSON(r, &in); err != nil || in.Status != "completed" && in.Status != "failed" {
		writeErr(w, 400, "completed or failed agents required")
		return
	}
	if in.Status == "completed" && (id.operation == "agent") != (in.Agent != nil) || len(in.Agents) > maxLocalAgents || len(in.Folders) > 4 || in.Agent != nil && !storableAgent(*in.Agent) || !storable(in.Error) || !storable(in.Folders...) {
		writeErr(w, 400, "invalid agents")
		return
	}
	seen := map[string]bool{}
	for _, a := range in.Agents {
		if !validRuntimeSkillKey(a.Key) || seen[a.Key] || !storable(a.Key, a.Name, a.Description, a.SourcePath, a.Error) {
			writeErr(w, 400, "invalid agents")
			return
		}
		seen[a.Key] = true
	}
	err = h.runtimeSkillTx(r, id, func(tx *store.Tx, _ db.Runtime) error {
		j, err := h.fenceRuntimeSkillResult(r, tx, id)
		out = j
		if errors.Is(err, errRuntimeSkillDuplicate) {
			return nil
		}
		if err != nil {
			return err
		}
		out, err = saveRuntimeSkillResult(r, tx, id, j, runtimeSkillResults{Agents: in.Agents, Folders: in.Folders, Agent: in.Agent}, in.Status, in.Error)
		return err
	})
	if runtimeSkillAnswer(w, r, err) {
		writeJSON(w, 200, out)
	}
}

// storable refuses text PostgreSQL cannot keep in jsonb.
func storable(all ...string) bool {
	return !slices.ContainsFunc(all, func(s string) bool { return strings.ContainsRune(s, 0) })
}

func storableAgent(a agentfile.Agent) bool {
	return len(a.Instructions) <= agentfile.MaxInstructions && storable(a.Name, a.Description, a.Instructions, a.Model) &&
		storable(a.Skills...) && storable(a.Connectors...) && storable(a.LeftOut...)
}

// readAgentFile reads a file the person chose in their browser. It keeps and
// logs nothing: such a file can hold keys.
func (h *H) readAgentFile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider string `json:"provider"`
		Filename string `json:"filename"`
		Content  string `json:"content"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, "This file could not be read.")
		return
	}
	file, err := agentfile.Read(in.Provider, in.Filename, []byte(in.Content))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, file)
}
