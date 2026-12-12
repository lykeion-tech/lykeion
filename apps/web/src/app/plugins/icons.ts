import { Database, Sparkles, Users, type LucideIcon } from 'lucide-react';
import type { Tab } from './content';

// Teams, Skills and Connectors have no vendor logo, so each tab shows one lucide mark; apps use their own SVG.
export const glyphs: Record<Exclude<Tab, 'apps'>, LucideIcon> = { teams: Users, skills: Sparkles, connectors: Database };
