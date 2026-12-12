// Types of the plugin catalog. The generated files in ./generated/ are typed with these.
export type AppCategory =
  'writing-references' | 'lab-data' | 'storage' | 'productivity' | 'code-comms';

export type OAuthConnection = {
  kind: 'oauth';
  url: string;
  client: 'dynamic' | 'google';
  tenant?: { label: string; hint: string };
  requirements?: string[];
};
export type KeyField = {
  id: string;
  label: string;
  header: string;
  prefix: string;
  hint: string;
  docsUrl: string;
  optional?: boolean;
};
export type KeyConnection = { kind: 'key'; url: string; fields: KeyField[] };
export type SecretField = { id: string; label: string; env: string; hint: string; docsUrl: string };
export type LocalConnection = {
  kind: 'local';
  command: string;
  args: string[];
  env: Record<string, string>;
  secretFields: SecretField[];
  requirements: string[];
};
export type CliGuidedConnection = {
  kind: 'cli-guided';
  url: string;
  supportedClients: string[];
  steps: string[];
};
export type NativeConnection = { kind: 'native'; settingsTab: 'communication' | 'code' };
export type Connection =
  OAuthConnection | KeyConnection | LocalConnection | CliGuidedConnection | NativeConnection;

export type App = {
  slug: string;
  name: string;
  tagline: string;
  description: string;
  category: AppCategory;
  creator: { name: string; url: string };
  icon: string;
  examplePrompts: string[];
  capabilities: string[];
  boundaries: string[];
  policyLinks: { website: string; privacy: string; terms: string; docs: string };
  connection: Connection;
};

export type TeamMember = { name: string; role: string; skills: string[] };
export type Team = {
  slug: string;
  name: string;
  description: string;
  domain: string;
  stage: string;
  members: TeamMember[];
  criteria: string[];
};
export type Skill = {
  slug: string;
  domain: string;
  description: string;
  licence: string;
  sections: string[];
};
export type Connector = {
  slug: string;
  domain: string;
  purpose: string;
  access: string;
  host: string;
  terms: string;
};
export type Catalog = {
  updatedAt: string;
  order: string[];
  featured: { teams: string[]; skills: string[]; connectors: string[]; apps: string[] };
};
