package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"lykeion/server/internal/connectors"
	"lykeion/server/internal/middleware"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/skill"
	"lykeion/server/internal/store"
	db "lykeion/server/pkg/db/generated"
)

type agentTeamCapability struct {
	ID         uuid.UUID        `json:"id"`
	Member     string           `json:"member"`
	Source     string           `json:"source"`
	UploadedBy *uuid.UUID       `json:"uploaded_by"`
	TeamName   string           `json:"team_name"`
	Skills     []string         `json:"skills"`
	Connectors []pack.Connector `json:"connectors"`
}

func (h *H) getAgentCapabilities(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	out := struct {
		Skills     []string              `json:"skills"`
		Connectors []pack.Connector      `json:"connectors"`
		Teams      []agentTeamCapability `json:"teams"`
		TeamMember bool                  `json:"team_member"`
	}{Skills: []string{}, Connectors: []pack.Connector{}, Teams: []agentTeamCapability{}}
	err := h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		a, err := tx.Q.GetAgent(r.Context(), db.GetAgentParams{WorkspaceID: ws, ID: id})
		if err != nil {
			return err
		}
		if !agentVisible(r.Context(), a, user) {
			return pgx.ErrNoRows
		}
		links, err := tx.AgentTeams(r.Context(), id)
		if err != nil {
			return err
		}
		out.TeamMember = len(links) > 0
		for _, link := range links {
			p, err := visiblePack(r, tx, user, link.PackID)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			var manifest pack.Manifest
			if err := json.Unmarshal(p.Manifest, &manifest); err != nil {
				return err
			}
			members := manifest.All()
			at := slices.IndexFunc(members, func(m pack.Member) bool { return m.Name == link.Member })
			if at < 0 {
				continue
			}
			member := members[at]
			refs := make([]pack.Connector, 0, len(member.Connectors))
			for _, c := range member.Connectors {
				name := c.Name
				if name == "" {
					name = c.Catalogue
				}
				refs = append(refs, pack.Connector{Name: name, Catalogue: c.Catalogue, Workspace: c.Workspace})
			}
			out.Teams = append(out.Teams, agentTeamCapability{p.ID, link.Member, p.Source, p.UploadedBy, manifest.Name, member.Skills, refs})
		}
		c, err := tx.AgentCapabilities(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			if !out.TeamMember {
				for _, entry := range connectors.Catalogue {
					out.Connectors = append(out.Connectors, pack.Connector{Name: entry.Name, Catalogue: entry.Name})
				}
				rows, err := tx.Q.ListWorkspaceMCPServers(r.Context(), ws)
				if err != nil {
					return err
				}
				for _, row := range rows {
					out.Connectors = append(out.Connectors, pack.Connector{Name: row.Name, Workspace: row.ID.String()})
				}
			}
			return nil
		}
		if err != nil {
			return err
		}
		if err := json.Unmarshal(c.Skills, &out.Skills); err != nil {
			return err
		}
		return json.Unmarshal(c.Connectors, &out.Connectors)
	})
	agentFail(w, r, err, out, 200)
}

// agentCapabilityInput is the skills and connectors a person chose for an agent.
type agentCapabilityInput struct {
	Skills     []string         `json:"skills"`
	Connectors []pack.Connector `json:"connectors"`
}

func (in agentCapabilityInput) validate() error {
	for i, name := range in.Skills {
		if name == "" || slices.Contains(in.Skills[:i], name) {
			return cardInputError("invalid skills")
		}
	}
	names := map[string]bool{}
	for _, c := range in.Connectors {
		name := strings.ToLower(strings.TrimSpace(c.Name))
		if name == "" || name == "sources" || pack.ReservedServer(name) || names[name] || (c.Catalogue == "" && c.Workspace == "") || c.URL != "" || len(c.Command) != 0 || len(c.Env) != 0 || pack.ValidateConnector(c) != nil {
			return cardInputError(fmt.Sprintf("connector %q cannot be used, or its name is already in use", c.Name))
		}
		names[name] = true
	}
	return nil
}

func (h *H) selectAgentSkills(ctx context.Context, ws, who uuid.UUID, names []string) (skill.TeamSelection, error) {
	selection, err := h.skillService().SelectForTeam(ctx, ws, who, names)
	if errors.Is(err, pgx.ErrNoRows) {
		err = cardInputError("a selected skill is unavailable")
	}
	return selection, err
}

// setAgentCapabilities answers pgx.ErrNoRows for a connector this workspace does not have.
func setAgentCapabilities(ctx context.Context, tx *store.Tx, ws, agent uuid.UUID, in agentCapabilityInput) error {
	for _, c := range in.Connectors {
		if c.Workspace == "" {
			continue
		}
		connector, err := uuid.Parse(c.Workspace)
		if err != nil {
			return cardInputError("invalid connector")
		}
		if _, err = tx.Q.GetWorkspaceMCPServer(ctx, db.GetWorkspaceMCPServerParams{WorkspaceID: ws, ID: connector}); err != nil {
			return err
		}
	}
	skills, err := json.Marshal(in.Skills)
	if err != nil {
		return err
	}
	conns, err := json.Marshal(in.Connectors)
	if err != nil {
		return err
	}
	return tx.SetAgentCapabilities(ctx, agent, store.AgentCapabilities{Skills: skills, Connectors: conns})
}

func (h *H) saveAgentCapabilities(w http.ResponseWriter, r *http.Request) {
	id, ok := cardID(w, r)
	if !ok {
		return
	}
	ws, err := uuid.Parse(middleware.FromHeader(r))
	if err != nil {
		writeErr(w, 400, "X-Workspace-ID required")
		return
	}
	who := user(r)
	err = h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		a, err := tx.Q.GetAgent(r.Context(), db.GetAgentParams{WorkspaceID: ws, ID: id})
		if err != nil {
			return err
		}
		if !agentVisible(r.Context(), a, user) {
			return pgx.ErrNoRows
		}
		if a.OwnerID != user && !agentAdmin(r) {
			return errAgentForbidden
		}
		return refuseLaboratory(a)
	})
	if err != nil {
		agentFail(w, r, err, nil, 0)
		return
	}
	var in agentCapabilityInput
	if err := readJSON(r, &in); err != nil || in.Skills == nil || in.Connectors == nil {
		writeErr(w, 400, "skills and connectors are required")
		return
	}
	if !answer(w, r, in.validate()) {
		return
	}
	selection, err := h.selectAgentSkills(r.Context(), ws, who, in.Skills)
	if !answer(w, r, err) {
		return
	}
	err = h.inWS(r, func(tx *store.Tx, ws, user uuid.UUID) error {
		if _, err := tx.Q.LockWorkspaceExecution(r.Context(), ws); err != nil {
			return err
		}
		if err := selection.Fence(r.Context(), tx, user); err != nil {
			return err
		}
		if err := tx.Q.LockWorkspaceEvents(r.Context(), ws); err != nil {
			return err
		}
		a, err := tx.Q.GetAgentForUpdate(r.Context(), db.GetAgentForUpdateParams{WorkspaceID: ws, ID: id})
		if err != nil {
			return err
		}
		if !agentVisible(r.Context(), a, user) {
			return pgx.ErrNoRows
		}
		if a.OwnerID != user && !agentAdmin(r) {
			return errAgentForbidden
		}
		if a.ArchivedAt != nil {
			return errAgentArchived
		}
		if err := agentInUse(r, tx, id); err != nil {
			return err
		}
		live, err := tx.AgentHasLiveStudyRuns(r.Context(), id)
		if err != nil {
			return err
		}
		if live {
			return conflict("This agent has a run in progress. Try again once it finishes.")
		}
		links, err := tx.AgentTeams(r.Context(), id)
		if err != nil {
			return err
		}
		if len(links) != 0 {
			return conflict("Edit this agent's Team instead")
		}
		if err := setAgentCapabilities(r.Context(), tx, ws, id, in); err != nil {
			return err
		}
		return tx.Emit(r.Context(), "agent.updated", nil, store.User(user), map[string]any{"agent_id": id})
	})
	agentFail(w, r, err, map[string]any{"id": id}, 200)
}
