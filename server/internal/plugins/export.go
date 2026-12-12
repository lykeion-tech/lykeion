// Package plugins holds the catalog of Teams, Skills, Connectors and research Apps that the website, the dashboard
// and the plugins API share. Export reads the three catalogs that ship inside the server binary; Load reads the
// research-app manifests that scripts/sync-plugins-catalog.mjs merged into apps.gen.json.
package plugins

import (
	"errors"
	"net/url"
	"sort"
	"strings"

	"lykeion/server/internal/connectors"
	"lykeion/server/internal/pack"
	"lykeion/server/internal/science"
)

type TeamMember struct {
	Name   string   `json:"name"`
	Role   string   `json:"role"` // what the member does, as the leader reads it
	Skills []string `json:"skills"`
}

type Team struct {
	Slug        string       `json:"slug"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Domain      string       `json:"domain"`
	Stage       string       `json:"stage"`
	Members     []TeamMember `json:"members"`
	Criteria    []string     `json:"criteria"`
}

type Skill struct {
	Slug        string   `json:"slug"`
	Domain      string   `json:"domain"`
	Description string   `json:"description"`
	Licence     string   `json:"licence"`
	Sections    []string `json:"sections"`
}

type Connector struct {
	Slug    string `json:"slug"`
	Domain  string `json:"domain"`
	Purpose string `json:"purpose"`
	Access  string `json:"access"`
	Host    string `json:"host"`
	Terms   string `json:"terms"`
}

// Export is what the sync script turns into packages/plugins/generated/{teams,skills,connectors}.ts.
type Export struct {
	Teams      []Team      `json:"teams"`
	Skills     []Skill     `json:"skills"`
	Connectors []Connector `json:"connectors"`
	Notice     string      `json:"notice"`
}

// TeamSlug turns a shipped folder name such as "Grounding Team" into "grounding-team".
func TeamSlug(folder string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(folder)), " ", "-")
}

func access(e connectors.Entry) string {
	switch e.Tier {
	case connectors.Open:
		return "Open"
	case connectors.Key:
		return "Needs a workspace key"
	case connectors.Restricted:
		return "Owner confirms the licence"
	}
	return ""
}

func ExportAll() (Export, error) {
	var out Export
	shipped := pack.Shipped()
	for _, folder := range pack.ShippedNames(shipped) {
		_, p, err := pack.ReadShipped(shipped, folder)
		if err != nil {
			return out, err
		}
		m := p.Manifest
		t := Team{Slug: TeamSlug(folder), Name: m.Name, Description: m.Description, Domain: m.Domain, Stage: m.Stage, Criteria: append([]string{}, m.Criteria...)}
		for _, member := range append([]pack.Member{m.Leader, m.Auditor}, m.Members...) {
			t.Members = append(t.Members, TeamMember{Name: member.Name, Role: member.Role, Skills: append([]string{}, member.Skills...)})
		}
		out.Teams = append(out.Teams, t)
	}
	sort.Slice(out.Teams, func(i, j int) bool { return out.Teams[i].Slug < out.Teams[j].Slug })
	for _, s := range science.Skills() {
		sections, err := science.Sections(s.Name)
		if err != nil {
			return out, err
		}
		headings := []string{}
		for _, sec := range sections {
			if sec.Heading != "" {
				headings = append(headings, sec.Heading)
			}
		}
		out.Skills = append(out.Skills, Skill{Slug: s.Name, Domain: s.Domain, Description: s.Description, Licence: s.Licence, Sections: headings})
	}
	for _, e := range connectors.Catalogue {
		host := ""
		if u, err := url.Parse(e.Base); err == nil {
			host = u.Host
		}
		out.Connectors = append(out.Connectors, Connector{Slug: e.Name, Domain: e.Domain, Purpose: e.Purpose, Access: access(e), Host: host, Terms: e.Terms})
	}
	notice, err := science.File("NOTICE")
	if err != nil {
		return out, err
	}
	out.Notice = string(notice)
	if len(out.Teams) == 0 || len(out.Skills) == 0 || len(out.Connectors) == 0 {
		return out, errors.New("plugins: a catalog is empty")
	}
	return out, nil
}
