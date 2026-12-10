import { BookOpen, FlaskConical, ListChecks, Quote, Server, ShieldCheck, type LucideIcon } from 'lucide-react';
import type { Guide } from './content';

// Its own file because the header is a client component and the footer can render on the server.
export const guideIcons: Record<Guide['icon'], LucideIcon> = { BookOpen, FlaskConical, Quote, ListChecks, ShieldCheck, Server };
