import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import PluginDetail from './plugin-detail';
import { listings, skillsAttribution, tabs, type Tab } from './content';

const detail = (tab: Tab, slug: string) => renderToStaticMarkup(<PluginDetail tab={tab} slug={slug}/>);
const texts = (html: string) => [...html.matchAll(/>([^<>]+)</g)].map((m) => m[1].trim()).filter(Boolean);

describe('detail pages', () => {
  it('has no Verified mark and no badge element on any of the 216 detail pages', () => {
    for (const t of tabs) for (const l of listings(t.id)) {
      const html = detail(t.id, l.slug);
      expect(texts(html)).not.toContain('Verified');
      expect(html).not.toMatch(/class="[^"]*(badge|verified)/i);
    }
  });
  it('words the connection plainly (D6) and uses the deep link as the primary action', () => {
    expect(detail('apps', 'notion')).toContain('by Notion · Remote MCP · OAuth 2.1');
    expect(detail('apps', 'notion')).toContain('href="/app/#/settings/connections/plugins/notion"');
    expect(detail('apps', 'notion')).toContain('Connect in Lykeion →');
    expect(detail('apps', 'huggingface')).toContain('Remote MCP · API key');
    expect(detail('apps', 'zotero')).toContain('Runs on your connected machine');
    expect(detail('apps', 'overleaf')).toContain('Set up in your own agent CLI');
    expect(detail('apps', 'overleaf')).toContain('Open in Lykeion →');
    expect(detail('apps', 'slack')).toContain('Built into Lykeion');
    expect(detail('apps', 'slack')).toContain('href="/app/#/settings/communication"');
    expect(detail('apps', 'github')).toContain('href="/app/#/settings/code"');
    expect(detail('apps', 'benchling')).toContain('https://&lt;tenant&gt;.mcp.benchling.com/mcp');
    expect(detail('apps', 'benchling')).toContain('Enter your tenant name first.');
  });
  it('sends Teams, Skills and Connectors to their Settings pages', () => {
    expect(detail('teams', 'grounding-team')).toContain('href="/app/#/teams"');
    expect(detail('skills', 'citation-management')).toContain('href="/app/#/settings/skills"');
    expect(detail('connectors', 'pubmed')).toContain('href="/app/#/settings/connectors"');
  });
  it('shows the same breadcrumb trail as the JSON-LD, with no Teams crumb because the Teams tab is /plugins/', () => {
    const crumbs = (tab: Tab, slug: string) => {
      const html = detail(tab, slug);
      const start = html.indexOf('plugin-crumbs');
      const nav = html.slice(start, html.indexOf('</nav>', start));
      return texts(nav).filter((x) => x !== '/');
    };
    const team = listings('teams')[0];
    expect(crumbs('teams', team.slug)).toEqual(['Plugins', team.name]);
    expect(crumbs('skills', 'citation-management')).toEqual(['Plugins', 'Skills', 'Citation management']);
  });
  it('carries the K-Dense attribution on every skill page', () => {
    expect(skillsAttribution).toContain('K-Dense-AI scientific-agent-skills');
    expect(skillsAttribution).toContain('MIT License');
    expect(skillsAttribution).not.toContain('Bundled skills');
    for (const l of listings('skills')) {
      const html = detail('skills', l.slug);
      expect(html).toContain('From the K-Dense scientific skills collection');
      expect(html).toContain('Copyright (c) 2025 K-Dense Inc.');
    }
  });
});
